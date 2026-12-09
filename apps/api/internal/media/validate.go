package media

import (
	"fmt"
	"mime"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
)

const (
	// defaultKind — тип медиа, если MIME не даёт более точного ответа.
	defaultKind = "other"
	// defaultLinkRole — роль привязки по умолчанию.
	defaultLinkRole = "other"
	// maxOriginalNameRunes — предел отображаемого имени файла. Схема хранит
	// текст без ограничения, но имя из multipart-заголовка не должно быть
	// произвольной длины.
	maxOriginalNameRunes = 255
)

// Наборы допустимых значений совпадают с CHECK-ограничениями схемы. Регистр
// значим: в базе и API хранится только нижнее написание.
var (
	mediaKinds = map[string]bool{
		"document": true,
		"photo":    true,
		"audio":    true,
		"video":    true,
		"other":    true,
	}
	linkTargetTypes = map[string]bool{
		"person":   true,
		"event":    true,
		"union":    true,
		"source":   true,
		"citation": true,
		"place":    true,
	}
	linkRoles = map[string]bool{
		"portrait":     true,
		"document":     true,
		"illustration": true,
		"other":        true,
	}
)

// targetTables сопоставляет тип цели привязки таблице, где проверяется её
// существование и принадлежность дереву. Имена таблиц — константы этого
// пакета, подстановка пользовательских строк в SQL исключена.
var targetTables = map[string]string{
	"person":   "person",
	"event":    "genealogy_event",
	"union":    "family_union",
	"source":   "source",
	"citation": "citation",
	"place":    "place",
}

// mimeExtensions — расширение файла по определённому MIME-типу. Расширение
// нужно только для читаемого storage_key; данные объекта от него не зависят.
var mimeExtensions = map[string]string{
	"image/jpeg":      ".jpg",
	"image/png":       ".png",
	"image/gif":       ".gif",
	"image/webp":      ".webp",
	"image/bmp":       ".bmp",
	"image/tiff":      ".tiff",
	"image/x-icon":    ".ico",
	"image/avif":      ".avif",
	"application/pdf": ".pdf",
	"audio/mpeg":      ".mp3",
	"audio/wave":      ".wav",
	"audio/wav":       ".wav",
	"audio/ogg":       ".ogg",
	"audio/flac":      ".flac",
	"audio/aiff":      ".aiff",
	"audio/midi":      ".mid",
	"audio/mp4":       ".m4a",
	"audio/webm":      ".weba",
	"video/mp4":       ".mp4",
	"video/webm":      ".webm",
	"video/avi":       ".avi",
	"video/x-msvideo": ".avi",
	"video/mpeg":      ".mpeg",
	"video/quicktime": ".mov",
	"video/ogg":       ".ogv",
}

// normalizeUploadInput обрезает текстовые поля и разбирает имя файла: путь из
// заголовка multipart не должен попадать в отображаемое имя.
func normalizeUploadInput(in UploadInput) UploadInput {
	return UploadInput{
		Kind:         strings.TrimSpace(in.Kind),
		OriginalName: sanitizeOriginalName(in.OriginalName),
		Caption:      strings.TrimSpace(in.Caption),
		SourceID:     in.SourceID,
	}
}

// normalizeUpdateInput обрезает подпись; nil в SourceID означает «очистить».
func normalizeUpdateInput(in UpdateInput) (UpdateInput, error) {
	if in.SourceID != nil && *in.SourceID == uuid.Nil {
		return UpdateInput{}, fmt.Errorf("%w: пустой идентификатор источника", ErrValidation)
	}
	return UpdateInput{
		Caption:  strings.TrimSpace(in.Caption),
		SourceID: in.SourceID,
	}, nil
}

// sanitizeOriginalName оставляет от имени файла только базовое имя, заменяя
// обратные слэши прямыми: заголовок multipart может прийти с путём Windows.
func sanitizeOriginalName(raw string) string {
	name := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	name = path.Base(name)
	switch name {
	case "", ".", "..", "/":
		return ""
	}
	return truncateRunes(name, maxOriginalNameRunes)
}

// truncateRunes обрезает строку по числу символов, а не байт.
func truncateRunes(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}
	return string([]rune(s)[:max])
}

// validateKind проверяет явно заданный тип медиа.
func validateKind(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultKind, nil
	}
	if !mediaKinds[raw] {
		return "", fmt.Errorf("%w: неизвестный тип медиа %q", ErrValidation, raw)
	}
	return raw, nil
}

// resolveKind выбирает тип медиа: явно заданный клиентом или выведенный из
// MIME. Явный тип обязан входить в набор схемы, но не обязан совпадать с MIME:
// один и тот же PDF может быть документом или иллюстрацией.
func resolveKind(raw, mimeType string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return kindForMime(mimeType), nil
	}
	return validateKind(raw)
}

