// Package assertion — утверждения LINORIAN и доказательства к ним.
//
// Утверждение (assertion) — то, что мы утверждаем о субъекте: персоне,
// событии, союзе или месте. Предикат называет, что именно утверждается (имя,
// рождение, брак, занятие, …), value хранит значение в JSON, display_text —
// готовую строку для показа. Статус достоверности берётся из фиксированного
// набора; единой «вероятности истинности» в модели нет.
//
// Субъект полиморфен (subject_type + subject_id), внешнего ключа в схеме нет:
// сервис проверяет SQL-запросом, что субъект существует в том же дереве и не
// удалён. Иначе между деревьями можно было бы сослаться на чужую запись, а
// «висячее» утверждение пережило бы удаление субъекта.
//
// Доказательство (assertion_evidence) связывает утверждение с цитатой и
// направлением supports/refutes. У одного утверждения одновременно могут быть
// и поддерживающие, и опровергающие свидетельства: факт и мнение различаются
// не наличием доказательств, а статусом и историей.
//
// Доступ: чтение — ActionAssertionRead, создание — ActionAssertionCreate,
// правка и изменение состава доказательств — ActionAssertionUpdate, удаление —
// ActionAssertionDelete. Роль приходит через RoleLookup; чужое дерево
// неотличимо от несуществующего (ErrNotFound). Отдельный предохранитель:
// статусы confirmed/disputed/refuted выставляет только tree_admin или editor,
// даже когда researcher вправе создавать и править утверждение.
//
// Каждое изменение пишет строку в revision в той же транзакции, что и само
// изменение: откат бизнес-операции откатывает и историю. Изменения состава
// доказательств тоже попадают в историю как update утверждения, а в
// before/after записывается утверждение вместе с составом доказательств.
//
// Пакет работает со схемой миграций 00006–00012: person, genealogy_event,
// family_union, place, source, citation, assertion, assertion_evidence,
// revision.
package assertion

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// EntityTypeAssertion — тип сущности в журнале изменений revision.
	// Строка совпадает с именем таблицы, чтобы историю можно было читать
	// напрямую.
	EntityTypeAssertion = "assertion"

	// Типы субъектов утверждения. Совпадают с CHECK assertion_subject_type_valid.
	SubjectPerson = "person"
	SubjectEvent  = "event"
	SubjectUnion  = "union"
	SubjectPlace  = "place"

	// Статусы достоверности. Совпадают с CHECK assertion_status_valid.
	// «Не проверено» — честное значение по умолчанию: утверждение можно
	// зафиксировать, не выдавая его за подтверждённый факт.
	StatusUnverified = "unverified"
	StatusHypothesis = "hypothesis"
	StatusProbable   = "probable"
	StatusConfirmed  = "confirmed"
	StatusDisputed   = "disputed"
	StatusRefuted    = "refuted"

	// defaultStatus — статус утверждения, если он не задан.
	defaultStatus = StatusUnverified

	// Направления доказательства. Совпадают с CHECK
	// assertion_evidence_direction_valid.
	DirectionSupports = "supports"
	DirectionRefutes  = "refutes"
)

// Ошибки доменного слоя. HTTP-слой переводит их в статусы, не раскрывая
// существование чужих деревьев и утверждений.
var (
	// ErrNotFound — сущность не найдена, мягко удалена или недоступна
	// пользователю. Чужое дерево выглядит так же, как несуществующее.
	ErrNotFound = errors.New("assertion: не найдено")
	// ErrForbidden — пользователь видит дерево, но действие ему не разрешено,
	// в том числе когда researcher пытается выставить подтверждённый статус.
	ErrForbidden = errors.New("assertion: действие запрещено")
	// ErrValidation — некорректные входные данные: значения справочников,
	// пустые идентификаторы, value не JSON-объект, субъект или цитата из
	// другого дерева.
	ErrValidation = errors.New("assertion: некорректные данные")
	// ErrConflict — запись уже существует: такая пара (утверждение, цитата,
	// направление) уже есть в доказательствах.
	ErrConflict = errors.New("assertion: конфликт данных")
	// ErrVersionConflict — ожидаемая версия утверждения не совпала с текущей:
	// утверждение изменил кто-то другой. Это не ошибка ввода, а сигнал
	// перечитать данные.
	ErrVersionConflict = errors.New("assertion: конфликт версий")
)

