package media

import (
	"context"
	"errors"
	"fmt"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// linkColumns — единый порядок столбцов media_link для чтения и RETURNING.
const linkColumns = `media_id, target_type, target_id, role, position`

// Link привязывает медиаобъект к сущности дерева: персоне, событию, союзу,
// источнику, цитате или месту. Цель обязана принадлежать дереву объекта и не
// быть удалённой; повторная привязка той же роли — ErrConflict. Доступно
// tree_admin, editor и researcher (media.update).
func (s *Service) Link(ctx context.Context, actorID, mediaID uuid.UUID, in LinkInput) (Link, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Link{}, err
	}
	if err := validateID("медиаобъекта", mediaID); err != nil {
		return Link{}, err
	}
	input, err := validateLinkInput(in)
	if err != nil {
		return Link{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Link{}, fmt.Errorf("media: начать транзакцию привязки: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	object, err := lockObject(ctx, tx, mediaID)
	if err != nil {
		return Link{}, err
	}
	if err := s.requireTree(ctx, actorID, object.TreeID, authz.ActionMediaUpdate); err != nil {
		return Link{}, err
	}
	if err := requireTarget(ctx, tx, object.TreeID, input.TargetType, input.TargetID); err != nil {
		return Link{}, err
	}

	link, err := scanLink(tx.QueryRow(ctx, `
INSERT INTO media_link (media_id, target_type, target_id, role, position)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+linkColumns,
		mediaID, input.TargetType, input.TargetID, input.Role, input.Position))
	switch {
	case isUniqueViolation(err):
		return Link{}, fmt.Errorf("%w: такая привязка уже существует", ErrConflict)
	case isForeignKeyViolation(err):
		return Link{}, fmt.Errorf("%w: медиаобъект не найден", ErrNotFound)
	case err != nil:
		return Link{}, fmt.Errorf("media: создать привязку: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     object.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeLink,
		EntityID:   mediaID,
		Action:     revision.ActionCreate,
		After:      linkToRecord(link),
	}); err != nil {
		return Link{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Link{}, fmt.Errorf("media: зафиксировать привязку: %w", err)
	}
	return link, nil
}

// Unlink удаляет привязку медиаобъекта к цели. Пустая роль означает other — та
// же роль по умолчанию, что и при создании. Отсутствующая привязка — ErrNotFound.
// Доступно tree_admin, editor и researcher (media.update).
func (s *Service) Unlink(ctx context.Context, actorID, mediaID uuid.UUID, targetType string, targetID uuid.UUID, role string) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("медиаобъекта", mediaID); err != nil {
		return err
	}
	targetType, role, err := validateLinkKey(targetType, role, targetID)
	if err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("media: начать транзакцию удаления привязки: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	object, err := lockObject(ctx, tx, mediaID)
	if err != nil {
		return err
	}
	if err := s.requireTree(ctx, actorID, object.TreeID, authz.ActionMediaUpdate); err != nil {
		return err
	}

	var removed Link
	err = tx.QueryRow(ctx, `
DELETE FROM media_link
WHERE media_id = $1 AND target_type = $2 AND target_id = $3 AND role = $4
RETURNING `+linkColumns, mediaID, targetType, targetID, role).
		Scan(&removed.MediaID, &removed.TargetType, &removed.TargetID, &removed.Role, &removed.Position)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("media: удалить привязку: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     object.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeLink,
		EntityID:   mediaID,
		Action:     revision.ActionDelete,
		Before:     linkToRecord(removed),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("media: зафиксировать удаление привязки: %w", err)
	}
	return nil
}

// Links возвращает привязки объекта в порядке position. Доступно любой роли
// дерева; для чужого дерева и удалённого объекта — ErrNotFound.
func (s *Service) Links(ctx context.Context, userID, mediaID uuid.UUID) ([]Link, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("медиаобъекта", mediaID); err != nil {
		return nil, err
	}

	object, err := objectByID(ctx, s.pool, mediaID)
	if err != nil {
		return nil, err
	}
	if err := s.requireTree(ctx, userID, object.TreeID, authz.ActionMediaRead); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
SELECT `+linkColumns+`
FROM media_link
WHERE media_id = $1
ORDER BY position, target_type, target_id, role`, mediaID)
	if err != nil {
		return nil, fmt.Errorf("media: список привязок: %w", err)
	}
	defer rows.Close()

	links := make([]Link, 0)
	for rows.Next() {
		link, err := scanLink(rows)
		if err != nil {
			return nil, fmt.Errorf("media: прочитать привязку: %w", err)
		}
		links = append(links, link)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("media: список привязок: %w", err)
	}
	return links, nil
}

// scanLink разбирает строку в порядке linkColumns.
func scanLink(row pgx.Row) (Link, error) {
	var link Link
	err := row.Scan(&link.MediaID, &link.TargetType, &link.TargetID, &link.Role, &link.Position)
	return link, err
}
