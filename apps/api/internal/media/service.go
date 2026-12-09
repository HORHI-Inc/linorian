package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// objectRecord — представление медиаобъекта в журнале изменений. Отдельный тип
// нужен, чтобы JSON истории был стабильным и не зависел от имён полей модели.
type objectRecord struct {
	ID           uuid.UUID  `json:"id"`
	TreeID       uuid.UUID  `json:"treeId"`
	Kind         string     `json:"kind"`
	StorageKey   string     `json:"storageKey"`
	OriginalName string     `json:"originalName"`
	Mime         string     `json:"mime"`
	SizeBytes    int64      `json:"sizeBytes"`
	SHA256       string     `json:"sha256"`
	Width        int        `json:"width"`
	Height       int        `json:"height"`
	Caption      string     `json:"caption"`
	SourceID     *uuid.UUID `json:"sourceId"`
	UploadedBy   *uuid.UUID `json:"uploadedBy"`
}

// linkRecord — представление привязки в журнале изменений. EntityID записи —
// идентификатор медиаобъекта: у привязки нет собственного id.
type linkRecord struct {
	MediaID    uuid.UUID `json:"mediaId"`
	TargetType string    `json:"targetType"`
	TargetID   uuid.UUID `json:"targetId"`
	Role       string    `json:"role"`
	Position   int       `json:"position"`
}

// Upload принимает файл, считает SHA-256 и MIME по содержимому и сохраняет
// оригинал в Storage Adapter. Возвращаемый bool — true, если объект создан;
// false означает дедупликацию: в дереве уже есть объект с той же суммой, и
// возвращён он, а второй файл не пишется.
//
// Поток ограничен MaxUploadBytes: io.LimitReader читает на байт больше лимита,
// поэтому превышение распознаётся как ErrTooLarge, а не как обрезанный файл.
// Полностью прочитанный файл сначала попадает во временный файл, и только
// потом — в хранилище: ключ зависит от SHA-256, который известен лишь после
// конца потока.
func (s *Service) Upload(ctx context.Context, actorID, treeID uuid.UUID, in UploadInput, r io.Reader) (Object, bool, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Object{}, false, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Object{}, false, err
	}
	if r == nil {
		return Object{}, false, fmt.Errorf("%w: пустой поток файла", ErrValidation)
	}
	if strings.TrimSpace(in.Kind) != "" {
		if _, err := validateKind(in.Kind); err != nil {
			return Object{}, false, err
		}
	}
	if err := normalizeSourceID(in.SourceID); err != nil {
		return Object{}, false, err
	}
	input := normalizeUploadInput(in)

	if err := s.requireTree(ctx, actorID, treeID, authz.ActionMediaCreate); err != nil {
		return Object{}, false, err
	}
	if err := requireSource(ctx, s.pool, treeID, input.SourceID); err != nil {
		return Object{}, false, err
	}

	// Файл читается один раз: во временный файл и в хеш одновременно.
	spool, err := os.CreateTemp("", "linorian-media-*")
	if err != nil {
		return Object{}, false, fmt.Errorf("media: создать временный файл: %w", err)
	}
	spoolName := spool.Name()
	defer func() {
		_ = spool.Close()
		_ = os.Remove(spoolName)
	}()

	hasher := sha256.New()
	written, err := io.Copy(io.MultiWriter(spool, hasher), io.LimitReader(r, MaxUploadBytes+1))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return Object{}, false, fmt.Errorf("%w: %v", ErrTooLarge, maxErr)
		}
		return Object{}, false, fmt.Errorf("media: прочитать файл: %w", err)
	}
	switch {
	case written > MaxUploadBytes:
		return Object{}, false, fmt.Errorf("%w: %d байт при лимите %d", ErrTooLarge, written, MaxUploadBytes)
	case written == 0:
		return Object{}, false, fmt.Errorf("%w: пустой файл", ErrValidation)
	}

	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		return Object{}, false, fmt.Errorf("media: перечитать временный файл: %w", err)
	}
	head := make([]byte, 512)
	headLen, err := io.ReadFull(spool, head)
	if err != nil && !errors.Is(err, io.EOF) && !errors.Is(err, io.ErrUnexpectedEOF) {
		return Object{}, false, fmt.Errorf("media: определить MIME: %w", err)
	}
	mimeType, err := detectMime(head[:headLen])
	if err != nil {
		return Object{}, false, err
	}
	kind, err := resolveKind(input.Kind, mimeType)
	if err != nil {
		return Object{}, false, err
	}

	sum := hex.EncodeToString(hasher.Sum(nil))
	key := storageKey(treeID, sum, extensionFor(mimeType))

	existing, findErr := objectBySHA(ctx, s.pool, treeID, sum)
	switch {
	case findErr == nil && existing.DeletedAt == nil:
		// Оригинал уже есть: второй файл в хранилище не пишем.
		return existing.Object, false, nil
	case findErr != nil && !errors.Is(findErr, ErrNotFound):
		return Object{}, false, findErr
	}

	if _, err := spool.Seek(0, io.SeekStart); err != nil {
		return Object{}, false, fmt.Errorf("media: перечитать временный файл: %w", err)
	}
	if s.store == nil {
		return Object{}, false, errors.New("media: хранилище не подключено")
	}
	if err := s.store.Put(ctx, key, spool); err != nil {
		return Object{}, false, fmt.Errorf("media: сохранить файл: %w", err)
	}

	actor := actorID
	object := Object{
		TreeID:       treeID,
		Kind:         kind,
		StorageKey:   key,
		OriginalName: input.OriginalName,
		Mime:         mimeType,
		SizeBytes:    written,
		SHA256:       sum,
		Caption:      input.Caption,
		SourceID:     input.SourceID,
		UploadedBy:   &actor,
	}

	if findErr == nil && existing.DeletedAt != nil {
		restored, restoreErr := s.restore(ctx, actorID, existing, object)
		if restoreErr == nil {
			return restored, false, nil
		}
		if !errors.Is(restoreErr, ErrNotFound) {
			return Object{}, false, restoreErr
		}
		// Строку восстановил кто-то другой; дальше сработает обычная
		// вставка и конфликт уникальности.
	}

	created, err := s.createObject(ctx, actorID, object)
	if errors.Is(err, ErrConflict) {
		duplicate, dupErr := objectBySHA(ctx, s.pool, treeID, sum)
		if dupErr == nil && duplicate.DeletedAt == nil {
			return duplicate.Object, false, nil
		}
		if dupErr == nil && duplicate.DeletedAt != nil {
			// Строку успели мягко удалить между проверкой и вставкой:
			// восстанавливаем её тем же путём, что и обычную повторную загрузку.
			if restored, restoreErr := s.restore(ctx, actorID, duplicate, object); restoreErr == nil {
				return restored, false, nil
			}
		}
		return Object{}, false, err
	}
	if err != nil {
		return Object{}, false, err
	}
	return created, true, nil
}

