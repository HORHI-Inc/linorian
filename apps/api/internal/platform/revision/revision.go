// Package revision — журнал изменений доменных сущностей LINORIAN.
//
// Каждое создание, изменение и удаление персоны, имени, союза, связи и
// события пишет строку в revision: кто (актор), что (тип и id сущности),
// какое действие, значения до и после и канал. История нужна для отката,
// разбора конфликтов и доверия к данным: она только пополняется.
//
// Запись выполняется в транзакции вызывающего сервиса: если бизнес-операция
// откатилась, откатится и строка истории.
package revision

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Действия журнала.
const (
	ActionCreate = "create"
	ActionUpdate = "update"
	ActionDelete = "delete"
)

// Entry — одно изменение сущности.
type Entry struct {
	TreeID     uuid.UUID
	ActorID    uuid.UUID
	EntityType string
	EntityID   uuid.UUID
	Action     string
	Before     any
	After      any
}

// Row — прочитанная строка журнала.
type Row struct {
	ID         int64
	TreeID     uuid.UUID
	ActorID    *uuid.UUID
	EntityType string
	EntityID   uuid.UUID
	Action     string
	Before     json.RawMessage
	After      json.RawMessage
	CreatedAt  time.Time
}

// Recorder — минимальный интерфейс записи, который принимают сервисы.
type Recorder interface {
	Record(ctx context.Context, tx pgx.Tx, e Entry) error
}

// Log — журнал поверх PostgreSQL.
type Log struct {
	pool *pgxpool.Pool
}

// New создаёт журнал. nil-пул допустим только для сервисов без истории:
// вызов Record с таким журналом вернёт ошибку, а не панику.
func New(pool *pgxpool.Pool) *Log {
	return &Log{pool: pool}
}

// Record пишет строку в revision в переданной транзакции.
func (l *Log) Record(ctx context.Context, tx pgx.Tx, e Entry) error {
	if tx == nil {
		return fmt.Errorf("revision: запись без транзакции")
	}
	if err := validate(e); err != nil {
		return err
	}

	before, err := marshal(e.Before)
	if err != nil {
		return fmt.Errorf("revision: before: %w", err)
	}
	after, err := marshal(e.After)
	if err != nil {
		return fmt.Errorf("revision: after: %w", err)
	}

	_, err = tx.Exec(ctx, `
INSERT INTO revision (tree_id, actor_user_id, entity_type, entity_id, action, before, after, channel)
VALUES ($1, $2, $3, $4, $5, $6, $7, 'api')`,
		e.TreeID, e.ActorID, e.EntityType, e.EntityID, e.Action, before, after)
	if err != nil {
		return fmt.Errorf("revision: запись %s %s: %w", e.EntityType, e.Action, err)
	}
	return nil
}

// List читает историю сущности, свежие строки первыми.
func (l *Log) List(ctx context.Context, treeID uuid.UUID, entityType string, entityID uuid.UUID, limit int) ([]Row, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := l.pool.Query(ctx, `
SELECT id, tree_id, actor_user_id, entity_type, entity_id, action, before, after, created_at
FROM revision
WHERE tree_id = $1 AND entity_type = $2 AND entity_id = $3
ORDER BY id DESC
LIMIT $4`, treeID, entityType, entityID, limit)
	if err != nil {
		return nil, fmt.Errorf("revision: чтение истории: %w", err)
	}
	defer rows.Close()

	var result []Row
	for rows.Next() {
		var row Row
		if err := rows.Scan(&row.ID, &row.TreeID, &row.ActorID, &row.EntityType,
			&row.EntityID, &row.Action, &row.Before, &row.After, &row.CreatedAt); err != nil {
			return nil, fmt.Errorf("revision: разбор строки: %w", err)
		}
		result = append(result, row)
	}
	return result, rows.Err()
}

func validate(e Entry) error {
	switch {
	case e.TreeID == uuid.Nil:
		return fmt.Errorf("revision: пустой tree_id")
	case e.ActorID == uuid.Nil:
		return fmt.Errorf("revision: пустой actor_id")
	case e.EntityType == "":
		return fmt.Errorf("revision: пустой тип сущности")
	case e.EntityID == uuid.Nil:
		return fmt.Errorf("revision: пустой id сущности")
	}
	switch e.Action {
	case ActionCreate, ActionUpdate, ActionDelete:
	default:
		return fmt.Errorf("revision: неизвестное действие %q", e.Action)
	}
	return nil
}

func marshal(v any) ([]byte, error) {
	if v == nil {
		return []byte("null"), nil
	}
	return json.Marshal(v)
}
