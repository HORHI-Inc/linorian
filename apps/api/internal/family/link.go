package family

import (
	"context"
	"errors"
	"fmt"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// linkColumns — единый порядок столбцов для чтения и возврата связи.
const linkColumns = `id, tree_id, parent_id, child_id, kind, certainty, notes`

// CreateLink создаёт связь родитель–ребёнок. Родитель и ребёнок обязаны быть
// неудалёнными персонами того же дерева (проверка SQL), быть разными людьми;
// дубликат (tree_id, parent_id, child_id, kind) отклоняется как ErrConflict —
// но та же пара с другим видом связи допустима (биологическая и приёмная).
func (s *Service) CreateLink(ctx context.Context, actorID, treeID uuid.UUID, in LinkInput) (Link, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Link{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Link{}, err
	}
	input, err := validateLinkInput(in)
	if err != nil {
		return Link{}, err
	}
	if err := s.requireTree(ctx, actorID, treeID, authz.ActionFamilyCreate); err != nil {
		return Link{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Link{}, fmt.Errorf("family: начать транзакцию создания связи: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	link, err := scanLink(tx.QueryRow(ctx, `
INSERT INTO parent_child_link (tree_id, parent_id, child_id, kind, certainty, notes)
SELECT $1, $2, $3, $4, $5, $6
WHERE EXISTS (
    SELECT 1 FROM person
    WHERE id = $2 AND tree_id = $1 AND deleted_at IS NULL
)
AND EXISTS (
    SELECT 1 FROM person
    WHERE id = $3 AND tree_id = $1 AND deleted_at IS NULL
)
RETURNING `+linkColumns,
		treeID, input.ParentID, input.ChildID, input.Kind, input.Certainty, input.Notes))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Link{}, fmt.Errorf("%w: родитель и ребёнок должны быть персонами этого дерева",
			ErrValidation)
	case isUniqueViolation(err):
		return Link{}, fmt.Errorf("%w: такая связь уже существует", ErrConflict)
	case isCheckViolation(err):
		return Link{}, fmt.Errorf("%w: некорректная связь родитель–ребёнок", ErrValidation)
	case isForeignKeyViolation(err):
		return Link{}, fmt.Errorf("%w: родитель и ребёнок должны быть персонами этого дерева",
			ErrValidation)
	case err != nil:
		return Link{}, fmt.Errorf("family: создать связь: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     treeID,
		ActorID:    actorID,
		EntityType: EntityTypeLink,
		EntityID:   link.ID,
		Action:     revision.ActionCreate,
		After:      linkToRecord(link),
	}); err != nil {
		return Link{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Link{}, fmt.Errorf("family: зафиксировать создание связи: %w", err)
	}
	return link, nil
}

// ListLinks возвращает неудалённые связи дерева в порядке создания. Доступно
// любой роли дерева; для чужого дерева — ErrNotFound.
func (s *Service) ListLinks(ctx context.Context, userID, treeID uuid.UUID) ([]Link, error) {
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
SELECT `+linkColumns+`
FROM parent_child_link
WHERE tree_id = $1 AND deleted_at IS NULL
ORDER BY created_at, id`, treeID)
	if err != nil {
		return nil, fmt.Errorf("family: список связей: %w", err)
	}
	defer rows.Close()

	links := make([]Link, 0)
	for rows.Next() {
		link, err := scanLink(rows)
		if err != nil {
			return nil, fmt.Errorf("family: прочитать связь: %w", err)
		}
		links = append(links, link)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("family: список связей: %w", err)
	}
	return links, nil
}

// DeleteLink мягко удаляет связь. Уникальность (tree_id, parent_id, child_id,
// kind) сохраняется и после мягкого удаления: повторное создание такой связи
// вернёт ErrConflict, восстановление — отдельная операция.
func (s *Service) DeleteLink(ctx context.Context, actorID, linkID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("связи", linkID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("family: начать транзакцию удаления связи: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockLink(ctx, tx, linkID)
	if err != nil {
		return err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionFamilyDelete); err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `
UPDATE parent_child_link
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND deleted_at IS NULL`, linkID)
	if err != nil {
		return fmt.Errorf("family: удалить связь: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeLink,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     linkToRecord(current),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("family: зафиксировать удаление связи: %w", err)
	}
	return nil
}

// lockLink читает неудалённую связь и блокирует её строку до конца
// транзакции, чтобы правка прав и удаление не перемешивались.
func lockLink(ctx context.Context, tx pgx.Tx, linkID uuid.UUID) (Link, error) {
	link, err := scanLink(tx.QueryRow(ctx, `
SELECT `+linkColumns+`
FROM parent_child_link
WHERE id = $1 AND deleted_at IS NULL
FOR UPDATE`, linkID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Link{}, ErrNotFound
	}
	if err != nil {
		return Link{}, fmt.Errorf("family: заблокировать связь: %w", err)
	}
	return link, nil
}

// scanLink разбирает строку связи в порядке linkColumns.
func scanLink(row pgx.Row) (Link, error) {
	var link Link
	err := row.Scan(&link.ID, &link.TreeID, &link.ParentID, &link.ChildID,
		&link.Kind, &link.Certainty, &link.Notes)
	return link, err
}