// createObject вставляет строку медиаобъекта и пишет историю в одной
// транзакции. Конфликт уникальности (tree_id, sha256) возвращается как
// ErrConflict: его обрабатывает Upload, повторно читая существующий объект.
func (s *Service) createObject(ctx context.Context, actorID uuid.UUID, object Object) (Object, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Object{}, fmt.Errorf("media: начать транзакцию загрузки: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	created, err := scanStored(tx.QueryRow(ctx, `
INSERT INTO media_object (tree_id, kind, storage_key, original_name, mime,
                          size_bytes, sha256, caption, source_id, uploaded_by)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING `+storedColumns,
		object.TreeID, object.Kind, object.StorageKey, object.OriginalName,
		object.Mime, object.SizeBytes, object.SHA256, object.Caption,
		object.SourceID, object.UploadedBy))
	switch {
	case isUniqueViolation(err):
		return Object{}, ErrConflict
	case isForeignKeyViolation(err):
		return Object{}, fmt.Errorf("%w: дерево или источник не найдены", ErrValidation)
	case err != nil:
		return Object{}, fmt.Errorf("media: создать объект: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     created.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeObject,
		EntityID:   created.ID,
		Action:     revision.ActionCreate,
		After:      objectToRecord(created.Object),
	}); err != nil {
		return Object{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Object{}, fmt.Errorf("media: зафиксировать загрузку: %w", err)
	}
	return created.Object, nil
}

// restore возвращает мягко удалённый объект с той же SHA-256 в дерево: файл
// при загрузке уже записан, остаётся обновить описание. ErrNotFound означает,
// что строку восстановил кто-то другой; Upload в этом случае идёт обычным
// путём.
func (s *Service) restore(ctx context.Context, actorID uuid.UUID, existing storedObject, object Object) (Object, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Object{}, fmt.Errorf("media: начать транзакцию восстановления: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	restored, err := scanStored(tx.QueryRow(ctx, `
UPDATE media_object
SET deleted_at = NULL, kind = $2, storage_key = $3, original_name = $4,
    mime = $5, size_bytes = $6, caption = $7, source_id = $8,
    uploaded_by = $9, updated_at = now()
WHERE id = $1 AND deleted_at IS NOT NULL
RETURNING `+storedColumns,
		existing.ID, object.Kind, object.StorageKey, object.OriginalName,
		object.Mime, object.SizeBytes, object.Caption, object.SourceID,
		object.UploadedBy))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Object{}, ErrNotFound
	case isUniqueViolation(err):
		return Object{}, ErrConflict
	case isForeignKeyViolation(err):
		return Object{}, fmt.Errorf("%w: источник не найден", ErrValidation)
	case err != nil:
		return Object{}, fmt.Errorf("media: восстановить объект: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     restored.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeObject,
		EntityID:   restored.ID,
		Action:     revision.ActionUpdate,
		Before:     objectToRecord(existing.Object),
		After:      objectToRecord(restored.Object),
	}); err != nil {
		return Object{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Object{}, fmt.Errorf("media: зафиксировать восстановление: %w", err)
	}
	return restored.Object, nil
}

// Get возвращает описание объекта. Доступно любой роли дерева; для чужого
// дерева и мягко удалённого объекта — ErrNotFound.
func (s *Service) Get(ctx context.Context, userID, mediaID uuid.UUID) (Object, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Object{}, err
	}
	if err := validateID("медиаобъекта", mediaID); err != nil {
		return Object{}, err
	}

	object, err := objectByID(ctx, s.pool, mediaID)
	if err != nil {
		return Object{}, err
	}
	if err := s.requireTree(ctx, userID, object.TreeID, authz.ActionMediaRead); err != nil {
		return Object{}, err
	}
	return object.Object, nil
}

// List возвращает неудалённые объекты дерева, свежие первыми. Пустой kind
// означает «все типы»; неизвестный тип — ErrValidation. Для чужого дерева —
// ErrNotFound.
func (s *Service) List(ctx context.Context, userID, treeID uuid.UUID, kind string) ([]Object, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	kind = strings.TrimSpace(kind)
	if kind != "" {
		if _, err := validateKind(kind); err != nil {
			return nil, err
		}
	}
	if err := s.requireTree(ctx, userID, treeID, authz.ActionMediaRead); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
SELECT `+storedColumns+`
FROM media_object
WHERE tree_id = $1 AND deleted_at IS NULL AND ($2 = '' OR kind = $2)
ORDER BY created_at DESC, id`, treeID, kind)
	if err != nil {
		return nil, fmt.Errorf("media: список объектов: %w", err)
	}
	defer rows.Close()

	objects := make([]Object, 0)
	for rows.Next() {
		object, err := scanStored(rows)
		if err != nil {
			return nil, fmt.Errorf("media: прочитать объект: %w", err)
		}
		objects = append(objects, object.Object)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("media: список объектов: %w", err)
	}
	return objects, nil
}

