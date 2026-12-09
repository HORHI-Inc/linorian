package assertion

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

// Evidence возвращает доказательства утверждения: поддерживающие первыми,
// затем опровергающие, внутри направления — в порядке добавления.
// Доступно любой роли дерева; для чужого дерева и удалённого утверждения —
// ErrNotFound.
func (s *Service) Evidence(ctx context.Context, userID, assertionID uuid.UUID) ([]Evidence, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("утверждения", assertionID); err != nil {
		return nil, err
	}

	item, err := assertionByID(ctx, s.pool, assertionID)
	if err != nil {
		return nil, err
	}
	if _, err := s.requireTree(ctx, userID, item.TreeID, authz.ActionAssertionRead); err != nil {
		return nil, err
	}
	return evidenceByAssertion(ctx, s.pool, assertionID)
}

// AddEvidence привязывает цитату к утверждению с направлением supports или
// refutes. Цитата обязана принадлежать тому же дереву и не быть удалённой.
// Повторная пара (утверждение, цитата, направление) — ErrConflict; та же
// цитата в другом направлении допустима.
//
// Изменение состава доказательств пишется в историю как update утверждения.
func (s *Service) AddEvidence(ctx context.Context, actorID, assertionID, citationID uuid.UUID, direction, note string) (Evidence, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Evidence{}, err
	}
	if err := validateID("утверждения", assertionID); err != nil {
		return Evidence{}, err
	}
	if err := validateID("цитаты", citationID); err != nil {
		return Evidence{}, err
	}
	normalizedDirection, err := validateDirection(direction)
	if err != nil {
		return Evidence{}, err
	}
	normalizedNote := strings.TrimSpace(note)

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Evidence{}, fmt.Errorf("assertion: начать транзакцию добавления доказательства: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockAssertion(ctx, tx, assertionID)
	if err != nil {
		return Evidence{}, err
	}
	if _, err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionAssertionUpdate); err != nil {
		return Evidence{}, err
	}
	if err := requireCitationInTree(ctx, tx, citationID, current.TreeID); err != nil {
		return Evidence{}, err
	}

	before, err := evidenceByAssertion(ctx, tx, assertionID)
	if err != nil {
		return Evidence{}, err
	}

	created := Evidence{
		AssertionID: assertionID,
		CitationID:  citationID,
		Direction:   normalizedDirection,
		Note:        normalizedNote,
	}
	_, err = tx.Exec(ctx, `
INSERT INTO assertion_evidence (assertion_id, citation_id, direction, note)
VALUES ($1, $2, $3, $4)`,
		created.AssertionID, created.CitationID, created.Direction, created.Note)
	switch {
	case isUniqueViolation(err):
		return Evidence{}, fmt.Errorf("%w: цитата %s уже %s это утверждение",
			ErrConflict, citationID, normalizedDirection)
	case isForeignKeyViolation(err):
		return Evidence{}, fmt.Errorf("%w: утверждение или цитата не найдены", ErrValidation)
	case err != nil:
		return Evidence{}, fmt.Errorf("assertion: добавить доказательство: %w", err)
	}

	after, err := evidenceByAssertion(ctx, tx, assertionID)
	if err != nil {
		return Evidence{}, err
	}
	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeAssertion,
		EntityID:   current.ID,
		Action:     revision.ActionUpdate,
		Before:     assertionToRecord(current, before),
		After:      assertionToRecord(current, after),
	}); err != nil {
		return Evidence{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Evidence{}, fmt.Errorf("assertion: зафиксировать добавление доказательства: %w", err)
	}
	return created, nil
}

// RemoveEvidence отвязывает цитату от утверждения в заданном направлении.
// Нет такой связи — ErrNotFound. Изменение состава доказательств пишется в
// историю как update утверждения.
func (s *Service) RemoveEvidence(ctx context.Context, actorID, assertionID, citationID uuid.UUID, direction string) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("утверждения", assertionID); err != nil {
		return err
	}
	if err := validateID("цитаты", citationID); err != nil {
		return err
	}
	normalizedDirection, err := validateDirection(direction)
	if err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("assertion: начать транзакцию удаления доказательства: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockAssertion(ctx, tx, assertionID)
	if err != nil {
		return err
	}
	if _, err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionAssertionUpdate); err != nil {
		return err
	}

	before, err := evidenceByAssertion(ctx, tx, assertionID)
	if err != nil {
		return err
	}

	var removed Evidence
	err = tx.QueryRow(ctx, `
DELETE FROM assertion_evidence
WHERE assertion_id = $1 AND citation_id = $2 AND direction = $3
RETURNING assertion_id, citation_id, direction, note`,
		assertionID, citationID, normalizedDirection).
		Scan(&removed.AssertionID, &removed.CitationID, &removed.Direction, &removed.Note)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("assertion: удалить доказательство: %w", err)
	}

	after, err := evidenceByAssertion(ctx, tx, assertionID)
	if err != nil {
		return err
	}
	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeAssertion,
		EntityID:   current.ID,
		Action:     revision.ActionUpdate,
		Before:     assertionToRecord(current, before),
		After:      assertionToRecord(current, after),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("assertion: зафиксировать удаление доказательства: %w", err)
	}
	return nil
}

// evidenceByAssertion читает доказательства утверждения в стабильном порядке:
// поддерживающие, затем опровергающие, внутри — по времени и цитате.
func evidenceByAssertion(ctx context.Context, q rowsQuerier, assertionID uuid.UUID) ([]Evidence, error) {
	rows, err := q.Query(ctx, `
SELECT assertion_id, citation_id, direction, note
FROM assertion_evidence
WHERE assertion_id = $1
ORDER BY CASE direction WHEN 'supports' THEN 1 ELSE 2 END, created_at, citation_id`,
		assertionID)
	if err != nil {
		return nil, fmt.Errorf("assertion: список доказательств: %w", err)
	}
	defer rows.Close()

	items := make([]Evidence, 0)
	for rows.Next() {
		var item Evidence
		if err := rows.Scan(&item.AssertionID, &item.CitationID, &item.Direction, &item.Note); err != nil {
			return nil, fmt.Errorf("assertion: прочитать доказательство: %w", err)
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("assertion: список доказательств: %w", err)
	}
	return items, nil
}

// requireCitationInTree проверяет, что цитата существует в этом же дереве и не
// удалена: внешний ключ схемы гарантирует только существование, а не
// принадлежность дереву.
func requireCitationInTree(ctx context.Context, q rowQuerier, citationID, treeID uuid.UUID) error {
	var exists bool
	if err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM citation
    WHERE id = $1 AND tree_id = $2 AND deleted_at IS NULL
)`, citationID, treeID).Scan(&exists); err != nil {
		return fmt.Errorf("assertion: проверить цитату: %w", err)
	}
	if !exists {
		return fmt.Errorf("%w: цитата %s не найдена в дереве утверждения", ErrValidation, citationID)
	}
	return nil
}