// Assertion — утверждение о субъекте дерева.
type Assertion struct {
	ID           uuid.UUID
	TreeID       uuid.UUID
	SubjectType  string
	Predicate    string
	SubjectID    uuid.UUID
	Value        json.RawMessage
	DisplayText  string
	Status       string
	AuthorUserID *uuid.UUID
	Version      int64
}

// Evidence — доказательство утверждения: цитата и её направление. Note
// поясняет, что именно подтверждает или опровергает цитата.
type Evidence struct {
	AssertionID uuid.UUID
	CitationID  uuid.UUID
	Direction   string
	Note        string
}

// Input — данные нового утверждения. Пустой Status означает unverified;
// пустой DisplayText выводится из Value компактным JSON.
type Input struct {
	SubjectType string
	SubjectID   uuid.UUID
	Predicate   string
	Value       json.RawMessage
	DisplayText string
	Status      string
}

// UpdateInput — изменяемые поля утверждения. Субъект после создания не
// меняется: утверждение о другом субъекте — это другое утверждение.
// Version используется только в Update: 0 — не проверять версию,
// положительное число — ожидаемая текущая версия (оптимистичная блокировка).
type UpdateInput struct {
	Predicate   string
	Value       json.RawMessage
	DisplayText string
	Status      string
	Version     int64
}

// RoleLookup — проверка роли пользователя в дереве. Интерфейс реализует
// пакет trees; assertion не обращается к его таблицам напрямую.
//
// Любая ошибка RoleOf трактуется как отсутствие доступа: сервис не отличает
// чужое дерево от несуществующего и не раскрывает их существование наружу.
type RoleLookup interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// Service — доменные операции над утверждениями и их доказательствами.
type Service struct {
	pool    *pgxpool.Pool
	roles   RoleLookup
	history revision.Recorder
}

// NewService создаёт сервис поверх пула PostgreSQL. history может быть nil:
// тогда история не пишется (режим тестов без журнала). В рабочем контуре
// передаётся revision.New(pool).
func NewService(pool *pgxpool.Pool, roles RoleLookup, history revision.Recorder) *Service {
	return &Service{pool: pool, roles: roles, history: history}
}

// assertionColumns — единый порядок столбцов для чтения и возврата
// утверждения. Держим его в одном месте, чтобы scanAssertion не расходился
// с SELECT и RETURNING.
const assertionColumns = `id, tree_id, subject_type, subject_id, predicate, value, display_text, status, author_user_id, version`

// subjectTables — таблицы субъектов утверждения. Значение подставляется в SQL
// только после проверки subjectType по этому же набору, поэтому конкатенация
// безопасна: пользовательская строка в запрос не попадает.
var subjectTables = map[string]string{
	SubjectPerson: "person",
	SubjectEvent:  "genealogy_event",
	SubjectUnion:  "family_union",
	SubjectPlace:  "place",
}

// assertionRecord — представление утверждения в журнале изменений. Отдельный
// тип нужен, чтобы JSON истории был стабильным и не зависел от имён полей
// доменной модели. Evidence входит в снимок: изменение состава доказательств
// видно в истории как update утверждения.
type assertionRecord struct {
	ID           uuid.UUID        `json:"id"`
	TreeID       uuid.UUID        `json:"treeId"`
	SubjectType  string           `json:"subjectType"`
	SubjectID    uuid.UUID        `json:"subjectId"`
	Predicate    string           `json:"predicate"`
	Value        json.RawMessage  `json:"value"`
	DisplayText  string           `json:"displayText"`
	Status       string           `json:"status"`
	AuthorUserID *uuid.UUID       `json:"authorUserId"`
	Version      int64            `json:"version"`
	Evidence     []evidenceRecord `json:"evidence"`
}

// evidenceRecord — представление доказательства в журнале изменений.
type evidenceRecord struct {
	AssertionID uuid.UUID `json:"assertionId"`
	CitationID  uuid.UUID `json:"citationId"`
	Direction   string    `json:"direction"`
	Note        string    `json:"note"`
}

