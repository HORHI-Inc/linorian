package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// citationColumns — единый порядок столбцов для чтения и возврата цитаты.
// Держим его в одном месте, чтобы scanCitation не расходился с SELECT и
// RETURNING.
const citationColumns = `id, tree_id, source_id, page, sheet, quote, interpretation, fragment`

// citationRecord — представление цитаты в журнале изменений. Отдельный тип
// нужен, чтобы JSON истории был стабильным и не зависел от имён полей
// доменной модели.
type citationRecord struct {
	ID             uuid.UUID       `json:"id"`
	TreeID         uuid.UUID       `json:"treeId"`
	SourceID       uuid.UUID       `json:"sourceId"`
	Page           string          `json:"page"`
	Sheet          string          `json:"sheet"`
	Quote          string          `json:"quote"`
	Interpretation string          `json:"interpretation"`
	Fragment       json.RawMessage `json:"fragment"`
}

// citationToRecord переводит цитату в представление истории.
func citationToRecord(c Citation) citationRecord {
	return citationRecord{
		ID:             c.ID,
		TreeID:         c.TreeID,
		SourceID:       c.SourceID,
		Page:           c.Page,
		Sheet:          c.Sheet,
		Quote:          c.Quote,
		Interpretation: c.Interpretation,
		Fragment:       c.Fragment,
	}
}

// scanCitation разбирает строку цитаты в порядке citationColumns. NULL в
// fragment превращается в nil-срез, а не в пустой JSON.
func scanCitation(row pgx.Row) (Citation, error) {
	var (
		c        Citation
		fragment []byte
	)
	err := row.Scan(&c.ID, &c.TreeID, &c.SourceID, &c.Page, &c.Sheet,
		&c.Quote, &c.Interpretation, &fragment)
	if fragment != nil {
		c.Fragment = json.RawMessage(fragment)
	}
	return c, err
}

// CreateCitation создаёт цитату в источнике. Дерево берётся из источника,
// поэтому цитата не может оказаться в чужом дереве. Источник обязан
// существовать и не быть удалённым; fragment — валидный JSON или nil.
func (s *Service) CreateCitation(ctx context.Context, actorID, sourceID uuid.UUID, in CitationInput) (Citation, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Citation{}, err
	}
	if err := validateID("источника", sourceID); err != nil {
		return Citation{}, err
	}
	input, err := validateCitationInput(in)
	if err != nil {
		return Citation{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Citation{}, fmt.Errorf("source: начать транзакцию создания цитаты: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	parent, err := lockSource(ctx, tx, sourceID)
	if err != nil {
		return Citation{}, err
	}
	if err := s.requireTree(ctx, actorID, parent.TreeID, authz.ActionSourceCreate); err != nil {
		return Citation{}, err
	}

	created, err := scanCitation(tx.QueryRow(ctx, `
INSERT INTO citation (tree_id, source_id, page, sheet, quote, interpretation, fragment)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING `+citationColumns,
		parent.TreeID, sourceID, input.Page, input.Sheet, input.Quote,
		input.Interpretation, input.Fragment))
	switch {
	case isForeignKeyViolation(err):
		return Citation{}, fmt.Errorf("%w: источник цитаты не найден", ErrValidation)
	case err != nil:
		return Citation{}, fmt.Errorf("source: создать цитату: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     parent.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeCitation,
		EntityID:   created.ID,
		Action:     revision.ActionCreate,
		After:      citationToRecord(created),
	}); err != nil {
		return Citation{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Citation{}, fmt.Errorf("source: зафиксировать создание цитаты: %w", err)
	}
	return created, nil
}

// GetCitation возвращает неудалённую цитату. Доступно любой роли дерева; для
// чужого дерева и удалённой записи — ErrNotFound.
func (s *Service) GetCitation(ctx context.Context, userID, citationID uuid.UUID) (Citation, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Citation{}, err
	}
	if err := validateID("цитаты", citationID); err != nil {
		return Citation{}, err
	}

	found, err := citationByID(ctx, s.pool, citationID)
	if err != nil {
		return Citation{}, err
	}
	if err := s.requireTree(ctx, userID, found.TreeID, authz.ActionSourceRead); err != nil {
		return Citation{}, err
	}
	return found, nil
}

// ListCitations возвращает неудалённые цитаты источника, свежие первыми.
// Источник обязан быть виден пользователю: для чужого дерева — ErrNotFound.
func (s *Service) ListCitations(ctx context.Context, userID, sourceID uuid.UUID) ([]Citation, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("источника", sourceID); err != nil {
		return nil, err
	}

	parent, err := sourceByID(ctx, s.pool, sourceID)
	if err != nil {
		return nil, err
	}
	if err := s.requireTree(ctx, userID, parent.TreeID, authz.ActionSourceRead); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
SELECT `+citationColumns+`
FROM citation
WHERE source_id = $1 AND deleted_at IS NULL
ORDER BY created_at DESC, id`, sourceID)
	if err != nil {
		return nil, fmt.Errorf("source: список цитат: %w", err)
	}
	defer rows.Close()

	citations := make([]Citation, 0)
	for rows.Next() {
		citation, err := scanCitation(rows)
		if err != nil {
			return nil, fmt.Errorf("source: прочитать цитату: %w", err)
		}
		citations = append(citations, citation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("source: список цитат: %w", err)
	}
	return citations, nil
}

// UpdateCitation заменяет изменяемые поля целиком: страница, лист, цитата и
// интерпретация становятся пустой строкой, если их нет; nil в fragment
// очищает фрагмент. Источник цитаты не меняется.
func (s *Service) UpdateCitation(ctx context.Context, actorID, citationID uuid.UUID, in CitationInput) (Citation, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Citation{}, err
	}
	if err := validateID("цитаты", citationID); err != nil {
		return Citation{}, err
	}
	input, err := validateCitationInput(in)
	if err != nil {
		return Citation{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Citation{}, fmt.Errorf("source: начать транзакцию правки цитаты: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockCitation(ctx, tx, citationID)
	if err != nil {
		return Citation{}, err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionSourceUpdate); err != nil {
		return Citation{}, err
	}

	updated, err := scanCitation(tx.QueryRow(ctx, `
UPDATE citation
SET page = $2, sheet = $3, quote = $4, interpretation = $5, fragment = $6
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+citationColumns,
		citationID, input.Page, input.Sheet, input.Quote, input.Interpretation,
		input.Fragment))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Citation{}, ErrNotFound
	case err != nil:
		return Citation{}, fmt.Errorf("source: обновить цитату: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     updated.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeCitation,
		EntityID:   updated.ID,
		Action:     revision.ActionUpdate,
		Before:     citationToRecord(current),
		After:      citationToRecord(updated),
	}); err != nil {
		return Citation{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Citation{}, fmt.Errorf("source: зафиксировать правку цитаты: %w", err)
	}
	return updated, nil
}