// kindForMime выводит тип медиа из определённого MIME.
func kindForMime(mimeType string) string {
	switch {
	case strings.HasPrefix(mimeType, "image/"):
		return "photo"
	case strings.HasPrefix(mimeType, "audio/"):
		return "audio"
	case strings.HasPrefix(mimeType, "video/"):
		return "video"
	case mimeType == "application/pdf":
		return "document"
	default:
		return defaultKind
	}
}

// detectMime определяет MIME по первым байтам файла, а не по расширению или
// заголовку клиента. Разрешены image/*, application/pdf, audio/* и video/* —
// всё остальное считается неподдерживаемым и отклоняется как ErrValidation.
func detectMime(head []byte) (string, error) {
	raw := http.DetectContentType(head)
	mediaType, _, err := mime.ParseMediaType(raw)
	if err != nil {
		mediaType = strings.TrimSpace(strings.SplitN(raw, ";", 2)[0])
	}
	if !allowedMime(mediaType) {
		return "", fmt.Errorf("%w: тип файла %q не поддерживается", ErrValidation, mediaType)
	}
	return mediaType, nil
}

// allowedMime сообщает, что MIME входит в разрешённые семейства EP-007.
func allowedMime(mediaType string) bool {
	switch {
	case strings.HasPrefix(mediaType, "image/"):
		return true
	case strings.HasPrefix(mediaType, "audio/"):
		return true
	case strings.HasPrefix(mediaType, "video/"):
		return true
	case mediaType == "application/pdf":
		return true
	default:
		return false
	}
}

// extensionFor возвращает расширение для storage_key. Для неизвестного
// подтипа разрешённого семейства берётся безопасный суффикс из MIME.
func extensionFor(mimeType string) string {
	if ext, ok := mimeExtensions[mimeType]; ok {
		return ext
	}
	slash := strings.IndexByte(mimeType, '/')
	if slash < 0 {
		return ""
	}
	subtype := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r == '+' || r == '-' || r == '.':
			return r
		default:
			return -1
		}
	}, strings.ToLower(mimeType[slash+1:]))
	if subtype == "" {
		return ""
	}
	return "." + subtype
}

// storageKey строит относительный ключ объекта:
// "<treeID>/<sha256[0:2]>/<sha256><ext>". Две первые шестнадцатеричные цифры
// суммы дают равномерные подкаталоги и не дают одному дереву держать все файлы
// в одном каталоге.
func storageKey(treeID uuid.UUID, sum, ext string) string {
	return treeID.String() + "/" + sum[:2] + "/" + sum + ext
}

// validateLinkInput проверяет цель и роль привязки, подставляя роль по
// умолчанию. Position не может быть отрицательной.
func validateLinkInput(in LinkInput) (LinkInput, error) {
	targetType := strings.TrimSpace(in.TargetType)
	if !linkTargetTypes[targetType] {
		return LinkInput{}, fmt.Errorf("%w: неизвестный тип цели привязки %q", ErrValidation, targetType)
	}
	if in.TargetID == uuid.Nil {
		return LinkInput{}, fmt.Errorf("%w: пустой идентификатор цели привязки", ErrValidation)
	}
	role := strings.TrimSpace(in.Role)
	if role == "" {
		role = defaultLinkRole
	}
	if !linkRoles[role] {
		return LinkInput{}, fmt.Errorf("%w: неизвестная роль привязки %q", ErrValidation, role)
	}
	if in.Position < 0 {
		return LinkInput{}, fmt.Errorf("%w: позиция привязки не может быть отрицательной", ErrValidation)
	}
	return LinkInput{TargetType: targetType, TargetID: in.TargetID, Role: role, Position: in.Position}, nil
}

// validateLinkKey проверяет параметры удаления привязки — те же значения, что
// и при создании, но без позиции.
func validateLinkKey(targetType, role string, targetID uuid.UUID) (string, string, error) {
	targetType = strings.TrimSpace(targetType)
	if !linkTargetTypes[targetType] {
		return "", "", fmt.Errorf("%w: неизвестный тип цели привязки %q", ErrValidation, targetType)
	}
	if targetID == uuid.Nil {
		return "", "", fmt.Errorf("%w: пустой идентификатор цели привязки", ErrValidation)
	}
	role = strings.TrimSpace(role)
	if role == "" {
		role = defaultLinkRole
	}
	if !linkRoles[role] {
		return "", "", fmt.Errorf("%w: неизвестная роль привязки %q", ErrValidation, role)
	}
	return targetType, role, nil
}

// normalizeSourceID проверяет необязательный идентификатор источника. nil —
// источника нет, нулевой UUID — ошибка ввода.
func normalizeSourceID(id *uuid.UUID) error {
	if id != nil && *id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор источника", ErrValidation)
	}
	return nil
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}