// Create создаёт утверждение о субъекте дерева. Субъект обязан существовать в
// этом же дереве и не быть удалённым. Статусы confirmed/disputed/refuted
// доступны только tree_admin и editor; researcher получит ErrForbidden.
// Автором записывается актор, версия нового утверждения — 1.
func (s *Service) Create(ctx context.Context, actorID, treeID uuid.UUID, in Input) (Assertion, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Assertion{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Assertion{}, err
	}
	input, err := validateInput(in)
	if err != nil {
		return Assertion{}, err
	}

	role, err := s.requireTree(ctx, actorID, treeID, authz.ActionAssertionCreate)
	if err != nil {
		return Assertion{}, err
	}
	if requiresEditorForStatus(input.Status) && !canSetRestrictedStatus(role) {
		return Assertion{}, fmt.Errorf("%w: статус %q может выставлять только tree_admin или editor",
			ErrForbidden, input.Status)
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Assertion{}, fmt.Errorf("assertion: начать транзакцию создания: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := requireSubjectInTree(ctx, tx, input.SubjectType, input.SubjectID, treeID); err != nil {
		return Assertion{}, err
	}

	created, err := scanAssertion(tx.QueryRow(ctx, `
INSERT INTO assertion (tree_id, subject_type, subject_id, predicate, value,
                       display_text, status, author_user_id, version)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, 1)
RETURNING `+assertionColumns,
		treeID, input.SubjectType, input.SubjectID, input.Predicate, input.Value,
		input.DisplayText, input.Status, actorID))
	switch {
	case isForeignKeyViolation(err):
		return Assertion{}, fmt.Errorf("%w: дерево утверждения не найдено", ErrValidation)
	case err != nil:
		return Assertion{}, fmt.Errorf("assertion: создать утверждение: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     treeID,
		ActorID:    actorID,
		EntityType: EntityTypeAssertion,
		EntityID:   created.ID,
		Action:     revision.ActionCreate,
		After:      assertionToRecord(created, nil),
	}); err != nil {
		return Assertion{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Assertion{}, fmt.Errorf("assertion: зафиксировать создание: %w", err)
	}
	return created, nil
}

// Get возвращает неудалённое утверждение. Доступно любой роли дерева; для
// чужого дерева и удалённого утверждения — ErrNotFound. Доказательства
// читаются отдельно методом Evidence.
func (s *Service) Get(ctx context.Context, userID, assertionID uuid.UUID) (Assertion, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Assertion{}, err
	}
	if err := validateID("утверждения", assertionID); err != nil {
		return Assertion{}, err
	}

	item, err := assertionByID(ctx, s.pool, assertionID)
	if err != nil {
		return Assertion{}, err
	}
	if _, err := s.requireTree(ctx, userID, item.TreeID, authz.ActionAssertionRead); err != nil {
		return Assertion{}, err
	}
	return item, nil
}

// List возвращает неудалённые утверждения дерева, свежие первыми.
//
// subjectType и subjectID — необязательный фильтр по субъекту: оба заданы —
// только утверждения этого субъекта; оба пусты — все утверждения дерева;
// задан ровно один — ErrValidation. Это даёт и карточку персоны, и общий
// исследовательский список без отдельного метода.
func (s *Service) List(ctx context.Context, userID, treeID uuid.UUID, subjectType string, subjectID uuid.UUID) ([]Assertion, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	filterType, filterID, err := normalizeSubjectFilter(subjectType, subjectID)
	if err != nil {
		return nil, err
	}
	if _, err := s.requireTree(ctx, userID, treeID, authz.ActionAssertionRead); err != nil {
		return nil, err
	}

	query := `
SELECT ` + assertionColumns + `
FROM assertion
WHERE tree_id = $1 AND deleted_at IS NULL`
	args := []any{treeID}
	if filterType != "" {
		query += ` AND subject_type = $2 AND subject_id = $3`
		args = append(args, filterType, filterID)
	}
	query += ` ORDER BY created_at DESC, id`

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("assertion: список утверждений: %w", err)
	}
	defer rows.Close()

	items := make([]Assertion, 0)
	for rows.Next() {
		item, err := scanAssertion(rows)
		if err != nil {
			return nil, fmt.Errorf("assertion: прочитать утверждение: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("assertion: список утверждений: %w", err)
	}
	return items, nil
}

// Update заменяет изменяемые поля утверждения целиком: predicate, value,
// displayText и status. Субъект не меняется. Пустой displayText выводится из
// value; пустой status означает unverified.
//
// При in.Version > 0 версия проверяется оптимистично: несовпадение —
// ErrVersionConflict. При in.Version == 0 проверки нет.
//
// Предохранитель статуса срабатывает только на смену статуса: researcher
// может править поля утверждения, уже помеченного как confirmed, не меняя
// статус, но не может выставить confirmed/disputed/refuted сам.
func (s *Service) Update(ctx context.Context, actorID, assertionID uuid.UUID, in UpdateInput) (Assertion, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Assertion{}, err
	}
	if err := validateID("утверждения", assertionID); err != nil {
		return Assertion{}, err
	}
	input, err := validateUpdateInput(in)
	if err != nil {
		return Assertion{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Assertion{}, fmt.Errorf("assertion: начать транзакцию правки: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockAssertion(ctx, tx, assertionID)
	if err != nil {
		return Assertion{}, err
	}
	role, err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionAssertionUpdate)
	if err != nil {
		return Assertion{}, err
	}
	if input.Status != current.Status && requiresEditorForStatus(input.Status) &&
		!canSetRestrictedStatus(role) {
		return Assertion{}, fmt.Errorf("%w: статус %q может выставлять только tree_admin или editor",
			ErrForbidden, input.Status)
	}
	if input.Version > 0 && input.Version != current.Version {
		return Assertion{}, fmt.Errorf("%w: ожидали версию %d, в базе %d",
			ErrVersionConflict, input.Version, current.Version)
	}

	updated, err := scanAssertion(tx.QueryRow(ctx, `
UPDATE assertion
SET predicate = $2, value = $3, display_text = $4, status = $5,
    version = version + 1, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+assertionColumns,
		assertionID, input.Predicate, input.Value, input.DisplayText, input.Status))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Assertion{}, ErrNotFound
	case err != nil:
		return Assertion{}, fmt.Errorf("assertion: обновить утверждение: %w", err)
	}

	// Состав доказательств не менялся, поэтому один снимок годится и для
	// before, и для after. Строка утверждения заблокирована до конца
	// транзакции, так что параллельное добавление доказательства подождёт.
	evidence, err := evidenceByAssertion(ctx, tx, assertionID)
	if err != nil {
		return Assertion{}, err
	}
	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     updated.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeAssertion,
		EntityID:   updated.ID,
		Action:     revision.ActionUpdate,
		Before:     assertionToRecord(current, evidence),
		After:      assertionToRecord(updated, evidence),
	}); err != nil {
		return Assertion{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Assertion{}, fmt.Errorf("assertion: зафиксировать правку: %w", err)
	}
	return updated, nil
}

// Delete мягко удаляет утверждение: строка остаётся в базе с deleted_at, из
// API и списков исчезает. Доказательства сохраняются как часть истории.
func (s *Service) Delete(ctx context.Context, actorID, assertionID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("утверждения", assertionID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("assertion: начать транзакцию удаления: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockAssertion(ctx, tx, assertionID)
	if err != nil {
		return err
	}
	if _, err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionAssertionDelete); err != nil {
		return err
	}
	evidence, err := evidenceByAssertion(ctx, tx, assertionID)
	if err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `
UPDATE assertion
SET deleted_at = now(), updated_at = now(), version = version + 1
WHERE id = $1 AND deleted_at IS NULL`, assertionID)
	if err != nil {
		return fmt.Errorf("assertion: удалить утверждение: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeAssertion,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     assertionToRecord(current, evidence),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("assertion: зафиксировать удаление: %w", err)
	}
	return nil
}

// requireTree проверяет роль пользователя в дереве и право на действие.
// Ошибка RoleOf означает отсутствие доступа, а не сбой: наружу отдаём
// ErrNotFound, чтобы чужое дерево было неотличимо от несуществующего.
// Возвращённая роль нужна предохранителю статуса.
func (s *Service) requireTree(ctx context.Context, userID, treeID uuid.UUID, action authz.Action) (authz.Role, error) {
	if s.roles == nil {
		return "", errors.New("assertion: проверка прав не подключена")
	}
	role, err := s.roles.RoleOf(ctx, userID, treeID)
	if err != nil {
		return "", ErrNotFound
	}
	if !authz.Can(role, action) {
		return "", ErrForbidden
	}
	return role, nil
}

// record пишет строку истории в транзакции вызывающего. nil-журнал означает
// «история не подключена» — режим юнит-тестов без базы. Ошибка записи
// отменяет всю операцию: история — часть изменения, а не след после него.
func (s *Service) record(ctx context.Context, tx pgx.Tx, e revision.Entry) error {
	if s.history == nil {
		return nil
	}
	if err := s.history.Record(ctx, tx, e); err != nil {
		return fmt.Errorf("assertion: записать историю: %w", err)
	}
	return nil
}

// rowQuerier — общий интерфейс пула и транзакции для читающих запросов.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// rowsQuerier — общий интерфейс пула и транзакции для списочных запросов.
type rowsQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// assertionByID читает неудалённое утверждение. Отсутствие строки — ErrNotFound.
func assertionByID(ctx context.Context, q rowQuerier, assertionID uuid.UUID) (Assertion, error) {
	item, err := scanAssertion(q.QueryRow(ctx, `
SELECT `+assertionColumns+`
FROM assertion
WHERE id = $1 AND deleted_at IS NULL`, assertionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Assertion{}, ErrNotFound
	}
	if err != nil {
		return Assertion{}, fmt.Errorf("assertion: прочитать утверждение: %w", err)
	}
	return item, nil
}

// lockAssertion читает утверждение и блокирует его строку до конца
// транзакции: правка, удаление и изменение состава доказательств не
// перемешиваются между запросами.
func lockAssertion(ctx context.Context, tx pgx.Tx, assertionID uuid.UUID) (Assertion, error) {
	item, err := scanAssertion(tx.QueryRow(ctx, `
SELECT `+assertionColumns+`
FROM assertion
WHERE id = $1 AND deleted_at IS NULL
FOR UPDATE`, assertionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Assertion{}, ErrNotFound
	}
	if err != nil {
		return Assertion{}, fmt.Errorf("assertion: заблокировать утверждение: %w", err)
	}
	return item, nil
}

// scanAssertion разбирает строку утверждения в порядке assertionColumns.
func scanAssertion(row pgx.Row) (Assertion, error) {
	var item Assertion
	err := row.Scan(&item.ID, &item.TreeID, &item.SubjectType, &item.SubjectID,
		&item.Predicate, &item.Value, &item.DisplayText, &item.Status,
		&item.AuthorUserID, &item.Version)
	return item, err
}

// requireSubjectInTree проверяет, что субъект утверждения существует в этом же
// дереве и не удалён. Таблица выбирается из subjectTables по уже проверенному
// subjectType, поэтому в SQL не попадает пользовательская строка.
func requireSubjectInTree(ctx context.Context, q rowQuerier, subjectType string, subjectID, treeID uuid.UUID) error {
	table, ok := subjectTables[subjectType]
	if !ok {
		return fmt.Errorf("%w: неизвестный тип субъекта %q", ErrValidation, subjectType)
	}
	var exists bool
	if err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM `+table+`
    WHERE id = $1 AND tree_id = $2 AND deleted_at IS NULL
)`, subjectID, treeID).Scan(&exists); err != nil {
		return fmt.Errorf("assertion: проверить субъект %s: %w", subjectType, err)
	}
	if !exists {
		return fmt.Errorf("%w: %s %s не найден в дереве утверждения",
			ErrValidation, subjectType, subjectID)
	}
	return nil
}

// isUniqueViolation сообщает, что PostgreSQL отклонил дубликат по
// уникальному индексу (SQLSTATE 23505).
func isUniqueViolation(err error) bool {
	return sqlState(err) == "23505"
}

// isForeignKeyViolation — ссылка на отсутствующую строку (SQLSTATE 23503).
func isForeignKeyViolation(err error) bool {
	return sqlState(err) == "23503"
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// assertionToRecord переводит утверждение в представление истории.
func assertionToRecord(a Assertion, evidence []Evidence) assertionRecord {
	items := make([]evidenceRecord, 0, len(evidence))
	for _, e := range evidence {
		items = append(items, evidenceToRecord(e))
	}
	return assertionRecord{
		ID:           a.ID,
		TreeID:       a.TreeID,
		SubjectType:  a.SubjectType,
		SubjectID:    a.SubjectID,
		Predicate:    a.Predicate,
		Value:        a.Value,
		DisplayText:  a.DisplayText,
		Status:       a.Status,
		AuthorUserID: a.AuthorUserID,
		Version:      a.Version,
		Evidence:     items,
	}
}

// evidenceToRecord переводит доказательство в представление истории.
func evidenceToRecord(e Evidence) evidenceRecord {
	return evidenceRecord{
		AssertionID: e.AssertionID,
		CitationID:  e.CitationID,
		Direction:   e.Direction,
		Note:        e.Note,
	}
}

// requiresEditorForStatus сообщает, что статус относится к «закрывающим»:
// выставлять его вправе только tree_admin и editor.
func requiresEditorForStatus(status string) bool {
	switch status {
	case StatusConfirmed, StatusDisputed, StatusRefuted:
		return true
	default:
		return false
	}
}

// canSetRestrictedStatus проверяет роль, которой разрешены закрывающие статусы.
// Проверка явная, а не через authz.Can: правило про статусы — отдельный
// предохранитель поверх матрицы действий, и оно не должно меняться вместе с
// составом editorActions.
func canSetRestrictedStatus(role authz.Role) bool {
	return role == authz.RoleTreeAdmin || role == authz.RoleEditor
}
