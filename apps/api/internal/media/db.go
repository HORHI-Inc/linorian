package media

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// storedColumns — единый порядок столбцов media_object для чтения и RETURNING.
// Width и Height в схеме nullable, наружу Object отдаёт 0 вместо NULL.
const storedColumns = `id, tree_id, kind, storage_key, original_name, mime,
    size_bytes, sha256, COALESCE(width, 0), COALESCE(height, 0),
    caption, source_id, uploaded_by, deleted_at`

// storedObject — строка media_object вместе со служебным deleted_at. Наружу
// отдаётся Object: мягко удалённые строки нужны только дедупликации, чтобы
// повторная загрузка того же файла восстанавливала объект, а не падала на
// уникальном индексе (tree_id, sha256).
type storedObject struct {
	Object
	DeletedAt *time.Time
}

// rowQuerier — общий интерфейс пула и транзакции для читающих запросов.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// objectByID читает неудалённый объект. Отсутствие строки — ErrNotFound.
func objectByID(ctx context.Context, q rowQuerier, mediaID uuid.UUID) (storedObject, error) {
	object, err := scanStored(q.QueryRow(ctx, `
SELECT `+storedColumns+`
FROM media_object
WHERE id = $1 AND deleted_at IS NULL`, mediaID))
	if errors.Is(err, pgx.ErrNoRows) {
		return storedObject{}, ErrNotFound
	}
	if err != nil {
		return storedObject{}, fmt.Errorf("media: прочитать объект: %w", err)
	}
	return object, nil
}

// objectBySHA ищет строку по (tree_id, sha256), включая мягко удалённую:
// уникальный индекс не даёт вставить дубликат, поэтому загрузка обязана
// увидеть такую строку и восстановить её.
func objectBySHA(ctx context.Context, q rowQuerier, treeID uuid.UUID, sum string) (storedObject, error) {
	object, err := scanStored(q.QueryRow(ctx, `
SELECT `+storedColumns+`
FROM media_object
WHERE tree_id = $1 AND sha256 = $2`, treeID, sum))
	if errors.Is(err, pgx.ErrNoRows) {
		return storedObject{}, ErrNotFound
	}
	if err != nil {
		return storedObject{}, fmt.Errorf("media: найти объект по SHA-256: %w", err)
	}
	return object, nil
}

// lockObject читает объект и блокирует строку до конца транзакции: правка,
// удаление и привязки одного объекта не перемешиваются между запросами.
func lockObject(ctx context.Context, tx pgx.Tx, mediaID uuid.UUID) (storedObject, error) {
	object, err := scanStored(tx.QueryRow(ctx, `
SELECT `+storedColumns+`
FROM media_object
WHERE id = $1 AND deleted_at IS NULL
FOR UPDATE`, mediaID))
	if errors.Is(err, pgx.ErrNoRows) {
		return storedObject{}, ErrNotFound
	}
	if err != nil {
		return storedObject{}, fmt.Errorf("media: заблокировать объект: %w", err)
	}
	return object, nil
}

// scanStored разбирает строку в порядке storedColumns.
func scanStored(row pgx.Row) (storedObject, error) {
	var object storedObject
	err := row.Scan(&object.ID, &object.TreeID, &object.Kind, &object.StorageKey,
		&object.OriginalName, &object.Mime, &object.SizeBytes, &object.SHA256,
		&object.Width, &object.Height, &object.Caption, &object.SourceID,
		&object.UploadedBy, &object.DeletedAt)
	return object, err
}

// requireSource проверяет, что непустой источник принадлежит этому же дереву
// и не удалён. Внешний ключ схемы гарантирует только существование строки, а
// не её дерево: без проверки медиа могло бы сослаться на чужой источник.
func requireSource(ctx context.Context, q rowQuerier, treeID uuid.UUID, sourceID *uuid.UUID) error {
	if sourceID == nil {
		return nil
	}
	var exists bool
	if err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM source
    WHERE id = $1 AND tree_id = $2 AND deleted_at IS NULL
)`, *sourceID, treeID).Scan(&exists); err != nil {
		return fmt.Errorf("media: проверить источник: %w", err)
	}
	if !exists {
		return fmt.Errorf("%w: источник %s не найден в дереве", ErrValidation, *sourceID)
	}
	return nil
}

// requireTarget проверяет, что цель привязки существует в дереве объекта и не
// удалена. Таблица выбирается по фиксированному набору типов, поэтому имя
// таблицы не может прийти из запроса.
func requireTarget(ctx context.Context, q rowQuerier, treeID uuid.UUID, targetType string, targetID uuid.UUID) error {
	table, ok := targetTables[targetType]
	if !ok {
		return fmt.Errorf("%w: неизвестный тип цели привязки %q", ErrValidation, targetType)
	}
	var exists bool
	if err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM `+table+`
    WHERE id = $1 AND tree_id = $2 AND deleted_at IS NULL
)`, targetID, treeID).Scan(&exists); err != nil {
		return fmt.Errorf("media: проверить цель привязки: %w", err)
	}
	if !exists {
		return fmt.Errorf("%w: цель %s %s не найдена в дереве", ErrValidation, targetType, targetID)
	}
	return nil
}

// isUniqueViolation сообщает, что PostgreSQL отклонил дубликат по уникальному
// индексу (SQLSTATE 23505).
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
