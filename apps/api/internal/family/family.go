// Package family — семейные союзы LINORIAN, их участники и типизированные
// связи родитель–ребёнок.
//
// Союз (family_union) — отдельная сущность: тип, статус, даты и место.
// Участники — family_partner, связь родитель–ребёнок — parent_child_link с
// типом и достоверностью. Пакет не хранит персоны и даты: он ссылается на них
// идентификаторами, а принадлежность персон и дат этому же дереву проверяет
// запросом SQL, чтобы между деревьями нельзя было сослаться на чужую запись.
//
// Доступ: чтение — authz.ActionFamilyRead (любая роль дерева), создание —
// ActionFamilyCreate, правка и удаление — ActionFamilyUpdate/Delete (tree_admin
// и editor). Роль приходит через RoleLookup; чужое дерево неотличимо от
// несуществующего (ErrNotFound). Каждое изменение пишет строку в revision в
// той же транзакции, что и само изменение: откат бизнес-операции откатывает и
// историю.
//
// Пакет работает со схемой миграций 00006–00009: person, family_union,
// family_partner, parent_child_link, revision. Порядок таблиц намеренно не
// задан: пакет не создаёт схему, а только использует её.
package family

import (
	"context"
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
	// MinUnionPartners — минимальное число партнёров при создании союза.
	// Меньше двух участников — это не союз, а незаполненная запись.
	MinUnionPartners = 2

	// Типы сущностей в журнале изменений revision.entity_type. Строки
	// совпадают с именами таблиц, чтобы историю можно было читать напрямую.
	// У family_partner нет собственного id (ключ составной), поэтому в
	// EntityID записывается идентификатор союза: история участников — это
	// история состава союза.
	EntityTypeUnion   = "family_union"
	EntityTypePartner = "family_partner"
	EntityTypeLink    = "parent_child_link"
)

// Ошибки доменного слоя. HTTP-слой переводит их в статусы, не раскрывая
// существование чужих деревьев и союзов.
var (
	// ErrNotFound — сущность не найдена, мягко удалена или недоступна
	// пользователю. Чужое дерево выглядит так же, как несуществующее.
	ErrNotFound = errors.New("family: не найдено")
	// ErrForbidden — пользователь видит дерево, но действие ему не разрешено.
	ErrForbidden = errors.New("family: действие запрещено")
	// ErrValidation — некорректные входные данные: значения справочников,
	// пустые идентификаторы, персона из другого дерева, parent = child.
	ErrValidation = errors.New("family: некорректные данные")
	// ErrConflict — запись уже существует: повторный партнёр или дубликат
	// связи (tree_id, parent_id, child_id, kind).
	ErrConflict = errors.New("family: конфликт данных")
	// ErrVersionConflict — ожидаемая версия союза не совпала с текущей:
	// союз изменил кто-то другой. Это не ошибка ввода, а сигнал перечитать.
	ErrVersionConflict = errors.New("family: конфликт версий")
)

// Union — семейный союз: брак, партнёрство, сожительство или неизвестный тип.
type Union struct {
	ID          uuid.UUID
	TreeID      uuid.UUID
	Kind        string
	Status      string
	StartDateID *uuid.UUID
	EndDateID   *uuid.UUID
	PlaceText   string
	Notes       string
	Version     int64
}

// Partner — участник союза. Position задаёт порядок вывода, начиная с 1.
type Partner struct {
	UnionID  uuid.UUID
	PersonID uuid.UUID
	Role     string
	Position int
}

// Link — типизированная связь родитель–ребёнок. Certainty отражает
// достоверность связи, а не «вероятность истинности»: набор значений
// зафиксирован в схеме.
type Link struct {
	ID        uuid.UUID
	TreeID    uuid.UUID
	ParentID  uuid.UUID
	ChildID   uuid.UUID
	Kind      string
	Certainty string
	Notes     string
}

