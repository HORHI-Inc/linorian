// Package event — события дерева LINORIAN и их участники.
//
// Событие — это то, что произошло: тип, дата, место, описание и участники с
// ролями (субъект, супруг, ребёнок, свидетель и т. д.). Дата не хранится одним
// полем: событие ссылается на строку date_expression с исходной строкой,
// точностью, календарём и вычисленным интервалом earliest/latest. Каждое
// изменение события пишет строку в журнал revision в той же транзакции.
//
// Пакет работает со схемой миграций 00006–00009: person, date_expression,
// genealogy_event, event_participant, revision. Проверка участия в дереве идёт
// через RoleLookup (в сборке — trees.Service), поэтому пакет не зависит от
// модуля деревьев напрямую.
//
// Доступ: чтение — любой участник дерева, создание, правка и удаление —
// tree_admin и editor. Чужое дерево неотличимо от несуществующего: сервис
// отвечает ErrNotFound, а не ErrForbidden.
package event

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/dateexpr"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// EntityType — тип сущности в журнале revision.
const EntityType = "genealogy_event"

// Типы событий из спеки EP-005 §2.1. Набор закрыт: новое значение требует
// миграции CHECK и правки этого списка.
const (
	KindBirth      = "birth"
	KindDeath      = "death"
	KindMarriage   = "marriage"
	KindDivorce    = "divorce"
	KindResidence  = "residence"
	KindEducation  = "education"
	KindOccupation = "occupation"
	KindMilitary   = "military"
	KindMigration  = "migration"
	KindAward      = "award"
	KindCustom     = "custom"
)

// Роли участников события.
const (
	RoleSubject   = "subject"
	RoleSpouse    = "spouse"
	RoleChild     = "child"
	RoleParent    = "parent"
	RoleWitness   = "witness"
	RoleOfficiant = "officiant"
	RoleOther     = "other"
)

// Пагинация списка событий: по умолчанию 50, максимум 100 записей за раз.
const (
	DefaultLimit = 50
	MaxLimit     = 100
)

// Ошибки доменного слоя. HTTP-слой переводит их в статусы, не раскрывая
// существование чужих деревьев и событий.
var (
	// ErrNotFound — событие не найдено либо дерево недоступно пользователю.
	ErrNotFound = errors.New("event: не найдено")
	// ErrForbidden — пользователь видит дерево, но действие ему не разрешено.
	ErrForbidden = errors.New("event: действие запрещено")
	// ErrValidation — некорректные входные данные.
	ErrValidation = errors.New("event: некорректные данные")
)

// Event — событие дерева. Date — сохранённая дата события; nil означает, что
// дата не указана.
type Event struct {
	ID          uuid.UUID
	TreeID      uuid.UUID
	Kind        string
	CustomKind  string
	PlaceText   string
	Description string
	Date        *dateexpr.Expression
	Version     int64
}

// Participant — участник события с ролью и порядком в списке.
type Participant struct {
	PersonID uuid.UUID
	Role     string
	Position int
}

// EventInput — данные события для создания и полной замены при правке. Date
// необязательна; при Update отсутствие Date очищает дату события.
type EventInput struct {
	Kind        string
	CustomKind  string
	Date        *dateexpr.Input
	PlaceText   string
	Description string
}

// ParticipantInput — добавляемый участник события.
type ParticipantInput struct {
	PersonID uuid.UUID
	Role     string
	Position int
}

// RoleLookup возвращает роль пользователя в дереве. В сборке это
// trees.Service.RoleOf: любая ошибка означает, что дерево недоступно, и
// сервис событий отвечает ErrNotFound.
type RoleLookup interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// Service — доменные операции над событиями и участниками.
type Service struct {
	pool    *pgxpool.Pool
	roles   RoleLookup
	history revision.Recorder
}

// NewService создаёт сервис событий. roles обязателен для любой операции,
// history — для изменяющих: nil-журнал не даёт молча пропустить историю.
func NewService(pool *pgxpool.Pool, roles RoleLookup, history revision.Recorder) *Service {
	return &Service{pool: pool, roles: roles, history: history}
}

