package archive

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgStore — хранилище архивов поверх PostgreSQL.
type pgStore struct {
	pool    *pgxpool.Pool
	history *revision.Log
}

// newPGStore создаёт хранилище. nil-пул допустим: операции вернут ошибку
// «хранилище не подключено», а не упадут с паникой.
func newPGStore(pool *pgxpool.Pool) *pgStore {
	return &pgStore{pool: pool, history: revision.New(pool)}
}

// Snapshot читает все живые сущности дерева в одной транзакции. Уровень
// изоляции repeatable read (а не read committed) выбран осознанно: экспорт
// делает десяток отдельных запросов, и снимок не должен «поехать», если между
// ними кто-то удалит дату или персону. Транзакция только читает.
func (s *pgStore) Snapshot(ctx context.Context, treeID uuid.UUID) (snapshot, error) {
	if s.pool == nil {
		return snapshot{}, errNotReady
	}

	tx, err := s.pool.BeginTx(ctx, pgx.TxOptions{
		IsoLevel:   pgx.RepeatableRead,
		AccessMode: pgx.ReadOnly,
	})
	if err != nil {
		return snapshot{}, fmt.Errorf("archive: начать транзакцию экспорта: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var snap snapshot
	err = tx.QueryRow(ctx, `
SELECT name, visibility FROM tree WHERE id = $1`, treeID).
		Scan(&snap.Tree.Name, &snap.Tree.Visibility)
	if errors.Is(err, pgx.ErrNoRows) {
		return snapshot{}, ErrNotFound
	}
	if err != nil {
		return snapshot{}, fmt.Errorf("archive: прочитать дерево: %w", err)
	}

	if err := loadPersons(ctx, tx, treeID, &snap); err != nil {
		return snapshot{}, err
	}
	if err := loadNames(ctx, tx, treeID, &snap); err != nil {
		return snapshot{}, err
	}
	if err := loadUnions(ctx, tx, treeID, &snap); err != nil {
		return snapshot{}, err
	}
	if err := loadPartners(ctx, tx, treeID, &snap); err != nil {
		return snapshot{}, err
	}
	if err := loadLinks(ctx, tx, treeID, &snap); err != nil {
		return snapshot{}, err
	}
	if err := loadEvents(ctx, tx, treeID, &snap); err != nil {
		return snapshot{}, err
	}
	if err := loadParticipants(ctx, tx, treeID, &snap); err != nil {
		return snapshot{}, err
	}
	if err := loadDates(ctx, tx, treeID, &snap); err != nil {
		return snapshot{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return snapshot{}, fmt.Errorf("archive: завершить транзакцию экспорта: %w", err)
	}
	return snap, nil
}

// loadPersons читает живые персоны дерева.
func loadPersons(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, snap *snapshot) error {
	rows, err := tx.Query(ctx, `
SELECT id, sex, living_status, visibility, birth_date_id, death_date_id, coalesce(notes, '')
FROM person
WHERE tree_id = $1 AND deleted_at IS NULL
ORDER BY id`, treeID)
	if err != nil {
		return fmt.Errorf("archive: прочитать персон: %w", err)
	}
	defer rows.Close()

	snap.Persons = make([]Person, 0)
	for rows.Next() {
		var person Person
		if err := rows.Scan(&person.ID, &person.Sex, &person.LivingStatus, &person.Visibility,
			&person.BirthDateID, &person.DeathDateID, &person.Notes); err != nil {
			return fmt.Errorf("archive: разобрать персону: %w", err)
		}
		snap.Persons = append(snap.Persons, person)
	}
	return rows.Err()
}

// loadNames читает имена живых персон дерева. Мягко удалённая персона не
// тянет за собой имена: архив не должен воскрешать скрытые записи.
func loadNames(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, snap *snapshot) error {
	rows, err := tx.Query(ctx, `
SELECT n.id, n.person_id, n.kind,
       coalesce(n.given, ''), coalesce(n.surname, ''), coalesce(n.patronymic, ''),
       coalesce(n.language, ''), coalesce(n.script, ''), n.is_preferred,
       coalesce(n.full_text, '')
FROM person_name n
JOIN person p ON p.id = n.person_id AND p.tree_id = n.tree_id
WHERE n.tree_id = $1 AND p.deleted_at IS NULL
ORDER BY n.id`, treeID)
	if err != nil {
		return fmt.Errorf("archive: прочитать имена: %w", err)
	}
	defer rows.Close()

	snap.Names = make([]Name, 0)
	for rows.Next() {
		var name Name
		if err := rows.Scan(&name.ID, &name.PersonID, &name.Kind,
			&name.Given, &name.Surname, &name.Patronymic,
			&name.Language, &name.Script, &name.Preferred, &name.FullText); err != nil {
			return fmt.Errorf("archive: разобрать имя: %w", err)
		}
		snap.Names = append(snap.Names, name)
	}
	return rows.Err()
}

// loadUnions читает живые союзы дерева.
func loadUnions(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, snap *snapshot) error {
	rows, err := tx.Query(ctx, `
SELECT id, kind, status, start_date_id, end_date_id,
       coalesce(place_text, ''), coalesce(notes, '')
FROM family_union
WHERE tree_id = $1 AND deleted_at IS NULL
ORDER BY id`, treeID)
	if err != nil {
		return fmt.Errorf("archive: прочитать союзы: %w", err)
	}
	defer rows.Close()

	snap.Unions = make([]Union, 0)
	for rows.Next() {
		var union Union
		if err := rows.Scan(&union.ID, &union.Kind, &union.Status, &union.StartDateID, &union.EndDateID,
			&union.PlaceText, &union.Notes); err != nil {
			return fmt.Errorf("archive: разобрать союз: %w", err)
		}
		snap.Unions = append(snap.Unions, union)
	}
	return rows.Err()
}

// loadPartners читает участников живых союзов. Участник, чья персона мягко
// удалена, в архив не попадает: иначе импорт воскресил бы скрытую запись.
func loadPartners(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, snap *snapshot) error {
	rows, err := tx.Query(ctx, `
SELECT fp.union_id, fp.person_id, fp.role, fp.position
FROM family_partner fp
JOIN family_union fu ON fu.id = fp.union_id
JOIN person p ON p.id = fp.person_id
WHERE fu.tree_id = $1 AND fu.deleted_at IS NULL
  AND p.tree_id = $1 AND p.deleted_at IS NULL
ORDER BY fp.union_id, fp.position, fp.person_id`, treeID)
	if err != nil {
		return fmt.Errorf("archive: прочитать участников союзов: %w", err)
	}
	defer rows.Close()

	snap.Partners = make([]Partner, 0)
	for rows.Next() {
		var partner Partner
		if err := rows.Scan(&partner.UnionID, &partner.PersonID, &partner.Role, &partner.Position); err != nil {
			return fmt.Errorf("archive: разобрать участника союза: %w", err)
		}
		snap.Partners = append(snap.Partners, partner)
	}
	return rows.Err()
}

// loadLinks читает живые связи родитель–ребёнок, у которых обе персоны живы.
func loadLinks(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, snap *snapshot) error {
	rows, err := tx.Query(ctx, `
SELECT l.id, l.parent_id, l.child_id, l.kind, l.certainty, coalesce(l.notes, '')
FROM parent_child_link l
JOIN person parent ON parent.id = l.parent_id AND parent.tree_id = l.tree_id
JOIN person child ON child.id = l.child_id AND child.tree_id = l.tree_id
WHERE l.tree_id = $1 AND l.deleted_at IS NULL
  AND parent.deleted_at IS NULL AND child.deleted_at IS NULL
ORDER BY l.id`, treeID)
	if err != nil {
		return fmt.Errorf("archive: прочитать связи: %w", err)
	}
	defer rows.Close()

	snap.Links = make([]Link, 0)
	for rows.Next() {
		var link Link
		if err := rows.Scan(&link.ID, &link.ParentID, &link.ChildID,
			&link.Kind, &link.Certainty, &link.Notes); err != nil {
			return fmt.Errorf("archive: разобрать связь: %w", err)
		}
		snap.Links = append(snap.Links, link)
	}
	return rows.Err()
}

// loadEvents читает живые события дерева.
func loadEvents(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, snap *snapshot) error {
	rows, err := tx.Query(ctx, `
SELECT id, kind, coalesce(custom_kind, ''), date_id,
       coalesce(place_text, ''), coalesce(description, '')
FROM genealogy_event
WHERE tree_id = $1 AND deleted_at IS NULL
ORDER BY id`, treeID)
	if err != nil {
		return fmt.Errorf("archive: прочитать события: %w", err)
	}
	defer rows.Close()

	snap.Events = make([]Event, 0)
	for rows.Next() {
		var event Event
		if err := rows.Scan(&event.ID, &event.Kind, &event.CustomKind, &event.DateID,
			&event.PlaceText, &event.Description); err != nil {
			return fmt.Errorf("archive: разобрать событие: %w", err)
		}
		snap.Events = append(snap.Events, event)
	}
	return rows.Err()
}

// loadParticipants читает участников живых событий. Участник с мягко удалённой
// персоной пропускается по той же причине, что и в союзах.
func loadParticipants(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, snap *snapshot) error {
	rows, err := tx.Query(ctx, `
SELECT ep.event_id, ep.person_id, ep.role, ep.position
FROM event_participant ep
JOIN genealogy_event e ON e.id = ep.event_id
JOIN person p ON p.id = ep.person_id
WHERE e.tree_id = $1 AND e.deleted_at IS NULL
  AND p.tree_id = $1 AND p.deleted_at IS NULL
ORDER BY ep.event_id, ep.position, ep.person_id, ep.role`, treeID)
	if err != nil {
		return fmt.Errorf("archive: прочитать участников событий: %w", err)
	}
	defer rows.Close()

	snap.Participants = make([]Participant, 0)
	for rows.Next() {
		var participant Participant
		if err := rows.Scan(&participant.EventID, &participant.PersonID,
			&participant.Role, &participant.Position); err != nil {
			return fmt.Errorf("archive: разобрать участника события: %w", err)
		}
		snap.Participants = append(snap.Participants, participant)
	}
	return rows.Err()
}

// loadDates читает выражения дат, на которые ссылаются персоны, союзы и
// события снимка. Осиротевшие даты (после удаления сущности) в архив не
// попадают: они не нужны для восстановления и могут хранить след удалённых
// данных. Если ссылка ведёт на дату вне дерева, снимок несогласован — это
// внутренняя ошибка, а не молча потерянная связь.
func loadDates(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, snap *snapshot) error {
	referenced := make(map[uuid.UUID]struct{})
	for _, person := range snap.Persons {
		addDateRef(referenced, person.BirthDateID)
		addDateRef(referenced, person.DeathDateID)
	}
	for _, union := range snap.Unions {
		addDateRef(referenced, union.StartDateID)
		addDateRef(referenced, union.EndDateID)
	}
	for _, event := range snap.Events {
		addDateRef(referenced, event.DateID)
	}

	snap.Dates = make([]Date, 0, len(referenced))
	if len(referenced) == 0 {
		return nil
	}

	rows, err := tx.Query(ctx, `
SELECT id, raw_text, calendar, precision, qualifier,
       earliest_date, latest_date, coalesce(comment, '')
FROM date_expression
WHERE tree_id = $1
ORDER BY id`, treeID)
	if err != nil {
		return fmt.Errorf("archive: прочитать даты: %w", err)
	}
	defer rows.Close()

	loaded := 0
	for rows.Next() {
		var (
			date     Date
			earliest *time.Time
			latest   *time.Time
		)
		if err := rows.Scan(&date.ID, &date.Raw, &date.Calendar, &date.Precision, &date.Qualifier,
			&earliest, &latest, &date.Comment); err != nil {
			return fmt.Errorf("archive: разобрать дату: %w", err)
		}
		if _, ok := referenced[date.ID]; !ok {
			continue
		}
		date.Earliest = formatDatePtr(earliest)
		date.Latest = formatDatePtr(latest)
		snap.Dates = append(snap.Dates, date)
		loaded++
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("archive: прочитать даты: %w", err)
	}
	if loaded != len(referenced) {
		return fmt.Errorf("archive: дерево %s ссылается на %d дат(ы), найдено %d",
			treeID, len(referenced), loaded)
	}
	return nil
}

// addDateRef добавляет необязательную ссылку на дату во множество.
func addDateRef(set map[uuid.UUID]struct{}, id *uuid.UUID) {
	if id == nil {
		return
	}
	set[*id] = struct{}{}
}

// Import создаёт новое дерево и переносит в него сущности плана одной
// транзакцией. Нарушение уникальности переводится в ErrConflict: такой архив
// противоречит ограничениям хранилища, а не является внутренней ошибкой.
func (s *pgStore) Import(ctx context.Context, userID uuid.UUID, plan *importPlan) (trees.Tree, error) {
	if s.pool == nil {
		return trees.Tree{}, errNotReady
	}

	var tree trees.Tree
	err := s.importTx(ctx, userID, plan, &tree)
	if err != nil {
		if isUniqueViolation(err) {
			return trees.Tree{}, fmt.Errorf("%w: архив нарушает уникальность данных: %v", ErrConflict, err)
		}
		return trees.Tree{}, err
	}
	return tree, nil
}

// importTx выполняет импорт в одной транзакции: дерево, участие владельца,
// все сущности и запись revision о создании дерева. Любая ошибка откатывает
// всё целиком.
func (s *pgStore) importTx(ctx context.Context, userID uuid.UUID, plan *importPlan, tree *trees.Tree) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("archive: начать транзакцию импорта: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	info := plan.archive.Tree
	err = tx.QueryRow(ctx, `
INSERT INTO tree (name, owner_user_id, visibility)
VALUES ($1, $2, $3)
RETURNING id, name, owner_user_id, visibility`,
		info.Name, userID, info.Visibility).
		Scan(&tree.ID, &tree.Name, &tree.OwnerUserID, &tree.Visibility)
	if err != nil {
		return fmt.Errorf("archive: создать дерево импорта: %w", err)
	}

	_, err = tx.Exec(ctx, `
INSERT INTO tree_member (tree_id, user_id, role)
VALUES ($1, $2, 'tree_admin')`, tree.ID, userID)
	if err != nil {
		return fmt.Errorf("archive: добавить владельца в участники: %w", err)
	}

	snap := plan.apply()
	if err := insertSnapshot(ctx, tx, tree.ID, &snap); err != nil {
		return err
	}

	// История: создание дерева импортом — такое же доменное событие, как
	// trees.Create, и должно быть видно в журнале ревизий.
	after := map[string]any{
		"name":       tree.Name,
		"visibility": tree.Visibility,
		"imported":   plan.stats(),
	}
	if err := s.history.Record(ctx, tx, revision.Entry{
		TreeID:     tree.ID,
		ActorID:    userID,
		EntityType: "tree",
		EntityID:   tree.ID,
		Action:     revision.ActionCreate,
		After:      after,
	}); err != nil {
		return fmt.Errorf("archive: записать историю создания дерева: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("archive: зафиксировать импорт: %w", err)
	}
	return nil
}

// insertSnapshot пишет сущности нового дерева в порядке ссылок: даты, персоны,
// имена, союзы, партнёры, связи, события, участники.
func insertSnapshot(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, snap *snapshot) error {
	if err := insertDates(ctx, tx, treeID, snap.Dates); err != nil {
		return err
	}
	if err := insertPersons(ctx, tx, treeID, snap.Persons); err != nil {
		return err
	}
	if err := insertNames(ctx, tx, treeID, snap.Names); err != nil {
		return err
	}
	if err := insertUnions(ctx, tx, treeID, snap.Unions); err != nil {
		return err
	}
	if err := insertPartners(ctx, tx, snap.Partners); err != nil {
		return err
	}
	if err := insertLinks(ctx, tx, treeID, snap.Links); err != nil {
		return err
	}
	if err := insertEvents(ctx, tx, treeID, snap.Events); err != nil {
		return err
	}
	return insertParticipants(ctx, tx, snap.Participants)
}

func insertDates(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, dates []Date) error {
	args := make([][]any, 0, len(dates))
	for _, date := range dates {
		args = append(args, []any{
			date.ID, treeID, date.Raw, date.Calendar, date.Precision, date.Qualifier,
			dateArg(date.Earliest), dateArg(date.Latest), date.Comment,
		})
	}
	if err := execBatch(ctx, tx, `
INSERT INTO date_expression
       (id, tree_id, raw_text, calendar, precision, qualifier, earliest_date, latest_date, comment)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`, args); err != nil {
		return fmt.Errorf("archive: вставить даты: %w", err)
	}
	return nil
}

func insertPersons(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, persons []Person) error {
	args := make([][]any, 0, len(persons))
	for _, person := range persons {
		args = append(args, []any{
			person.ID, treeID, person.Sex, person.LivingStatus, person.Visibility,
			uuidArg(person.BirthDateID), uuidArg(person.DeathDateID), person.Notes,
		})
	}
	if err := execBatch(ctx, tx, `
INSERT INTO person
       (id, tree_id, sex, living_status, visibility, birth_date_id, death_date_id, notes)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, args); err != nil {
		return fmt.Errorf("archive: вставить персон: %w", err)
	}
	return nil
}

func insertNames(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, names []Name) error {
	args := make([][]any, 0, len(names))
	for _, name := range names {
		args = append(args, []any{
			name.ID, treeID, name.PersonID, name.Kind,
			name.Given, name.Surname, name.Patronymic,
			name.Language, name.Script, name.Preferred, name.FullText,
		})
	}
	if err := execBatch(ctx, tx, `
INSERT INTO person_name
       (id, tree_id, person_id, kind, given, surname, patronymic, language, script, is_preferred, full_text)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, args); err != nil {
		return fmt.Errorf("archive: вставить имена: %w", err)
	}
	return nil
}

func insertUnions(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, unions []Union) error {
	args := make([][]any, 0, len(unions))
	for _, union := range unions {
		args = append(args, []any{
			union.ID, treeID, union.Kind, union.Status,
			uuidArg(union.StartDateID), uuidArg(union.EndDateID),
			union.PlaceText, union.Notes,
		})
	}
	if err := execBatch(ctx, tx, `
INSERT INTO family_union
       (id, tree_id, kind, status, start_date_id, end_date_id, place_text, notes)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, args); err != nil {
		return fmt.Errorf("archive: вставить союзы: %w", err)
	}
	return nil
}

func insertPartners(ctx context.Context, tx pgx.Tx, partners []Partner) error {
	args := make([][]any, 0, len(partners))
	for _, partner := range partners {
		args = append(args, []any{partner.UnionID, partner.PersonID, partner.Role, partner.Position})
	}
	if err := execBatch(ctx, tx, `
INSERT INTO family_partner (union_id, person_id, role, position)
VALUES ($1, $2, $3, $4)`, args); err != nil {
		return fmt.Errorf("archive: вставить участников союзов: %w", err)
	}
	return nil
}

func insertLinks(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, links []Link) error {
	args := make([][]any, 0, len(links))
	for _, link := range links {
		args = append(args, []any{
			link.ID, treeID, link.ParentID, link.ChildID,
			link.Kind, link.Certainty, link.Notes,
		})
	}
	if err := execBatch(ctx, tx, `
INSERT INTO parent_child_link
       (id, tree_id, parent_id, child_id, kind, certainty, notes)
VALUES ($1, $2, $3, $4, $5, $6, $7)`, args); err != nil {
		return fmt.Errorf("archive: вставить связи: %w", err)
	}
	return nil
}

func insertEvents(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, events []Event) error {
	args := make([][]any, 0, len(events))
	for _, event := range events {
		args = append(args, []any{
			event.ID, treeID, event.Kind, event.CustomKind,
			uuidArg(event.DateID), event.PlaceText, event.Description,
		})
	}
	if err := execBatch(ctx, tx, `
INSERT INTO genealogy_event
       (id, tree_id, kind, custom_kind, date_id, place_text, description)
VALUES ($1, $2, $3, $4, $5, $6, $7)`, args); err != nil {
		return fmt.Errorf("archive: вставить события: %w", err)
	}
	return nil
}

func insertParticipants(ctx context.Context, tx pgx.Tx, participants []Participant) error {
	args := make([][]any, 0, len(participants))
	for _, participant := range participants {
		args = append(args, []any{
			participant.EventID, participant.PersonID, participant.Role, participant.Position,
		})
	}
	if err := execBatch(ctx, tx, `
INSERT INTO event_participant (event_id, person_id, role, position)
VALUES ($1, $2, $3, $4)`, args); err != nil {
		return fmt.Errorf("archive: вставить участников событий: %w", err)
	}
	return nil
}

// execBatch вставляет строки пакетами, не открывая по соединению на строку.
// Размер пакета ограничен, чтобы память не росла на больших деревьях.
func execBatch(ctx context.Context, tx pgx.Tx, sql string, args [][]any) error {
	const batchSize = 500
	for start := 0; start < len(args); start += batchSize {
		end := start + batchSize
		if end > len(args) {
			end = len(args)
		}
		batch := &pgx.Batch{}
		for _, row := range args[start:end] {
			batch.Queue(sql, row...)
		}
		results := tx.SendBatch(ctx, batch)
		for i := start; i < end; i++ {
			if _, err := results.Exec(); err != nil {
				_ = results.Close()
				return err
			}
		}
		if err := results.Close(); err != nil {
			return err
		}
	}
	return nil
}

// dateArg превращает дату архива в аргумент запроса. Недостижимая ошибка
// разбора даёт NULL: подготовка архива уже проверила формат.
func dateArg(value *string) any {
	if value == nil {
		return nil
	}
	parsed, err := time.Parse(dateLayout, *value)
	if err != nil {
		return nil
	}
	return parsed
}

// uuidArg превращает необязательный идентификатор в аргумент запроса.
func uuidArg(id *uuid.UUID) any {
	if id == nil {
		return nil
	}
	return *id
}

// isUniqueViolation сообщает, что PostgreSQL отклонил запись по уникальности.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