// UnionInput — изменяемые поля союза. Пустые Kind и Status означают
// «неизвестно»; даты задаются идентификаторами date_expression этого же
// дерева, nil — даты нет. Version используется только в UpdateUnion: 0 — не
// проверять версию, положительное число — ожидаемая текущая версия
// (оптимистичная блокировка).
type UnionInput struct {
	Kind        string
	Status      string
	StartDateID *uuid.UUID
	EndDateID   *uuid.UUID
	PlaceText   string
	Notes       string
	Version     int64
}

// PartnerInput — участник союза при создании. Пустая Role означает
// «partner»; Position 0 — взять порядок из позиции в срезе (1, 2, …),
// отрицательное значение отклоняется.
type PartnerInput struct {
	PersonID uuid.UUID
	Role     string
	Position int
}

// LinkInput — данные связи родитель–ребёнок. Пустые Kind и Certainty
// означают «неизвестно»: связь может быть зафиксирована без уточнения вида.
type LinkInput struct {
	ParentID  uuid.UUID
	ChildID   uuid.UUID
	Kind      string
	Certainty string
	Notes     string
}

// RoleLookup — проверка роли пользователя в дереве. Интерфейс реализует
// пакет trees; family не обращается к его таблицам напрямую.
//
// Любая ошибка RoleOf трактуется как отсутствие доступа: сервис не отличает
// чужое дерево от несуществующего и не раскрывает их существование наружу.
type RoleLookup interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// Service — доменные операции над союзами, партнёрами и связями.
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

// unionColumns — единый порядок столбцов для чтения и возврата союза. Держим
// его в одном месте, чтобы scanUnion не расходился с SELECT и RETURNING.
const unionColumns = `id, tree_id, kind, status, start_date_id, end_date_id, place_text, notes, version`

// unionRecord — представление союза в журнале изменений. Отдельный тип нужен,
// чтобы JSON истории был стабильным и не зависел от имён полей доменной модели.
type unionRecord struct {
	ID          uuid.UUID  `json:"id"`
	TreeID      uuid.UUID  `json:"treeId"`
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	StartDateID *uuid.UUID `json:"startDateId"`
	EndDateID   *uuid.UUID `json:"endDateId"`
	PlaceText   string     `json:"placeText"`
	Notes       string     `json:"notes"`
	Version     int64      `json:"version"`
}

// partnerRecord — представление участника союза в журнале изменений.
type partnerRecord struct {
	UnionID  uuid.UUID `json:"unionId"`
	PersonID uuid.UUID `json:"personId"`
	Role     string    `json:"role"`
	Position int       `json:"position"`
}

// linkRecord — представление связи родитель–ребёнок в журнале изменений.
type linkRecord struct {
	ID        uuid.UUID `json:"id"`
	TreeID    uuid.UUID `json:"treeId"`
	ParentID  uuid.UUID `json:"parentId"`
	ChildID   uuid.UUID `json:"childId"`
	Kind      string    `json:"kind"`
	Certainty string    `json:"certainty"`
	Notes     string    `json:"notes"`
}