// Create создаёт событие с датой и участниками в одной транзакции. Нужен хотя
// бы один участник с ролью subject; каждый участник обязан быть персоной того
// же дерева. Создание требует права event.create.
func (s *Service) Create(ctx context.Context, actorID, treeID uuid.UUID, in EventInput, participants []ParticipantInput) (Event, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Event{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Event{}, err
	}

	kind, customKind, err := validateKind(in.Kind, in.CustomKind)
	if err != nil {
		return Event{}, err
	}
	normalized, err := normalizeParticipants(participants)
	if err != nil {
		return Event{}, err
	}
	date, err := parseDate(in.Date)
	if err != nil {
		return Event{}, err
	}

	role, err := s.role(ctx, actorID, treeID)
	if err != nil {
		return Event{}, err
	}
	if !authz.Can(role, authz.ActionEventCreate) {
		return Event{}, ErrForbidden
	}
	if err := s.ready(true); err != nil {
		return Event{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Event{}, fmt.Errorf("event: начать транзакцию создания: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	dateID, err := insertDate(ctx, tx, treeID, date)
	if err != nil {
		return Event{}, err
	}

	var event Event
	err = tx.QueryRow(ctx, `
INSERT INTO genealogy_event (tree_id, kind, custom_kind, date_id, place_text, description, version)
VALUES ($1, $2, $3, $4, $5, $6, 1)
RETURNING id, tree_id, kind, coalesce(custom_kind, ''), coalesce(place_text, ''),
          coalesce(description, ''), version`,
		treeID, kind, customKind, dateID, strings.TrimSpace(in.PlaceText), strings.TrimSpace(in.Description)).
		Scan(&event.ID, &event.TreeID, &event.Kind, &event.CustomKind, &event.PlaceText,
			&event.Description, &event.Version)
	if err != nil {
		return Event{}, fmt.Errorf("event: создать событие: %w", err)
	}
	event.Date = date

	if err := addParticipants(ctx, tx, treeID, event.ID, normalized); err != nil {
		return Event{}, err
	}

	snapshot, err := loadSnapshot(ctx, tx, event.ID, false)
	if err != nil {
		return Event{}, err
	}
	if err := s.record(ctx, tx, treeID, actorID, revision.ActionCreate, event.ID, nil, snapshot); err != nil {
		return Event{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Event{}, fmt.Errorf("event: зафиксировать создание: %w", err)
	}
	return event, nil
}

// Get возвращает событие и его участников. Чтение разрешено любому участнику
// дерева; посторонний и несуществующее событие неотличимы — ErrNotFound.
func (s *Service) Get(ctx context.Context, userID, eventID uuid.UUID) (Event, []Participant, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Event{}, nil, err
	}
	if err := validateID("события", eventID); err != nil {
		return Event{}, nil, err
	}
	if err := s.ready(false); err != nil {
		return Event{}, nil, err
	}

	event, err := loadEvent(ctx, s.pool, eventID, false)
	if err != nil {
		return Event{}, nil, err
	}
	role, err := s.role(ctx, userID, event.TreeID)
	if err != nil {
		return Event{}, nil, err
	}
	if !authz.Can(role, authz.ActionEventRead) {
		return Event{}, nil, ErrForbidden
	}

	participants, err := loadParticipants(ctx, s.pool, eventID)
	if err != nil {
		return Event{}, nil, err
	}
	return event, participants, nil
}

// List возвращает события дерева, свежие первыми. kind — необязательный
// фильтр по типу; limit/offset нормализуются (0 — значения по умолчанию).
// Чтение разрешено любому участнику дерева.
func (s *Service) List(ctx context.Context, userID, treeID uuid.UUID, kind string, limit, offset int) ([]Event, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	kind = strings.TrimSpace(kind)
	if kind != "" && !ValidKind(kind) {
		return nil, fmt.Errorf("%w: неизвестный тип события %q", ErrValidation, kind)
	}
	if err := s.ready(false); err != nil {
		return nil, err
	}

	role, err := s.role(ctx, userID, treeID)
	if err != nil {
		return nil, err
	}
	if !authz.Can(role, authz.ActionEventRead) {
		return nil, ErrForbidden
	}

	limit, offset = normalizePage(limit, offset)
	rows, err := s.pool.Query(ctx, eventSelect+`
WHERE e.tree_id = $1 AND e.deleted_at IS NULL AND ($2 = '' OR e.kind = $2)
ORDER BY e.created_at DESC, e.id
LIMIT $3 OFFSET $4`, treeID, kind, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("event: список событий: %w", err)
	}
	defer rows.Close()

	list := make([]Event, 0)
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("event: прочитать событие: %w", err)
		}
		list = append(list, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("event: список событий: %w", err)
	}
	return list, nil
}

// ListForPerson возвращает события, в которых участвует персона, свежие
// первыми. Дерево определяется по самой персоне; посторонний неотличим от
// несуществующей персоны — ErrNotFound. Чтение разрешено участнику дерева.
func (s *Service) ListForPerson(ctx context.Context, userID, personID uuid.UUID, limit, offset int) ([]Event, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("персоны", personID); err != nil {
		return nil, err
	}
	if err := s.ready(false); err != nil {
		return nil, err
	}

	var treeID uuid.UUID
	err := s.pool.QueryRow(ctx,
		`SELECT tree_id FROM person WHERE id = $1 AND deleted_at IS NULL`, personID).Scan(&treeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("event: дерево персоны: %w", err)
	}

	role, err := s.role(ctx, userID, treeID)
	if err != nil {
		return nil, err
	}
	if !authz.Can(role, authz.ActionEventRead) {
		return nil, ErrForbidden
	}

	limit, offset = normalizePage(limit, offset)
	rows, err := s.pool.Query(ctx, eventSelect+`
WHERE e.tree_id = $1 AND e.deleted_at IS NULL
  AND EXISTS (SELECT 1 FROM event_participant p WHERE p.event_id = e.id AND p.person_id = $2)
ORDER BY e.created_at DESC, e.id
LIMIT $3 OFFSET $4`, treeID, personID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("event: события персоны: %w", err)
	}
	defer rows.Close()

	list := make([]Event, 0)
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, fmt.Errorf("event: прочитать событие: %w", err)
		}
		list = append(list, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("event: события персоны: %w", err)
	}
	return list, nil
}

// Update заменяет данные события: тип, дату, место и описание. Дата всегда
// пишется новой строкой date_expression, version увеличивается на единицу;
// участники меняются отдельными методами. Требуется право event.update.
func (s *Service) Update(ctx context.Context, actorID, eventID uuid.UUID, in EventInput) (Event, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Event{}, err
	}
	if err := validateID("события", eventID); err != nil {
		return Event{}, err
	}

	kind, customKind, err := validateKind(in.Kind, in.CustomKind)
	if err != nil {
		return Event{}, err
	}
	date, err := parseDate(in.Date)
	if err != nil {
		return Event{}, err
	}
	if err := s.ready(true); err != nil {
		return Event{}, err
	}

	treeID, err := eventTree(ctx, s.pool, eventID)
	if err != nil {
		return Event{}, err
	}
	role, err := s.role(ctx, actorID, treeID)
	if err != nil {
		return Event{}, err
	}
	if !authz.Can(role, authz.ActionEventUpdate) {
		return Event{}, ErrForbidden
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Event{}, fmt.Errorf("event: начать транзакцию правки: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	before, err := loadSnapshot(ctx, tx, eventID, true)
	if err != nil {
		return Event{}, err
	}

	dateID, err := insertDate(ctx, tx, treeID, date)
	if err != nil {
		return Event{}, err
	}
	var version int64
	err = tx.QueryRow(ctx, `
UPDATE genealogy_event
SET kind = $2, custom_kind = $3, date_id = $4, place_text = $5, description = $6,
    version = version + 1
WHERE id = $1 AND deleted_at IS NULL
RETURNING version`,
		eventID, kind, customKind, dateID, strings.TrimSpace(in.PlaceText), strings.TrimSpace(in.Description)).
		Scan(&version)
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, fmt.Errorf("event: обновить событие: %w", err)
	}

	after, err := loadSnapshot(ctx, tx, eventID, false)
	if err != nil {
		return Event{}, err
	}
	if err := s.record(ctx, tx, treeID, actorID, revision.ActionUpdate, eventID, before, after); err != nil {
		return Event{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Event{}, fmt.Errorf("event: зафиксировать правку: %w", err)
	}

	return eventFromSnapshot(after), nil
}

// Delete мягко удаляет событие: строка и участники остаются в базе, но API их
// больше не отдаёт. Требуется право event.delete.
func (s *Service) Delete(ctx context.Context, actorID, eventID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("события", eventID); err != nil {
		return err
	}
	if err := s.ready(true); err != nil {
		return err
	}

	treeID, err := eventTree(ctx, s.pool, eventID)
	if err != nil {
		return err
	}
	role, err := s.role(ctx, actorID, treeID)
	if err != nil {
		return err
	}
	if !authz.Can(role, authz.ActionEventDelete) {
		return ErrForbidden
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("event: начать транзакцию удаления: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	before, err := loadSnapshot(ctx, tx, eventID, true)
	if err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `
UPDATE genealogy_event
SET deleted_at = now(), version = version + 1
WHERE id = $1 AND deleted_at IS NULL`, eventID)
	if err != nil {
		return fmt.Errorf("event: удалить событие: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := s.record(ctx, tx, treeID, actorID, revision.ActionDelete, eventID, before, nil); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("event: зафиксировать удаление: %w", err)
	}
	return nil
}

// AddParticipant добавляет участника к событию. Персона обязана принадлежать
// тому же дереву и не быть удалённой; повтор (персона + роль) отклоняется.
// Требуется право event.update.
func (s *Service) AddParticipant(ctx context.Context, actorID, eventID uuid.UUID, in ParticipantInput) (Participant, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Participant{}, err
	}
	if err := validateID("события", eventID); err != nil {
		return Participant{}, err
	}
	if err := validateID("персоны", in.PersonID); err != nil {
		return Participant{}, err
	}
	if err := validateRole(in.Role); err != nil {
		return Participant{}, err
	}
	if in.Position < 0 {
		return Participant{}, fmt.Errorf("%w: позиция не может быть отрицательной", ErrValidation)
	}
	participant := Participant{
		PersonID: in.PersonID,
		Role:     strings.TrimSpace(in.Role),
		Position: in.Position,
	}
	if err := s.ready(true); err != nil {
		return Participant{}, err
	}

	treeID, err := eventTree(ctx, s.pool, eventID)
	if err != nil {
		return Participant{}, err
	}
	role, err := s.role(ctx, actorID, treeID)
	if err != nil {
		return Participant{}, err
	}
	if !authz.Can(role, authz.ActionEventUpdate) {
		return Participant{}, ErrForbidden
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Participant{}, fmt.Errorf("event: начать транзакцию добавления участника: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	before, err := loadSnapshot(ctx, tx, eventID, true)
	if err != nil {
		return Participant{}, err
	}
	if err := ensurePerson(ctx, tx, treeID, participant.PersonID); err != nil {
		return Participant{}, err
	}
	_, err = tx.Exec(ctx, `
INSERT INTO event_participant (event_id, person_id, role, position)
VALUES ($1, $2, $3, $4)`, eventID, participant.PersonID, participant.Role, participant.Position)
	if err != nil {
		if isUniqueViolation(err) {
			return Participant{}, fmt.Errorf("%w: участник с такой ролью уже есть", ErrValidation)
		}
		return Participant{}, fmt.Errorf("event: добавить участника: %w", err)
	}
	if err := bumpVersion(ctx, tx, eventID); err != nil {
		return Participant{}, err
	}

	after, err := loadSnapshot(ctx, tx, eventID, false)
	if err != nil {
		return Participant{}, err
	}
	if err := s.record(ctx, tx, treeID, actorID, revision.ActionUpdate, eventID, before, after); err != nil {
		return Participant{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Participant{}, fmt.Errorf("event: зафиксировать добавление участника: %w", err)
	}
	return participant, nil
}

// RemoveParticipant удаляет участника события по паре «персона + роль».
// Последнего subject удалить нельзя: событие без субъекта теряет смысл.
// Требуется право event.update.
func (s *Service) RemoveParticipant(ctx context.Context, actorID, eventID, personID uuid.UUID, role string) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("события", eventID); err != nil {
		return err
	}
	if err := validateID("персоны", personID); err != nil {
		return err
	}
	if err := validateRole(role); err != nil {
		return err
	}
	role = strings.TrimSpace(role)
	if err := s.ready(true); err != nil {
		return err
	}

	treeID, err := eventTree(ctx, s.pool, eventID)
	if err != nil {
		return err
	}
	actorRole, err := s.role(ctx, actorID, treeID)
	if err != nil {
		return err
	}
	if !authz.Can(actorRole, authz.ActionEventUpdate) {
		return ErrForbidden
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("event: начать транзакцию удаления участника: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	before, err := loadSnapshot(ctx, tx, eventID, true)
	if err != nil {
		return err
	}
	if !hasParticipant(before.Participants, personID, role) {
		return ErrNotFound
	}
	if role == RoleSubject && subjectCount(before.Participants) <= 1 {
		return fmt.Errorf("%w: у события должен остаться хотя бы один субъект", ErrValidation)
	}

	tag, err := tx.Exec(ctx, `
DELETE FROM event_participant
WHERE event_id = $1 AND person_id = $2 AND role = $3`, eventID, personID, role)
	if err != nil {
		return fmt.Errorf("event: удалить участника: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := bumpVersion(ctx, tx, eventID); err != nil {
		return err
	}

	after, err := loadSnapshot(ctx, tx, eventID, false)
	if err != nil {
		return err
	}
	if err := s.record(ctx, tx, treeID, actorID, revision.ActionUpdate, eventID, before, after); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("event: зафиксировать удаление участника: %w", err)
	}
	return nil
}

// eventSelect — общий SELECT события с датой. Порядок столбцов важен:
// scanEvent читает их ровно в этом порядке.
const eventSelect = `
SELECT e.id, e.tree_id, e.kind, coalesce(e.custom_kind, ''), coalesce(e.place_text, ''),
       coalesce(e.description, ''), e.version,
       d.raw_text, coalesce(d.calendar, 'unknown'), coalesce(d.precision, 'unknown'),
       coalesce(d.qualifier, 'unknown'), d.earliest_date, d.latest_date,
       coalesce(d.comment, '')
FROM genealogy_event e
LEFT JOIN date_expression d ON d.id = e.date_id`

// scanEvent читает событие из строки eventSelect.
func scanEvent(row pgx.Row) (Event, error) {
	var (
		event                          Event
		raw                            pgtype.Text
		calendar, precision, qualifier pgtype.Text
		earliest, latest               pgtype.Date
		comment                        pgtype.Text
	)
	if err := row.Scan(&event.ID, &event.TreeID, &event.Kind, &event.CustomKind,
		&event.PlaceText, &event.Description, &event.Version,
		&raw, &calendar, &precision, &qualifier, &earliest, &latest, &comment); err != nil {
		return Event{}, err
	}
	if raw.Valid {
		event.Date = &dateexpr.Expression{
			Raw:       raw.String,
			Calendar:  textOr(calendar, dateexpr.CalendarUnknown),
			Precision: textOr(precision, dateexpr.PrecisionUnknown),
			Qualifier: textOr(qualifier, dateexpr.QualifierUnknown),
			Earliest:  datePtr(earliest),
			Latest:    datePtr(latest),
			Comment:   comment.String,
		}
	}
	return event, nil
}

// textOr возвращает строку pgtype.Text или значение по умолчанию для NULL.
func textOr(value pgtype.Text, fallback string) string {
	if !value.Valid || value.String == "" {
		return fallback
	}
	return value.String
}

// datePtr переводит nullable-дату базы в указатель на time.Time.
func datePtr(value pgtype.Date) *time.Time {
	if !value.Valid {
		return nil
	}
	t := value.Time.UTC()
	return &t
}

// querier — общий интерфейс пула и транзакции для чтения и записи.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// loadEvent читает событие по id. lock включает FOR UPDATE OF e: строка
// блокируется до конца транзакции, чтобы version и участники не разъехались.
func loadEvent(ctx context.Context, q querier, eventID uuid.UUID, lock bool) (Event, error) {
	query := eventSelect + ` WHERE e.id = $1 AND e.deleted_at IS NULL`
	if lock {
		query += ` FOR UPDATE OF e`
	}
	event, err := scanEvent(q.QueryRow(ctx, query, eventID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	if err != nil {
		return Event{}, fmt.Errorf("event: прочитать событие: %w", err)
	}
	return event, nil
}

// eventTree возвращает дерево события, не раскрывая его данных. Удалённое
// событие неотличимо от несуществующего.
func eventTree(ctx context.Context, q querier, eventID uuid.UUID) (uuid.UUID, error) {
	var treeID uuid.UUID
	err := q.QueryRow(ctx, `
SELECT tree_id FROM genealogy_event WHERE id = $1 AND deleted_at IS NULL`, eventID).Scan(&treeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("event: найти событие: %w", err)
	}
	return treeID, nil
}

// loadParticipants читает участников события в порядке позиции.
func loadParticipants(ctx context.Context, q querier, eventID uuid.UUID) ([]Participant, error) {
	rows, err := q.Query(ctx, `
SELECT person_id, role, position
FROM event_participant
WHERE event_id = $1
ORDER BY position, person_id, role`, eventID)
	if err != nil {
		return nil, fmt.Errorf("event: участники события: %w", err)
	}
	defer rows.Close()

	participants := make([]Participant, 0)
	for rows.Next() {
		var participant Participant
		if err := rows.Scan(&participant.PersonID, &participant.Role, &participant.Position); err != nil {
			return nil, fmt.Errorf("event: прочитать участника: %w", err)
		}
		participants = append(participants, participant)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("event: участники события: %w", err)
	}
	return participants, nil
}

// loadSnapshot собирает состояние события для журнала revision.
func loadSnapshot(ctx context.Context, q querier, eventID uuid.UUID, lock bool) (eventSnapshot, error) {
	event, err := loadEvent(ctx, q, eventID, lock)
	if err != nil {
		return eventSnapshot{}, err
	}
	participants, err := loadParticipants(ctx, q, eventID)
	if err != nil {
		return eventSnapshot{}, err
	}
	return snapshotOf(event, participants), nil
}

// insertDate пишет date_expression и возвращает её id. nil-дата — NULL в
// genealogy_event.date_id: отсутствие даты допустимо.
func insertDate(ctx context.Context, q querier, treeID uuid.UUID, date *dateexpr.Expression) (any, error) {
	if date == nil {
		return nil, nil
	}
	var dateID uuid.UUID
	err := q.QueryRow(ctx, `
INSERT INTO date_expression (tree_id, raw_text, calendar, precision, qualifier,
                             earliest_date, latest_date, comment)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING id`,
		treeID, date.Raw, date.Calendar, date.Precision, date.Qualifier,
		nullableTime(date.Earliest), nullableTime(date.Latest), date.Comment).
		Scan(&dateID)
	if err != nil {
		return nil, fmt.Errorf("event: сохранить дату: %w", err)
	}
	return dateID, nil
}

// nullableTime превращает необязательную границу в аргумент запроса.
func nullableTime(value *time.Time) any {
	if value == nil {
		return nil
	}
	return *value
}

// addParticipants проверяет, что персоны принадлежат дереву, и пишет всех
// участников. Ошибка откатывает всю транзакцию создания.
func addParticipants(ctx context.Context, q querier, treeID, eventID uuid.UUID, participants []Participant) error {
	for _, participant := range participants {
		if err := ensurePerson(ctx, q, treeID, participant.PersonID); err != nil {
			return err
		}
		if _, err := q.Exec(ctx, `
INSERT INTO event_participant (event_id, person_id, role, position)
VALUES ($1, $2, $3, $4)`, eventID, participant.PersonID, participant.Role, participant.Position); err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: участник с такой ролью уже есть", ErrValidation)
			}
			return fmt.Errorf("event: добавить участника: %w", err)
		}
	}
	return nil
}

// ensurePerson проверяет, что персона существует, принадлежит тому же дереву и
// не удалена. Внешний ключ такого не гарантирует: person_id глобальный.
func ensurePerson(ctx context.Context, q querier, treeID, personID uuid.UUID) error {
	var exists bool
	err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM person
    WHERE id = $1 AND tree_id = $2 AND deleted_at IS NULL
)`, personID, treeID).Scan(&exists)
	if err != nil {
		return fmt.Errorf("event: проверить персону: %w", err)
	}
	if !exists {
		return fmt.Errorf("%w: участник должен быть персоной этого дерева", ErrValidation)
	}
	return nil
}

// bumpVersion увеличивает version события при изменении состава участников:
// версия — признак изменения агрегата, а не только полей строки.
func bumpVersion(ctx context.Context, q querier, eventID uuid.UUID) error {
	if _, err := q.Exec(ctx, `
UPDATE genealogy_event SET version = version + 1 WHERE id = $1`, eventID); err != nil {
		return fmt.Errorf("event: обновить версию события: %w", err)
	}
	return nil
}

// role возвращает роль пользователя в дереве. Любая ошибка RoleLookup
// трактуется как недоступность дерева: наружу отдаётся ErrNotFound, а причина
// остаётся в отладочном логе. Так чужое дерево неотличимо от несуществующего.
func (s *Service) role(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error) {
	if s.roles == nil {
		return "", errors.New("event: сервис не настроен: нет проверки ролей")
	}
	role, err := s.roles.RoleOf(ctx, userID, treeID)
	if err != nil {
		slog.Default().Debug("event: дерево недоступно",
			"tree_id", treeID,
			"user_id", userID,
			"error", err,
			"request_id", httpx.RequestIDFromContext(ctx),
		)
		return "", fmt.Errorf("%w: дерево недоступно", ErrNotFound)
	}
	return role, nil
}

// ready проверяет, что сервис собран с нужными зависимостями. Проверка идёт
// после валидации и проверки прав: некорректный запрос не должен зависеть от
// состояния базы.
func (s *Service) ready(write bool) error {
	if s.pool == nil {
		return errors.New("event: сервис не настроен: нет подключения к базе")
	}
	if write && s.history == nil {
		return errors.New("event: сервис не настроен: нет журнала изменений")
	}
	return nil
}

// record пишет строку истории в транзакции операции.
func (s *Service) record(ctx context.Context, tx pgx.Tx, treeID, actorID uuid.UUID,
	action string, eventID uuid.UUID, before, after any) error {
	if s.history == nil {
		return errors.New("event: журнал изменений не подключён")
	}
	if err := s.history.Record(ctx, tx, revision.Entry{
		TreeID:     treeID,
		ActorID:    actorID,
		EntityType: EntityType,
		EntityID:   eventID,
		Action:     action,
		Before:     before,
		After:      after,
	}); err != nil {
		return fmt.Errorf("event: запись истории: %w", err)
	}
	return nil
}

// eventSnapshot — состояние события для JSON журнала revision.
type eventSnapshot struct {
	ID           uuid.UUID             `json:"id"`
	TreeID       uuid.UUID             `json:"treeId"`
	Kind         string                `json:"kind"`
	CustomKind   string                `json:"customKind,omitempty"`
	Date         *dateSnapshot         `json:"date,omitempty"`
	PlaceText    string                `json:"placeText,omitempty"`
	Description  string                `json:"description,omitempty"`
	Version      int64                 `json:"version"`
	Participants []participantSnapshot `json:"participants"`
}

// participantSnapshot — участник в журнале revision.
type participantSnapshot struct {
	PersonID uuid.UUID `json:"personId"`
	Role     string    `json:"role"`
	Position int       `json:"position"`
}

// dateSnapshot — дата в журнале revision: даты печатаются как YYYY-MM-DD.
type dateSnapshot struct {
	Raw       string  `json:"raw"`
	Calendar  string  `json:"calendar"`
	Precision string  `json:"precision"`
	Qualifier string  `json:"qualifier"`
	Earliest  *string `json:"earliest,omitempty"`
	Latest    *string `json:"latest,omitempty"`
	Comment   string  `json:"comment,omitempty"`
}

// snapshotOf переводит доменные значения в снимок журнала.
func snapshotOf(event Event, participants []Participant) eventSnapshot {
	snapshot := eventSnapshot{
		ID:           event.ID,
		TreeID:       event.TreeID,
		Kind:         event.Kind,
		CustomKind:   event.CustomKind,
		PlaceText:    event.PlaceText,
		Description:  event.Description,
		Version:      event.Version,
		Participants: make([]participantSnapshot, 0, len(participants)),
	}
	if event.Date != nil {
		snapshot.Date = &dateSnapshot{
			Raw:       event.Date.Raw,
			Calendar:  event.Date.Calendar,
			Precision: event.Date.Precision,
			Qualifier: event.Date.Qualifier,
			Earliest:  formatDatePtr(event.Date.Earliest),
			Latest:    formatDatePtr(event.Date.Latest),
			Comment:   event.Date.Comment,
		}
	}
	for _, participant := range participants {
		snapshot.Participants = append(snapshot.Participants, participantSnapshot{
			PersonID: participant.PersonID,
			Role:     participant.Role,
			Position: participant.Position,
		})
	}
	return snapshot
}

// eventFromSnapshot восстанавливает событие из снимка после правки.
func eventFromSnapshot(snapshot eventSnapshot) Event {
	event := Event{
		ID:          snapshot.ID,
		TreeID:      snapshot.TreeID,
		Kind:        snapshot.Kind,
		CustomKind:  snapshot.CustomKind,
		PlaceText:   snapshot.PlaceText,
		Description: snapshot.Description,
		Version:     snapshot.Version,
	}
	if snapshot.Date != nil {
		event.Date = &dateexpr.Expression{
			Raw:       snapshot.Date.Raw,
			Calendar:  snapshot.Date.Calendar,
			Precision: snapshot.Date.Precision,
			Qualifier: snapshot.Date.Qualifier,
			Earliest:  parseDatePtr(snapshot.Date.Earliest),
			Latest:    parseDatePtr(snapshot.Date.Latest),
			Comment:   snapshot.Date.Comment,
		}
	}
	return event
}

// formatDatePtr печатает необязательную дату как YYYY-MM-DD.
func formatDatePtr(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.Format("2006-01-02")
	return &formatted
}

// parseDatePtr разбирает дату снимка; снимок создаётся этим же пакетом, поэтому
// ошибка разбора означает порчу памяти и панику не вызывает — дата остаётся nil.
func parseDatePtr(value *string) *time.Time {
	if value == nil {
		return nil
	}
	parsed, err := time.Parse("2006-01-02", *value)
	if err != nil {
		return nil
	}
	return &parsed
}

// subjectCount считает участников с ролью subject.
func subjectCount(participants []participantSnapshot) int {
	count := 0
	for _, participant := range participants {
		if participant.Role == RoleSubject {
			count++
		}
	}
	return count
}

// hasParticipant сообщает, есть ли в снимке участник с парой «персона + роль».
func hasParticipant(participants []participantSnapshot, personID uuid.UUID, role string) bool {
	for _, participant := range participants {
		if participant.PersonID == personID && participant.Role == role {
			return true
		}
	}
	return false
}

// normalizeParticipants проверяет участников создания: минимум один, без
// повторов пары «персона + роль», минимум один subject.
func normalizeParticipants(in []ParticipantInput) ([]Participant, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("%w: событие должно иметь хотя бы одного участника", ErrValidation)
	}
	participants := make([]Participant, 0, len(in))
	seen := make(map[[2]string]bool, len(in))
	subjects := 0
	for _, item := range in {
		if err := validateID("персоны", item.PersonID); err != nil {
			return nil, err
		}
		if err := validateRole(item.Role); err != nil {
			return nil, err
		}
		if item.Position < 0 {
			return nil, fmt.Errorf("%w: позиция участника не может быть отрицательной", ErrValidation)
		}
		role := strings.TrimSpace(item.Role)
		key := [2]string{item.PersonID.String(), role}
		if seen[key] {
			return nil, fmt.Errorf("%w: участник %s с ролью %q указан дважды", ErrValidation, item.PersonID, role)
		}
		seen[key] = true
		if role == RoleSubject {
			subjects++
		}
		participants = append(participants, Participant{
			PersonID: item.PersonID,
			Role:     role,
			Position: item.Position,
		})
	}
	if subjects == 0 {
		return nil, fmt.Errorf("%w: нужен хотя бы один участник с ролью %q", ErrValidation, RoleSubject)
	}
	return participants, nil
}

// validateKind проверяет тип события и сочетание с custom_kind. Для kind=custom
// custom_kind обязателен; для остальных типов очищается, чтобы в базе не
// оставалось значения, не имеющего смысла.
func validateKind(kind, customKind string) (string, string, error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return "", "", fmt.Errorf("%w: тип события не указан", ErrValidation)
	}
	if !ValidKind(kind) {
		return "", "", fmt.Errorf("%w: неизвестный тип события %q", ErrValidation, kind)
	}
	customKind = strings.TrimSpace(customKind)
	if kind == KindCustom {
		if customKind == "" {
			return "", "", fmt.Errorf("%w: для типа custom нужен customKind", ErrValidation)
		}
		return kind, customKind, nil
	}
	return kind, "", nil
}

// parseDate разбирает дату события. nil — дата не указана.
func parseDate(in *dateexpr.Input) (*dateexpr.Expression, error) {
	if in == nil {
		return nil, nil
	}
	expression, err := dateexpr.Parse(*in)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrValidation, err)
	}
	return &expression, nil
}

// ValidKind сообщает, входит ли тип в набор спеки.
func ValidKind(kind string) bool {
	switch kind {
	case KindBirth, KindDeath, KindMarriage, KindDivorce, KindResidence,
		KindEducation, KindOccupation, KindMilitary, KindMigration, KindAward, KindCustom:
		return true
	default:
		return false
	}
}

// ValidRole сообщает, входит ли роль участника в набор спеки.
func ValidRole(role string) bool {
	switch role {
	case RoleSubject, RoleSpouse, RoleChild, RoleParent, RoleWitness, RoleOfficiant, RoleOther:
		return true
	default:
		return false
	}
}

// validateRole проверяет роль участника.
func validateRole(role string) error {
	role = strings.TrimSpace(role)
	if !ValidRole(role) {
		return fmt.Errorf("%w: неизвестная роль участника %q", ErrValidation, role)
	}
	return nil
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}

// normalizePage приводит limit/offset к допустимым значениям.
func normalizePage(limit, offset int) (int, int) {
	if limit <= 0 {
		limit = DefaultLimit
	}
	if limit > MaxLimit {
		limit = MaxLimit
	}
	if offset < 0 {
		offset = 0
	}
	return limit, offset
}

// isUniqueViolation сообщает, что ошибка — нарушение уникального ключа.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
