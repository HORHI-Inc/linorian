package source

import (
	"context"
	"errors"
	"fmt"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// repositoryColumns — единый порядок столбцов для чтения и возврата единицы
// хранения. Держим его в одном месте, чтобы scanRepository не расходился с
// SELECT и RETURNING.
const repositoryColumns = `id, tree_id, parent_id, kind, name, reference_code, place_id, notes`

// repositoryRecord — представление единицы хранения в журнале изменений.
// Отдельный тип нужен, чтобы JSON истории был стабильным и не зависел от
// имён полей доменной модели.
type repositoryRecord struct {
	ID            uuid.UUID  `json:"id"`
	TreeID        uuid.UUID  `json:"treeId"`
	ParentID      *uuid.UUID `json:"parentId"`
	Kind          string     `json:"kind"`
	Name          string     `json:"name"`
	ReferenceCode string     `json:"referenceCode"`
	PlaceID       *uuid.UUID `json:"placeId"`
	Notes         string     `json:"notes"`
}

// repositoryToRecord переводит единицу хранения в представление истории.
func repositoryToRecord(r Repository) repositoryRecord {
	return repositoryRecord{
		ID:            r.ID,
		TreeID:        r.TreeID,
		ParentID:      r.ParentID,
		Kind:          r.Kind,
		Name:          r.Name,
		ReferenceCode: r.ReferenceCode,
		PlaceID:       r.PlaceID,
		Notes:         r.Notes,
	}
}

// scanRepository разбирает строку единицы хранения в порядке repositoryColumns.
func scanRepository(row pgx.Row) (Repository, error) {
	var r Repository
	err := row.Scan(&r.ID, &r.TreeID, &r.ParentID, &r.Kind, &r.Name,
		&r.ReferenceCode, &r.PlaceID, &r.Notes)
	return r, err
}

// CreateRepository создаёт единицу хранения в дереве. ParentID необязателен:
// nil — верхний уровень. Родитель и место обязаны принадлежать тому же дереву
// и не быть удалёнными; непустой reference_code не должен повторяться среди
// неудалённых единиц дерева.
func (s *Service) CreateRepository(ctx context.Context, actorID, treeID uuid.UUID, in RepositoryInput) (Repository, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Repository{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Repository{}, err
	}
	input, err := validateRepositoryInput(in)
	if err != nil {
		return Repository{}, err
	}
	if err := s.requireTree(ctx, actorID, treeID, authz.ActionSourceCreate); err != nil {
		return Repository{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Repository{}, fmt.Errorf("source: начать транзакцию создания единицы хранения: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := requireRepositoryInTree(ctx, tx, treeID, input.ParentID); err != nil {
		return Repository{}, err
	}
	if err := requirePlaceInTree(ctx, tx, treeID, input.PlaceID); err != nil {
		return Repository{}, err
	}
	if err := requireUniqueReferenceCode(ctx, tx, treeID, input.ReferenceCode, uuid.Nil); err != nil {
		return Repository{}, err
	}

	repository, err := scanRepository(tx.QueryRow(ctx, `
INSERT INTO repository (tree_id, parent_id, kind, name, reference_code, place_id, notes)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING `+repositoryColumns,
		treeID, input.ParentID, input.Kind, input.Name, input.ReferenceCode,
		input.PlaceID, input.Notes))
	switch {
	case isForeignKeyViolation(err):
		return Repository{}, fmt.Errorf("%w: дерево, родитель или место единицы хранения не найдены", ErrValidation)
	case isCheckViolation(err):
		return Repository{}, fmt.Errorf("%w: единица хранения нарушает ограничения схемы", ErrValidation)
	case err != nil:
		return Repository{}, fmt.Errorf("source: создать единицу хранения: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     treeID,
		ActorID:    actorID,
		EntityType: EntityTypeRepository,
		EntityID:   repository.ID,
		Action:     revision.ActionCreate,
		After:      repositoryToRecord(repository),
	}); err != nil {
		return Repository{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Repository{}, fmt.Errorf("source: зафиксировать создание единицы хранения: %w", err)
	}
	return repository, nil
}

// GetRepository возвращает неудалённую единицу хранения. Доступно любой роли
// дерева; для чужого дерева и удалённой записи — ErrNotFound.
func (s *Service) GetRepository(ctx context.Context, userID, repositoryID uuid.UUID) (Repository, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Repository{}, err
	}
	if err := validateID("единицы хранения", repositoryID); err != nil {
		return Repository{}, err
	}

	repository, err := repositoryByID(ctx, s.pool, repositoryID)
	if err != nil {
		return Repository{}, err
	}
	if err := s.requireTree(ctx, userID, repository.TreeID, authz.ActionSourceRead); err != nil {
		return Repository{}, err
	}
	return repository, nil
}

// ListRepositories возвращает неудалённые единицы хранения дерева, свежие
// первыми. Иерархию клиент собирает по parentId; нарезки по уровням нет.
func (s *Service) ListRepositories(ctx context.Context, userID, treeID uuid.UUID) ([]Repository, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	if err := s.requireTree(ctx, userID, treeID, authz.ActionSourceRead); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
SELECT `+repositoryColumns+`
FROM repository
WHERE tree_id = $1 AND deleted_at IS NULL
ORDER BY created_at DESC, id`, treeID)
	if err != nil {
		return nil, fmt.Errorf("source: список единиц хранения: %w", err)
	}
	defer rows.Close()

	repositories := make([]Repository, 0)
	for rows.Next() {
		repository, err := scanRepository(rows)
		if err != nil {
			return nil, fmt.Errorf("source: прочитать единицу хранения: %w", err)
		}
		repositories = append(repositories, repository)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("source: список единиц хранения: %w", err)
	}
	return repositories, nil
}

// UpdateRepository заменяет изменяемые поля целиком: отсутствующие kind
// становится «other», nil в ParentID и PlaceID очищают родителя и место.
//
// Порядок блокировок важен: сначала единица читается без блокировки (нужно
// узнать дерево), проверяется роль, затем все неудалённые единицы дерева
// блокируются одним запросом в порядке id. Единый порядок исключает взаимную
// блокировку двух параллельных переносов и сериализует проверку иерархии:
// цикл не соберётся даже при конкурентных правках.
func (s *Service) UpdateRepository(ctx context.Context, actorID, repositoryID uuid.UUID, in RepositoryInput) (Repository, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Repository{}, err
	}
	if err := validateID("единицы хранения", repositoryID); err != nil {
		return Repository{}, err
	}
	input, err := validateRepositoryInput(in)
	if err != nil {
		return Repository{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Repository{}, fmt.Errorf("source: начать транзакцию правки единицы хранения: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := repositoryByID(ctx, tx, repositoryID)
	if err != nil {
		return Repository{}, err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionSourceUpdate); err != nil {
		return Repository{}, err
	}

	treeRepositories, err := repositoriesInTree(ctx, tx, current.TreeID, true)
	if err != nil {
		return Repository{}, err
	}
	byID := make(map[uuid.UUID]Repository, len(treeRepositories))
	for _, repository := range treeRepositories {
		byID[repository.ID] = repository
	}
	locked, ok := byID[repositoryID]
	if !ok {
		// Единицу удалили между чтением и блокировкой.
		return Repository{}, ErrNotFound
	}
	current = locked

	if err := validateParent(current.ID, input.ParentID, byID); err != nil {
		return Repository{}, err
	}
	if err := requirePlaceInTree(ctx, tx, current.TreeID, input.PlaceID); err != nil {
		return Repository{}, err
	}
	if err := requireUniqueReferenceCode(ctx, tx, current.TreeID, input.ReferenceCode, current.ID); err != nil {
		return Repository{}, err
	}

	updated, err := scanRepository(tx.QueryRow(ctx, `
UPDATE repository
SET parent_id = $2, kind = $3, name = $4, reference_code = $5, place_id = $6, notes = $7
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+repositoryColumns,
		repositoryID, input.ParentID, input.Kind, input.Name, input.ReferenceCode,
		input.PlaceID, input.Notes))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Repository{}, ErrNotFound
	case isForeignKeyViolation(err):
		return Repository{}, fmt.Errorf("%w: родитель или место единицы хранения не найдены", ErrValidation)
	case isCheckViolation(err):
		return Repository{}, fmt.Errorf("%w: единица хранения нарушает ограничения схемы", ErrValidation)
	case err != nil:
		return Repository{}, fmt.Errorf("source: обновить единицу хранения: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     updated.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeRepository,
		EntityID:   updated.ID,
		Action:     revision.ActionUpdate,
		Before:     repositoryToRecord(current),
		After:      repositoryToRecord(updated),
	}); err != nil {
		return Repository{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Repository{}, fmt.Errorf("source: зафиксировать правку единицы хранения: %w", err)
	}
	return updated, nil
}

// DeleteRepository мягко удаляет единицу хранения. Удаление запрещено, пока у
// неё есть неудалённые дочерние единицы (ErrConflict): иерархию сначала
// разбирают, как и требует ON DELETE RESTRICT в схеме. Источники остаются:
// repository_id обнуляется, потому что описание документа сохраняет ценность
// и без учреждения; каждое обнуление пишется в историю.
func (s *Service) DeleteRepository(ctx context.Context, actorID, repositoryID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("единицы хранения", repositoryID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("source: начать транзакцию удаления единицы хранения: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockRepository(ctx, tx, repositoryID)
	if err != nil {
		return err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionSourceDelete); err != nil {
		return err
	}

	var hasChildren bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM repository WHERE parent_id = $1 AND deleted_at IS NULL
)`, repositoryID).Scan(&hasChildren); err != nil {
		return fmt.Errorf("source: проверить дочерние единицы хранения: %w", err)
	}
	if hasChildren {
		return fmt.Errorf("%w: у единицы хранения есть дочерние, сначала удалите или перенесите их", ErrConflict)
	}

	sources, err := sourcesByRepository(ctx, tx, repositoryID, true)
	if err != nil {
		return err
	}
	if len(sources) > 0 {
		if _, err := tx.Exec(ctx, `
UPDATE source
SET repository_id = NULL
WHERE repository_id = $1 AND deleted_at IS NULL`, repositoryID); err != nil {
			return fmt.Errorf("source: отвязать источники от единицы хранения: %w", err)
		}
		for _, attached := range sources {
			detached := attached
			detached.RepositoryID = nil
			if err := s.record(ctx, tx, revision.Entry{
				TreeID:     current.TreeID,
				ActorID:    actorID,
				EntityType: EntityTypeSource,
				EntityID:   detached.ID,
				Action:     revision.ActionUpdate,
				Before:     sourceToRecord(attached),
				After:      sourceToRecord(detached),
			}); err != nil {
				return err
			}
		}
	}

	tag, err := tx.Exec(ctx, `
UPDATE repository
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND deleted_at IS NULL`, repositoryID)
	if err != nil {
		return fmt.Errorf("source: удалить единицу хранения: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeRepository,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     repositoryToRecord(current),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("source: зафиксировать удаление единицы хранения: %w", err)
	}
	return nil
}

// repositoryByID читает неудалённую единицу хранения. Отсутствие строки —
// ErrNotFound.
func repositoryByID(ctx context.Context, q rowQuerier, repositoryID uuid.UUID) (Repository, error) {
	repository, err := scanRepository(q.QueryRow(ctx, `
SELECT `+repositoryColumns+`
FROM repository
WHERE id = $1 AND deleted_at IS NULL`, repositoryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Repository{}, ErrNotFound
	}
	if err != nil {
		return Repository{}, fmt.Errorf("source: прочитать единицу хранения: %w", err)
	}
	return repository, nil
}

// lockRepository читает единицу хранения и блокирует её строку до конца
// транзакции: правка, удаление и смена родителя не перемешиваются.
func lockRepository(ctx context.Context, tx pgx.Tx, repositoryID uuid.UUID) (Repository, error) {
	repository, err := scanRepository(tx.QueryRow(ctx, `
SELECT `+repositoryColumns+`
FROM repository
WHERE id = $1 AND deleted_at IS NULL
FOR UPDATE`, repositoryID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Repository{}, ErrNotFound
	}
	if err != nil {
		return Repository{}, fmt.Errorf("source: заблокировать единицу хранения: %w", err)
	}
	return repository, nil
}

// repositoriesInTree читает неудалённые единицы хранения дерева. При
// forUpdate строки блокируются до конца транзакции: это сериализует смену
// родителя в границах дерева и не даёт двум параллельным переносам собрать
// цикл.
func repositoriesInTree(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, forUpdate bool) ([]Repository, error) {
	query := `
SELECT ` + repositoryColumns + `
FROM repository
WHERE tree_id = $1 AND deleted_at IS NULL
ORDER BY id`
	if forUpdate {
		query += `
FOR UPDATE`
	}

	rows, err := tx.Query(ctx, query, treeID)
	if err != nil {
		return nil, fmt.Errorf("source: прочитать единицы хранения дерева: %w", err)
	}
	defer rows.Close()

	repositories := make([]Repository, 0)
	for rows.Next() {
		repository, err := scanRepository(rows)
		if err != nil {
			return nil, fmt.Errorf("source: прочитать единицу хранения: %w", err)
		}
		repositories = append(repositories, repository)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("source: прочитать единицы хранения дерева: %w", err)
	}
	return repositories, nil
}

// requireRepositoryInTree проверяет необязательную ссылку на единицу
// хранения: nil — ссылки нет, иначе единица обязана существовать в этом же
// дереве и не быть удалённой. Строка блокируется FOR SHARE до конца
// транзакции: параллельное мягкое удаление не проскочит между проверкой и
// вставкой, а порядок «сначала ссылка, потом запись» не даёт цикла блокировок
// с UpdateRepository, который блокирует строки дерева.
func requireRepositoryInTree(ctx context.Context, q rowQuerier, treeID uuid.UUID, repositoryID *uuid.UUID) error {
	if repositoryID == nil {
		return nil
	}
	var marker int
	err := q.QueryRow(ctx, `
SELECT 1 FROM repository
WHERE id = $1 AND tree_id = $2 AND deleted_at IS NULL
FOR SHARE`, *repositoryID, treeID).Scan(&marker)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("%w: единица хранения %s не найдена в дереве", ErrValidation, *repositoryID)
	case err != nil:
		return fmt.Errorf("source: проверить единицу хранения: %w", err)
	}
	return nil
}

// requirePlaceInTree проверяет необязательную ссылку на место: nil — ссылки
// нет, иначе место обязано существовать в этом же дереве и не быть удалённым.
func requirePlaceInTree(ctx context.Context, q rowQuerier, treeID uuid.UUID, placeID *uuid.UUID) error {
	if placeID == nil {
		return nil
	}
	var exists bool
	if err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM place WHERE id = $1 AND tree_id = $2 AND deleted_at IS NULL
)`, *placeID, treeID).Scan(&exists); err != nil {
		return fmt.Errorf("source: проверить место хранения: %w", err)
	}
	if !exists {
		return fmt.Errorf("%w: место %s не найдено в дереве", ErrValidation, *placeID)
	}
	return nil
}

// requireUniqueReferenceCode проверяет, что непустой шифр не повторяется
// среди неудалённых единиц дерева. Схема 00010 не задаёт UNIQUE, поэтому
// проверка идёт в транзакции под рекомендательной блокировкой по паре
// «дерево + шифр»: два параллельных создания с одним шифром не проскочат оба.
// excludeID исключает саму правимую единицу (uuid.Nil при создании).
func requireUniqueReferenceCode(ctx context.Context, tx pgx.Tx, treeID uuid.UUID, code string, excludeID uuid.UUID) error {
	if code == "" {
		return nil
	}
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`,
		referenceCodeLockKey(treeID, code)); err != nil {
		return fmt.Errorf("source: заблокировать шифр единицы хранения: %w", err)
	}

	var exists bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM repository
    WHERE tree_id = $1 AND reference_code = $2 AND deleted_at IS NULL AND id <> $3
)`, treeID, code, excludeID).Scan(&exists); err != nil {
		return fmt.Errorf("source: проверить шифр единицы хранения: %w", err)
	}
	if exists {
		return fmt.Errorf("%w: шифр %q уже используется в дереве", ErrConflict, code)
	}
	return nil
}

// referenceCodeLockKey — ключ рекомендательной блокировки для пары
// «дерево + шифр». Короткие строки не проблема: hashtextextended сводит ключ
// к bigint, коллизии лишь сериализуют лишние операции.
func referenceCodeLockKey(treeID uuid.UUID, code string) string {
	return "source:repository:" + treeID.String() + ":" + code
}
