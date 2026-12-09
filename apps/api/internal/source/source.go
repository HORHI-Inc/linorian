package source

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// sourceColumns — единый порядок столбцов для чтения и возврата источника.
// Держим его в одном месте, чтобы scanSource не расходился с SELECT и
// RETURNING.
const sourceColumns = `id, tree_id, repository_id, kind, title, author, publication, year, url, archive_reference, license, access_terms, notes`

// sourceRecord — представление источника в журнале изменений. Отдельный тип
// нужен, чтобы JSON истории был стабильным и не зависел от имён полей
// доменной модели.
type sourceRecord struct {
	ID               uuid.UUID  `json:"id"`
	TreeID           uuid.UUID  `json:"treeId"`
	RepositoryID     *uuid.UUID `json:"repositoryId"`
	Kind             string     `json:"kind"`
	Title            string     `json:"title"`
	Author           string     `json:"author"`
	Publication      string     `json:"publication"`
	Year             *int       `json:"year"`
	URL              string     `json:"url"`
	ArchiveReference string     `json:"archiveReference"`
	License          string     `json:"license"`
	AccessTerms      string     `json:"accessTerms"`
	Notes            string     `json:"notes"`
}

// sourceToRecord переводит источник в представление истории.
func sourceToRecord(s Source) sourceRecord {
	return sourceRecord{
		ID:               s.ID,
		TreeID:           s.TreeID,
		RepositoryID:     s.RepositoryID,
		Kind:             s.Kind,
		Title:            s.Title,
		Author:           s.Author,
		Publication:      s.Publication,
		Year:             s.Year,
		URL:              s.URL,
		ArchiveReference: s.ArchiveReference,
		License:          s.License,
		AccessTerms:      s.AccessTerms,
		Notes:            s.Notes,
	}
}

// scanSource разбирает строку источника в порядке sourceColumns.
func scanSource(row pgx.Row) (Source, error) {
	var s Source
	err := row.Scan(&s.ID, &s.TreeID, &s.RepositoryID, &s.Kind, &s.Title,
		&s.Author, &s.Publication, &s.Year, &s.URL, &s.ArchiveReference,
		&s.License, &s.AccessTerms, &s.Notes)
	return s, err
}