// DeleteCitation мягко удаляет цитату: строка остаётся в базе и истории, из
// API и списков исчезает.
func (s *Service) DeleteCitation(ctx context.Context, actorID, citationID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("цитаты", citationID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("source: начать транзакцию удаления цитаты: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockCitation(ctx, tx, citationID)
	if err != nil {
		return err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionSourceDelete); err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `
UPDATE citation
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND deleted_at IS NULL`, citationID)
	if err != nil {
		return fmt.Errorf("source: удалить цитату: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeCitation,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     citationToRecord(current),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("source: зафиксировать удаление цитаты: %w", err)
	}
	return nil
}

// citationByID читает неудалённую цитату. Отсутствие строки — ErrNotFound.
func citationByID(ctx context.Context, q rowQuerier, citationID uuid.UUID) (Citation, error) {
	citation, err := scanCitation(q.QueryRow(ctx, `
SELECT `+citationColumns+`
FROM citation
WHERE id = $1 AND deleted_at IS NULL`, citationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Citation{}, ErrNotFound
	}
	if err != nil {
		return Citation{}, fmt.Errorf("source: прочитать цитату: %w", err)
	}
	return citation, nil
}

// lockCitation читает цитату и блокирует её строку до конца транзакции.
func lockCitation(ctx context.Context, tx pgx.Tx, citationID uuid.UUID) (Citation, error) {
	citation, err := scanCitation(tx.QueryRow(ctx, `
SELECT `+citationColumns+`
FROM citation
WHERE id = $1 AND deleted_at IS NULL
FOR UPDATE`, citationID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Citation{}, ErrNotFound
	}
	if err != nil {
		return Citation{}, fmt.Errorf("source: заблокировать цитату: %w", err)
	}
	return citation, nil
}

// citationsBySource читает неудалённые цитаты источника. При forUpdate строки
// блокируются: удаление источника и правка цитаты не перемешиваются.
func citationsBySource(ctx context.Context, tx pgx.Tx, sourceID uuid.UUID, forUpdate bool) ([]Citation, error) {
	query := `
SELECT ` + citationColumns + `
FROM citation
WHERE source_id = $1 AND deleted_at IS NULL
ORDER BY id`
	if forUpdate {
		query += `
FOR UPDATE`
	}

	rows, err := tx.Query(ctx, query, sourceID)
	if err != nil {
		return nil, fmt.Errorf("source: прочитать цитаты источника: %w", err)
	}
	defer rows.Close()

	citations := make([]Citation, 0)
	for rows.Next() {
		citation, err := scanCitation(rows)
		if err != nil {
			return nil, fmt.Errorf("source: прочитать цитату: %w", err)
		}
		citations = append(citations, citation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("source: прочитать цитаты источника: %w", err)
	}
	return citations, nil
}