// CreateUnion создаёт союз с партнёрами одной транзакцией. Партнёров должно
// быть не меньше MinUnionPartners, все персоны обязаны принадлежать этому же
// дереву и не повторяться. Союз и каждая строка участников попадают в историю.
func (s *Service) CreateUnion(ctx context.Context, actorID, treeID uuid.UUID, in UnionInput, partners []PartnerInput) (Union, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Union{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Union{}, err
	}
	input, err := validateUnionInput(in)
	if err != nil {
		return Union{}, err
	}
	list, err := validatePartners(partners)
	if err != nil {
		return Union{}, err
	}
	if err := s.requireTree(ctx, actorID, treeID, authz.ActionFamilyCreate); err != nil {
		return Union{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Union{}, fmt.Errorf("family: начать транзакцию создания союза: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := requireDatesInTree(ctx, tx, treeID, input.StartDateID, input.EndDateID); err != nil {
		return Union{}, err
	}

	union, err := scanUnion(tx.QueryRow(ctx, `
INSERT INTO family_union (tree_id, kind, status, start_date_id, end_date_id, place_text, notes, version)
VALUES ($1, $2, $3, $4, $5, $6, $7, 1)
RETURNING `+unionColumns,
		treeID, input.Kind, input.Status, input.StartDateID, input.EndDateID,
		input.PlaceText, input.Notes))
	switch {
	case isForeignKeyViolation(err):
		return Union{}, fmt.Errorf("%w: ссылка на дату или дерево союза не найдена", ErrValidation)
	case err != nil:
		return Union{}, fmt.Errorf("family: создать союз: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     treeID,
		ActorID:    actorID,
		EntityType: EntityTypeUnion,
		EntityID:   union.ID,
		Action:     revision.ActionCreate,
		After:      unionToRecord(union),
	}); err != nil {
		return Union{}, err
	}

	for _, partner := range list {
		created, err := insertPartner(ctx, tx, union.ID, treeID, partner)
		if err != nil {
			return Union{}, err
		}
		if err := s.record(ctx, tx, revision.Entry{
			TreeID:     treeID,
			ActorID:    actorID,
			EntityType: EntityTypePartner,
			EntityID:   union.ID,
			Action:     revision.ActionCreate,
			After:      partnerToRecord(created),
		}); err != nil {
			return Union{}, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return Union{}, fmt.Errorf("family: зафиксировать создание союза: %w", err)
	}
	return union, nil
}

// GetUnion возвращает союз и его участников. Доступно любой роли дерева;
// для чужого дерева и удалённого союза — ErrNotFound.
func (s *Service) GetUnion(ctx context.Context, userID, unionID uuid.UUID) (Union, []Partner, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Union{}, nil, err
	}
	if err := validateID("союза", unionID); err != nil {
		return Union{}, nil, err
	}

	union, err := unionByID(ctx, s.pool, unionID)
	if err != nil {
		return Union{}, nil, err
	}
	if err := s.requireTree(ctx, userID, union.TreeID, authz.ActionFamilyRead); err != nil {
		return Union{}, nil, err
	}
	partners, err := partnersByUnion(ctx, s.pool, unionID)
	if err != nil {
		return Union{}, nil, err
	}
	return union, partners, nil
}

// UpdateUnion заменяет изменяемые поля союза целиком: отсутствующие kind и
// status означают «неизвестно», nil в датах очищает дату. Партнёры меняются
// отдельно через AddPartner и RemovePartner.
//
// При in.Version > 0 версия проверяется оптимистично: несовпадение —
// ErrVersionConflict. При in.Version == 0 проверки нет.
func (s *Service) UpdateUnion(ctx context.Context, actorID, unionID uuid.UUID, in UnionInput) (Union, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Union{}, err
	}
	if err := validateID("союза", unionID); err != nil {
		return Union{}, err
	}
	input, err := validateUnionInput(in)
	if err != nil {
		return Union{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Union{}, fmt.Errorf("family: начать транзакцию правки союза: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockUnion(ctx, tx, unionID)
	if err != nil {
		return Union{}, err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionFamilyUpdate); err != nil {
		return Union{}, err
	}
	if input.Version > 0 && input.Version != current.Version {
		return Union{}, fmt.Errorf("%w: ожидали версию %d, в базе %d",
			ErrVersionConflict, input.Version, current.Version)
	}
	if err := requireDatesInTree(ctx, tx, current.TreeID, input.StartDateID, input.EndDateID); err != nil {
		return Union{}, err
	}

	updated, err := scanUnion(tx.QueryRow(ctx, `
UPDATE family_union
SET kind = $2, status = $3, start_date_id = $4, end_date_id = $5,
    place_text = $6, notes = $7, version = version + 1, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+unionColumns,
		unionID, input.Kind, input.Status, input.StartDateID, input.EndDateID,
		input.PlaceText, input.Notes))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Union{}, ErrNotFound
	case isForeignKeyViolation(err):
		return Union{}, fmt.Errorf("%w: ссылка на дату союза не найдена", ErrValidation)
	case err != nil:
		return Union{}, fmt.Errorf("family: обновить союз: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     updated.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeUnion,
		EntityID:   updated.ID,
		Action:     revision.ActionUpdate,
		Before:     unionToRecord(current),
		After:      unionToRecord(updated),
	}); err != nil {
		return Union{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Union{}, fmt.Errorf("family: зафиксировать правку союза: %w", err)
	}
	return updated, nil
}

// DeleteUnion мягко удаляет союз: строка остаётся в базе с deleted_at, из API
// и списков исчезает. Строки участников сохраняются как часть истории союза.
func (s *Service) DeleteUnion(ctx context.Context, actorID, unionID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("союза", unionID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("family: начать транзакцию удаления союза: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockUnion(ctx, tx, unionID)
	if err != nil {
		return err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionFamilyDelete); err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `
UPDATE family_union
SET deleted_at = now(), updated_at = now(), version = version + 1
WHERE id = $1 AND deleted_at IS NULL`, unionID)
	if err != nil {
		return fmt.Errorf("family: удалить союз: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeUnion,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     unionToRecord(current),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("family: зафиксировать удаление союза: %w", err)
	}
	return nil
}

// ListUnions возвращает неудалённые союзы дерева, свежие первыми. Доступно
// любой роли дерева; для чужого дерева — ErrNotFound.
func (s *Service) ListUnions(ctx context.Context, userID, treeID uuid.UUID) ([]Union, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	if err := s.requireTree(ctx, userID, treeID, authz.ActionFamilyRead); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
SELECT `+unionColumns+`
FROM family_union
WHERE tree_id = $1 AND deleted_at IS NULL
ORDER BY created_at DESC, id`, treeID)
	if err != nil {
		return nil, fmt.Errorf("family: список союзов: %w", err)
	}
	defer rows.Close()

	unions := make([]Union, 0)
	for rows.Next() {
		union, err := scanUnion(rows)
		if err != nil {
			return nil, fmt.Errorf("family: прочитать союз: %w", err)
		}
		unions = append(unions, union)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("family: список союзов: %w", err)
	}
	return unions, nil
}

// AddPartner добавляет персону в союз. Персона обязана принадлежать дереву
// союза; повторное добавление — ErrConflict. Роль — «partner», позиция —
// в конец списка. Удалённый союз не принимает новых участников (ErrNotFound).
func (s *Service) AddPartner(ctx context.Context, actorID, unionID, personID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("союза", unionID); err != nil {
		return err
	}
	if err := validateID("персоны", personID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("family: начать транзакцию добавления партнёра: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	union, err := lockUnion(ctx, tx, unionID)
	if err != nil {
		return err
	}
	if err := s.requireTree(ctx, actorID, union.TreeID, authz.ActionFamilyUpdate); err != nil {
		return err
	}

	created, err := insertPartner(ctx, tx, union.ID, union.TreeID, PartnerInput{
		PersonID: personID,
		Role:     defaultPartnerRole,
	})
	if err != nil {
		return err
	}
	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     union.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePartner,
		EntityID:   union.ID,
		Action:     revision.ActionCreate,
		After:      partnerToRecord(created),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("family: зафиксировать добавление партнёра: %w", err)
	}
	return nil
}

// RemovePartner убирает персону из союза. Строка участника удаляется
// физически: отдельного deleted_at у family_partner нет, а история удаления
// остаётся в revision. Повторное удаление — ErrNotFound.
func (s *Service) RemovePartner(ctx context.Context, actorID, unionID, personID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("союза", unionID); err != nil {
		return err
	}
	if err := validateID("персоны", personID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("family: начать транзакцию удаления партнёра: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	union, err := lockUnion(ctx, tx, unionID)
	if err != nil {
		return err
	}
	if err := s.requireTree(ctx, actorID, union.TreeID, authz.ActionFamilyUpdate); err != nil {
		return err
	}

	var removed Partner
	err = tx.QueryRow(ctx, `
DELETE FROM family_partner
WHERE union_id = $1 AND person_id = $2
RETURNING union_id, person_id, role, position`, unionID, personID).
		Scan(&removed.UnionID, &removed.PersonID, &removed.Role, &removed.Position)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("family: удалить партнёра: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     union.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePartner,
		EntityID:   union.ID,
		Action:     revision.ActionDelete,
		Before:     partnerToRecord(removed),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("family: зафиксировать удаление партнёра: %w", err)
	}
	return nil
}

// requireTree проверяет роль пользователя в дереве и право на действие.
// Ошибка RoleOf означает отсутствие доступа, а не сбой: наружу отдаём
// ErrNotFound, чтобы чужое дерево было неотличимо от несуществующего.
func (s *Service) requireTree(ctx context.Context, userID, treeID uuid.UUID, action authz.Action) error {
	if s.roles == nil {
		return errors.New("family: проверка прав не подключена")
	}
	role, err := s.roles.RoleOf(ctx, userID, treeID)
	if err != nil {
		return ErrNotFound
	}
	if !authz.Can(role, action) {
		return ErrForbidden
	}
	return nil
}

// record пишет строку истории в транзакции вызывающего. nil-журнал означает
// «история не подключена» — режим юнит-тестов без базы. Ошибка записи
// отменяет всю операцию: история — часть изменения, а не след после него.
func (s *Service) record(ctx context.Context, tx pgx.Tx, e revision.Entry) error {
	if s.history == nil {
		return nil
	}
	if err := s.history.Record(ctx, tx, e); err != nil {
		return fmt.Errorf("family: записать историю: %w", err)
	}
	return nil
}

// rowQuerier — общий интерфейс пула и транзакции для читающих запросов.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// requireDatesInTree проверяет, что непустые идентификаторы дат принадлежат
// date_expression этого же дерева. Внешний ключ схемы гарантирует только
// существование даты, а не её дерево: без этой проверки союз мог бы сослаться
// на дату чужого дерева.
func requireDatesInTree(ctx context.Context, q rowQuerier, treeID uuid.UUID, dates ...*uuid.UUID) error {
	for _, dateID := range dates {
		if dateID == nil {
			continue
		}
		var exists bool
		if err := q.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM date_expression WHERE id = $1 AND tree_id = $2)`,
			*dateID, treeID).Scan(&exists); err != nil {
			return fmt.Errorf("family: проверить дату союза: %w", err)
		}
		if !exists {
			return fmt.Errorf("%w: дата %s не найдена в дереве союза", ErrValidation, *dateID)
		}
	}
	return nil
}

// unionByID читает неудалённый союз. Отсутствие строки — ErrNotFound.
func unionByID(ctx context.Context, q rowQuerier, unionID uuid.UUID) (Union, error) {
	union, err := scanUnion(q.QueryRow(ctx, `
SELECT `+unionColumns+`
FROM family_union
WHERE id = $1 AND deleted_at IS NULL`, unionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Union{}, ErrNotFound
	}
	if err != nil {
		return Union{}, fmt.Errorf("family: прочитать союз: %w", err)
	}
	return union, nil
}

// lockUnion читает союз и блокирует его строку до конца транзакции: так
// правка, удаление и изменение состава не перемешиваются между запросами.
func lockUnion(ctx context.Context, tx pgx.Tx, unionID uuid.UUID) (Union, error) {
	union, err := scanUnion(tx.QueryRow(ctx, `
SELECT `+unionColumns+`
FROM family_union
WHERE id = $1 AND deleted_at IS NULL
FOR UPDATE`, unionID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Union{}, ErrNotFound
	}
	if err != nil {
		return Union{}, fmt.Errorf("family: заблокировать союз: %w", err)
	}
	return union, nil
}

// scanUnion разбирает строку союза в порядке unionColumns.
func scanUnion(row pgx.Row) (Union, error) {
	var union Union
	err := row.Scan(&union.ID, &union.TreeID, &union.Kind, &union.Status,
		&union.StartDateID, &union.EndDateID, &union.PlaceText, &union.Notes,
		&union.Version)
	return union, err
}

// partnersByUnion читает участников союза в порядке position.
func partnersByUnion(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, unionID uuid.UUID) ([]Partner, error) {
	rows, err := q.Query(ctx, `
SELECT union_id, person_id, role, position
FROM family_partner
WHERE union_id = $1
ORDER BY position, person_id`, unionID)
	if err != nil {
		return nil, fmt.Errorf("family: список партнёров: %w", err)
	}
	defer rows.Close()

	partners := make([]Partner, 0)
	for rows.Next() {
		var partner Partner
		if err := rows.Scan(&partner.UnionID, &partner.PersonID, &partner.Role, &partner.Position); err != nil {
			return nil, fmt.Errorf("family: прочитать партнёра: %w", err)
		}
		partners = append(partners, partner)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("family: список партнёров: %w", err)
	}
	return partners, nil
}

// insertPartner добавляет участника союза одной командой: EXISTS проверяет,
// что персона есть в этом же дереве и не удалена. Position 0 означает «в
// конец списка». Нарушение уникальности — ErrConflict, отсутствие персоны —
// ErrValidation.
func insertPartner(ctx context.Context, tx pgx.Tx, unionID, treeID uuid.UUID, in PartnerInput) (Partner, error) {
	query := `
INSERT INTO family_partner (union_id, person_id, role, position)
SELECT $1, $2, $3, $4
WHERE EXISTS (
    SELECT 1 FROM person
    WHERE id = $2 AND tree_id = $5 AND deleted_at IS NULL
)
RETURNING union_id, person_id, role, position`
	args := []any{unionID, in.PersonID, in.Role, in.Position, treeID}
	if in.Position == 0 {
		query = `
INSERT INTO family_partner (union_id, person_id, role, position)
SELECT $1, $2, $3,
       coalesce((SELECT max(position) FROM family_partner WHERE union_id = $1), 0) + 1
WHERE EXISTS (
    SELECT 1 FROM person
    WHERE id = $2 AND tree_id = $4 AND deleted_at IS NULL
)
RETURNING union_id, person_id, role, position`
		args = []any{unionID, in.PersonID, in.Role, treeID}
	}

	var partner Partner
	err := tx.QueryRow(ctx, query, args...).
		Scan(&partner.UnionID, &partner.PersonID, &partner.Role, &partner.Position)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Partner{}, fmt.Errorf("%w: персона %s не найдена в дереве союза",
			ErrValidation, in.PersonID)
	case isUniqueViolation(err):
		return Partner{}, fmt.Errorf("%w: персона %s уже участвует в союзе",
			ErrConflict, in.PersonID)
	case isForeignKeyViolation(err):
		return Partner{}, fmt.Errorf("%w: персона %s не найдена в дереве союза",
			ErrValidation, in.PersonID)
	case err != nil:
		return Partner{}, fmt.Errorf("family: добавить партнёра: %w", err)
	}
	return partner, nil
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

// isCheckViolation — нарушение CHECK, включая parent_id <> child_id (23514).
func isCheckViolation(err error) bool {
	return sqlState(err) == "23514"
}

func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// unionToRecord переводит союз в представление истории.
func unionToRecord(u Union) unionRecord {
	return unionRecord{
		ID:          u.ID,
		TreeID:      u.TreeID,
		Kind:        u.Kind,
		Status:      u.Status,
		StartDateID: u.StartDateID,
		EndDateID:   u.EndDateID,
		PlaceText:   u.PlaceText,
		Notes:       u.Notes,
		Version:     u.Version,
	}
}

// partnerToRecord переводит участника в представление истории.
func partnerToRecord(p Partner) partnerRecord {
	return partnerRecord{
		UnionID:  p.UnionID,
		PersonID: p.PersonID,
		Role:     p.Role,
		Position: p.Position,
	}
}

// linkToRecord переводит связь в представление истории.
func linkToRecord(l Link) linkRecord {
	return linkRecord{
		ID:        l.ID,
		TreeID:    l.TreeID,
		ParentID:  l.ParentID,
		ChildID:   l.ChildID,
		Kind:      l.Kind,
		Certainty: l.Certainty,
		Notes:     l.Notes,
	}
}