// CreateSource создаёт источник в дереве. RepositoryID необязателен: nil —
// источник вне архива. Единица хранения обязана принадлежать тому же дереву
// и не быть удалённой.
func (s *Service) CreateSource(ctx context.Context, actorID, treeID uuid.UUID, in SourceInput) (Source, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Source{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Source{}, err
	}
	input, err := validateSourceInput(in)
	if err != nil {
		return Source{}, err
	}
	if err := s.requireTree(ctx, actorID, treeID, authz.ActionSourceCreate); err != nil {
		return Source{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Source{}, fmt.Errorf("source: начать транзакцию создания источника: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := requireRepositoryInTree(ctx, tx, treeID, input.RepositoryID); err != nil {
		return Source{}, err
	}

	created, err := scanSource(tx.QueryRow(ctx, `
INSERT INTO source (tree_id, repository_id, kind, title, author, publication,
                    year, url, archive_reference, license, access_terms, notes)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING `+sourceColumns,
		treeID, input.RepositoryID, input.Kind, input.Title, input.Author,
		input.Publication, input.Year, input.URL, input.ArchiveReference,
		input.License, input.AccessTerms, input.Notes))
	switch {
	case isForeignKeyViolation(err):
		return Source{}, fmt.Errorf("%w: дерево или единица хранения источника не найдены", ErrValidation)
	case isCheckViolation(err):
		return Source{}, fmt.Errorf("%w: источник нарушает ограничения схемы", ErrValidation)
	case err != nil:
		return Source{}, fmt.Errorf("source: создать источник: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     treeID,
		ActorID:    actorID,
		EntityType: EntityTypeSource,
		EntityID:   created.ID,
		Action:     revision.ActionCreate,
		After:      sourceToRecord(created),
	}); err != nil {
		return Source{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Source{}, fmt.Errorf("source: зафиксировать создание источника: %w", err)
	}
	return created, nil
}

// GetSource возвращает неудалённый источник. Доступно любой роли дерева; для
// чужого дерева и удалённой записи — ErrNotFound.
func (s *Service) GetSource(ctx context.Context, userID, sourceID uuid.UUID) (Source, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Source{}, err
	}
	if err := validateID("источника", sourceID); err != nil {
		return Source{}, err
	}

	found, err := sourceByID(ctx, s.pool, sourceID)
	if err != nil {
		return Source{}, err
	}
	if err := s.requireTree(ctx, userID, found.TreeID, authz.ActionSourceRead); err != nil {
		return Source{}, err
	}
	return found, nil
}

// ListSources возвращает неудалённые источники дерева, свежие первыми.
func (s *Service) ListSources(ctx context.Context, userID, treeID uuid.UUID) ([]Source, error) {
	return s.listSources(ctx, userID, treeID, "")
}

// SearchSources возвращает источники дерева, в названии которых встречается
// подстрока query: это фильтр ?q= из спеки EP-007 §5. Пустой запрос даёт тот
// же список, что ListSources. Поиск идёт по title и использует trgm-индекс
// 00013; за пределы дерева и удалённые источники не выходит.
func (s *Service) SearchSources(ctx context.Context, userID, treeID uuid.UUID, query string) ([]Source, error) {
	return s.listSources(ctx, userID, treeID, strings.TrimSpace(query))
}

// listSources — общая реализация списка и поиска источников.
func (s *Service) listSources(ctx context.Context, userID, treeID uuid.UUID, query string) ([]Source, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	if err := s.requireTree(ctx, userID, treeID, authz.ActionSourceRead); err != nil {
		return nil, err
	}

	statement := `
SELECT ` + sourceColumns + `
FROM source
WHERE tree_id = $1 AND deleted_at IS NULL`
	args := []any{treeID}
	if query != "" {
		statement += `
  AND title ILIKE '%' || $2 || '%'`
		args = append(args, query)
	}
	statement += `
ORDER BY created_at DESC, id`

	rows, err := s.pool.Query(ctx, statement, args...)
	if err != nil {
		return nil, fmt.Errorf("source: список источников: %w", err)
	}
	defer rows.Close()

	sources := make([]Source, 0)
	for rows.Next() {
		item, err := scanSource(rows)
		if err != nil {
			return nil, fmt.Errorf("source: прочитать источник: %w", err)
		}
		sources = append(sources, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("source: список источников: %w", err)
	}
	return sources, nil
}

// UpdateSource заменяет изменяемые поля целиком: отсутствующие kind
// становится «other», nil в RepositoryID и Year очищают архив и год.
//
// Порядок блокировок: сначала источник читается без блокировки (нужно дерево),
// проверяется роль и архив (FOR SHARE), и только потом блокируется строка
// источника. Тот же порядок «архив → источник» использует DeleteRepository,
// поэтому правка источника и удаление архива не образуют взаимной блокировки.
func (s *Service) UpdateSource(ctx context.Context, actorID, sourceID uuid.UUID, in SourceInput) (Source, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Source{}, err
	}
	if err := validateID("источника", sourceID); err != nil {
		return Source{}, err
	}
	input, err := validateSourceInput(in)
	if err != nil {
		return Source{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Source{}, fmt.Errorf("source: начать транзакцию правки источника: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := sourceByID(ctx, tx, sourceID)
	if err != nil {
		return Source{}, err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionSourceUpdate); err != nil {
		return Source{}, err
	}
	if err := requireRepositoryInTree(ctx, tx, current.TreeID, input.RepositoryID); err != nil {
		return Source{}, err
	}

	locked, err := lockSource(ctx, tx, sourceID)
	if err != nil {
		return Source{}, err
	}
	current = locked

	updated, err := scanSource(tx.QueryRow(ctx, `
UPDATE source
SET repository_id = $2, kind = $3, title = $4, author = $5, publication = $6,
    year = $7, url = $8, archive_reference = $9, license = $10,
    access_terms = $11, notes = $12
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+sourceColumns,
		sourceID, input.RepositoryID, input.Kind, input.Title, input.Author,
		input.Publication, input.Year, input.URL, input.ArchiveReference,
		input.License, input.AccessTerms, input.Notes))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Source{}, ErrNotFound
	case isForeignKeyViolation(err):
		return Source{}, fmt.Errorf("%w: единица хранения источника не найдена", ErrValidation)
	case isCheckViolation(err):
		return Source{}, fmt.Errorf("%w: источник нарушает ограничения схемы", ErrValidation)
	case err != nil:
		return Source{}, fmt.Errorf("source: обновить источник: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     updated.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeSource,
		EntityID:   updated.ID,
		Action:     revision.ActionUpdate,
		Before:     sourceToRecord(current),
		After:      sourceToRecord(updated),
	}); err != nil {
		return Source{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Source{}, fmt.Errorf("source: зафиксировать правку источника: %w", err)
	}
	return updated, nil
}

// DeleteSource мягко удаляет источник и все его неудалённые цитаты: в схеме
// ON DELETE CASCADE срабатывает только при физическом удалении, а мягкое
// удаление должно так же убирать цитаты из API. Каждая цитата и сам источник
// попадают в историю.
func (s *Service) DeleteSource(ctx context.Context, actorID, sourceID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("источника", sourceID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("source: начать транзакцию удаления источника: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockSource(ctx, tx, sourceID)
	if err != nil {
		return err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionSourceDelete); err != nil {
		return err
	}

	citations, err := citationsBySource(ctx, tx, sourceID, true)
	if err != nil {
		return err
	}
	if len(citations) > 0 {
		if _, err := tx.Exec(ctx, `
UPDATE citation
SET deleted_at = now(), updated_at = now()
WHERE source_id = $1 AND deleted_at IS NULL`, sourceID); err != nil {
			return fmt.Errorf("source: удалить цитаты источника: %w", err)
		}
		for _, citation := range citations {
			if err := s.record(ctx, tx, revision.Entry{
				TreeID:     current.TreeID,
				ActorID:    actorID,
				EntityType: EntityTypeCitation,
				EntityID:   citation.ID,
				Action:     revision.ActionDelete,
				Before:     citationToRecord(citation),
			}); err != nil {
				return err
			}
		}
	}

	tag, err := tx.Exec(ctx, `
UPDATE source
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND deleted_at IS NULL`, sourceID)
	if err != nil {
		return fmt.Errorf("source: удалить источник: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeSource,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     sourceToRecord(current),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("source: зафиксировать удаление источника: %w", err)
	}
	return nil
}

// sourceByID читает неудалённый источник. Отсутствие строки — ErrNotFound.
func sourceByID(ctx context.Context, q rowQuerier, sourceID uuid.UUID) (Source, error) {
	found, err := scanSource(q.QueryRow(ctx, `
SELECT `+sourceColumns+`
FROM source
WHERE id = $1 AND deleted_at IS NULL`, sourceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Source{}, ErrNotFound
	}
	if err != nil {
		return Source{}, fmt.Errorf("source: прочитать источник: %w", err)
	}
	return found, nil
}

// lockSource читает источник и блокирует его строку до конца транзакции:
// правка, удаление и создание цитат не перемешиваются.
func lockSource(ctx context.Context, tx pgx.Tx, sourceID uuid.UUID) (Source, error) {
	found, err := scanSource(tx.QueryRow(ctx, `
SELECT `+sourceColumns+`
FROM source
WHERE id = $1 AND deleted_at IS NULL
FOR UPDATE`, sourceID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Source{}, ErrNotFound
	}
	if err != nil {
		return Source{}, fmt.Errorf("source: заблокировать источник: %w", err)
	}
	return found, nil
}

// sourcesByRepository читает неудалённые источники единицы хранения. При
// forUpdate строки блокируются: удаление единицы отвязывает источники
// предсказуемо, без гонки с параллельной правкой.
func sourcesByRepository(ctx context.Context, tx pgx.Tx, repositoryID uuid.UUID, forUpdate bool) ([]Source, error) {
	query := `
SELECT ` + sourceColumns + `
FROM source
WHERE repository_id = $1 AND deleted_at IS NULL
ORDER BY id`
	if forUpdate {
		query += `
FOR UPDATE`
	}

	rows, err := tx.Query(ctx, query, repositoryID)
	if err != nil {
		return nil, fmt.Errorf("source: прочитать источники единицы хранения: %w", err)
	}
	defer rows.Close()

	sources := make([]Source, 0)
	for rows.Next() {
		item, err := scanSource(rows)
		if err != nil {
			return nil, fmt.Errorf("source: прочитать источник: %w", err)
		}
		sources = append(sources, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("source: прочитать источники единицы хранения: %w", err)
	}
	return sources, nil
}