// Update заменяет подпись и привязку к источнику. nil в SourceID очищает
// источник, непустой обязан принадлежать дереву объекта. Доступно tree_admin,
// editor и researcher.
func (s *Service) Update(ctx context.Context, actorID, mediaID uuid.UUID, in UpdateInput) (Object, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Object{}, err
	}
	if err := validateID("медиаобъекта", mediaID); err != nil {
		return Object{}, err
	}
	input, err := normalizeUpdateInput(in)
	if err != nil {
		return Object{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Object{}, fmt.Errorf("media: начать транзакцию правки: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockObject(ctx, tx, mediaID)
	if err != nil {
		return Object{}, err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionMediaUpdate); err != nil {
		return Object{}, err
	}
	if err := requireSource(ctx, tx, current.TreeID, input.SourceID); err != nil {
		return Object{}, err
	}

	updated, err := scanStored(tx.QueryRow(ctx, `
UPDATE media_object
SET caption = $2, source_id = $3, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+storedColumns, mediaID, input.Caption, input.SourceID))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Object{}, ErrNotFound
	case isForeignKeyViolation(err):
		return Object{}, fmt.Errorf("%w: источник не найден", ErrValidation)
	case err != nil:
		return Object{}, fmt.Errorf("media: обновить объект: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     updated.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeObject,
		EntityID:   updated.ID,
		Action:     revision.ActionUpdate,
		Before:     objectToRecord(current.Object),
		After:      objectToRecord(updated.Object),
	}); err != nil {
		return Object{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Object{}, fmt.Errorf("media: зафиксировать правку: %w", err)
	}
	return updated.Object, nil
}

// Delete мягко удаляет объект: строка остаётся в базе и истории, из API
// исчезает. Файл в хранилище не удаляется сразу — его убирает обслуживание
// хранилища после того, как мягко удалённые объекты перестанут быть нужны.
// Удаление доступно только tree_admin и editor.
func (s *Service) Delete(ctx context.Context, actorID, mediaID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("медиаобъекта", mediaID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("media: начать транзакцию удаления: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := lockObject(ctx, tx, mediaID)
	if err != nil {
		return err
	}
	if err := s.requireTree(ctx, actorID, current.TreeID, authz.ActionMediaDelete); err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `
UPDATE media_object
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND deleted_at IS NULL`, mediaID)
	if err != nil {
		return fmt.Errorf("media: удалить объект: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypeObject,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     objectToRecord(current.Object),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("media: зафиксировать удаление: %w", err)
	}
	return nil
}

// Content открывает оригинал файла для чтения. Доступно любой роли дерева;
// для чужого дерева и удалённого объекта — ErrNotFound. Вызывающий обязан
// закрыть возвращённый поток.
func (s *Service) Content(ctx context.Context, userID, mediaID uuid.UUID) (io.ReadCloser, Object, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, Object{}, err
	}
	if err := validateID("медиаобъекта", mediaID); err != nil {
		return nil, Object{}, err
	}

	object, err := objectByID(ctx, s.pool, mediaID)
	if err != nil {
		return nil, Object{}, err
	}
	if err := s.requireTree(ctx, userID, object.TreeID, authz.ActionMediaRead); err != nil {
		return nil, Object{}, err
	}
	if s.store == nil {
		return nil, Object{}, errors.New("media: хранилище не подключено")
	}
	reader, err := s.store.Open(ctx, object.StorageKey)
	if err != nil {
		return nil, Object{}, fmt.Errorf("media: открыть оригинал %q: %w", object.StorageKey, err)
	}
	return reader, object.Object, nil
}

// requireTree проверяет роль пользователя в дереве и право на действие.
// Ошибка RoleOf означает отсутствие доступа, а не сбой: наружу отдаём
// ErrNotFound, чтобы чужое дерево было неотличимо от несуществующего.
func (s *Service) requireTree(ctx context.Context, userID, treeID uuid.UUID, action authz.Action) error {
	if s.roles == nil {
		return errors.New("media: проверка прав не подключена")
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
		return fmt.Errorf("media: записать историю: %w", err)
	}
	return nil
}

// objectToRecord переводит объект в представление истории.
func objectToRecord(object Object) objectRecord {
	return objectRecord{
		ID:           object.ID,
		TreeID:       object.TreeID,
		Kind:         object.Kind,
		StorageKey:   object.StorageKey,
		OriginalName: object.OriginalName,
		Mime:         object.Mime,
		SizeBytes:    object.SizeBytes,
		SHA256:       object.SHA256,
		Width:        object.Width,
		Height:       object.Height,
		Caption:      object.Caption,
		SourceID:     object.SourceID,
		UploadedBy:   object.UploadedBy,
	}
}

// linkToRecord переводит привязку в представление истории.
func linkToRecord(link Link) linkRecord {
	return linkRecord{
		MediaID:    link.MediaID,
		TargetType: link.TargetType,
		TargetID:   link.TargetID,
		Role:       link.Role,
		Position:   link.Position,
	}
}
