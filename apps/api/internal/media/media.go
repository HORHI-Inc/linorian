// Package media — медиаобъекты LINORIAN: документы, фотографии, аудио и видео,
// их оригиналы в хранилище и привязки к сущностям дерева.
//
// Медиаобъект (media_object) описывает файл: тип, оригинальное имя, MIME,
// размер, SHA-256 и место в Storage Adapter. Сам файл лежит за интерфейсом
// storage.Storage: в MVP — локальный том, позже — S3-совместимое хранилище.
// SHA-256 считается по потоку при загрузке и вместе с tree_id служит ключом
// дедупликации: повторная загрузка того же файла в то же дерево возвращает
// существующий объект (bool=false) и не создаёт второй оригинал.
//
// Оригинал неизменяем. Мягкое удаление скрывает объект из API и истории
// показывается как delete, но файл не удаляется сразу: его убирает отдельная
// задача обслуживания хранилища. Производные файлы (миниатюры, реставрация)
// должны быть отдельными объектами со своим storage_key, а не заменой
// оригинала.
//
// Доступ: чтение — authz.ActionMediaRead (любая роль дерева), загрузка и
// правка — ActionMediaCreate/Update (tree_admin, editor, researcher),
// удаление — ActionMediaDelete (tree_admin и editor). Роль приходит через
// RoleLookup; ошибка RoleOf означает недоступное дерево и превращается в
// ErrNotFound, чтобы чужое дерево было неотличимо от несуществующего.
//
// Каждое изменение пишет строку в revision в той же транзакции, что и само
// изменение. Типы сущностей истории: media_object и media_link; у привязки
// нет собственного id (ключ составной), поэтому EntityID — идентификатор
// медиаобъекта, как у участника союза в пакете family.
package media

import (
	"context"
	"errors"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/storage"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// MaxUploadMB — предельный размер одного файла в мегабайтах. Лимит
	// зафиксирован решением владельца EP-007: файлы до 50 МБ.
	MaxUploadMB = 50
	// MaxUploadBytes — тот же лимит в байтах: его применяет io.LimitReader,
	// поэтому сервис никогда не держит в памяти больше лимита плюс один байт.
	MaxUploadBytes int64 = MaxUploadMB << 20

	// Типы сущностей в журнале изменений revision.entity_type.
	EntityTypeObject = "media_object"
	EntityTypeLink   = "media_link"
)

// Ошибки доменного слоя. HTTP-слой переводит их в статусы, не раскрывая
// существование чужих деревьев и объектов.
var (
	// ErrNotFound — объект не найден, мягко удалён или недоступен
	// пользователю. Чужое дерево выглядит так же, как несуществующее.
	ErrNotFound = errors.New("media: не найдено")
	// ErrForbidden — пользователь видит дерево, но действие ему не разрешено.
	ErrForbidden = errors.New("media: действие запрещено")
	// ErrValidation — некорректные данные: пустые идентификаторы, неизвестный
	// тип, неподдерживаемый MIME, пустой файл, цель привязки из другого дерева.
	ErrValidation = errors.New("media: некорректные данные")
	// ErrTooLarge — файл больше MaxUploadBytes.
	ErrTooLarge = errors.New("media: файл больше допустимого размера")
	// ErrConflict — привязка уже существует.
	ErrConflict = errors.New("media: конфликт данных")
)

// Object — медиаобъект дерева. Оригинал файла неизменяем; Width и Height
// относятся к изображению или видео и равны 0, если неприменимы или неизвестны.
type Object struct {
	ID           uuid.UUID
	TreeID       uuid.UUID
	Kind         string
	StorageKey   string
	OriginalName string
	Mime         string
	SizeBytes    int64
	SHA256       string
	Width        int
	Height       int
	Caption      string
	SourceID     *uuid.UUID
	UploadedBy   *uuid.UUID
}

// Link — привязка медиаобъекта к сущности дерева. TargetType полиморфен:
// person, event, union, source, citation или place; Role — portrait, document,
// illustration или other. Position задаёт порядок вывода.
type Link struct {
	MediaID    uuid.UUID
	TargetType string
	TargetID   uuid.UUID
	Role       string
	Position   int
}

// UploadInput — необязательные поля загрузки. Kind можно не указывать: он
// выводится из определённого по содержимому MIME (photo для image/*, document
// для PDF, audio и video для соответствующих семейств). Mime не принимается от
// клиента: тип определяется по первым байтам файла. Caption и SourceID
// сохраняются в объекте; источник обязан принадлежать тому же дереву.
type UploadInput struct {
	Kind         string
	OriginalName string
	Caption      string
	SourceID     *uuid.UUID
}

// UpdateInput — изменяемые поля объекта. Caption заменяется целиком; nil в
// SourceID очищает привязку к источнику.
type UpdateInput struct {
	Caption  string
	SourceID *uuid.UUID
}

// LinkInput — привязка медиа к цели. Пустые TargetType и Role означают
// «неизвестно» и отклоняются: у привязки должен быть осмысленный тип; роль по
// умолчанию — other.
type LinkInput struct {
	TargetType string
	TargetID   uuid.UUID
	Role       string
	Position   int
}

// RoleLookup — проверка роли пользователя в дереве. Интерфейс реализует
// пакет trees; media не обращается к его таблицам напрямую.
//
// Любая ошибка RoleOf трактуется как отсутствие доступа: сервис не отличает
// чужое дерево от несуществующего и не раскрывает их существование наружу.
type RoleLookup interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// Service — доменные операции над медиаобъектами и их привязками. pool может
// быть nil только в юнит-тестах валидации, которые обязаны отклонить вход до
// первого запроса к базе; store — обязателен для загрузки и чтения содержимого.
type Service struct {
	pool    *pgxpool.Pool
	roles   RoleLookup
	store   storage.Storage
	history revision.Recorder
}

// NewService создаёт сервис поверх пула PostgreSQL, проверки ролей, хранилища
// и журнала изменений. history может быть nil: тогда история не пишется (режим
// юнит-тестов без журнала). В рабочем контуре передаются trees.Service,
// storage.FromEnv (MEDIA_ROOT, по умолчанию ./media) и revision.New(pool).
func NewService(pool *pgxpool.Pool, roles RoleLookup, store storage.Storage, history revision.Recorder) *Service {
	return &Service{pool: pool, roles: roles, store: store, history: history}
}
