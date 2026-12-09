package media

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

const (
	// multipartMemory — сколько тела multipart держать в памяти; остальное
	// уходит во временные файлы. Сам лимит файла проверяет сервис.
	multipartMemory = 8 << 20
	// multipartOverhead — запас на границы частей и поля формы сверх лимита
	// файла, чтобы ровно 50 МБ проходили, а произвольно большое тело
	// отсекалось до чтения всего запроса.
	multipartOverhead int64 = 1 << 20
)

// ServiceAPI — операции сервиса медиа, нужные HTTP-слою. Интерфейс позволяет
// подменять сервис в тестах обработчика.
type ServiceAPI interface {
	Upload(ctx context.Context, actorID, treeID uuid.UUID, in UploadInput, r io.Reader) (Object, bool, error)
	Get(ctx context.Context, userID, mediaID uuid.UUID) (Object, error)
	List(ctx context.Context, userID, treeID uuid.UUID, kind string) ([]Object, error)
	Update(ctx context.Context, actorID, mediaID uuid.UUID, in UpdateInput) (Object, error)
	Delete(ctx context.Context, actorID, mediaID uuid.UUID) error
	Link(ctx context.Context, actorID, mediaID uuid.UUID, in LinkInput) (Link, error)
	Unlink(ctx context.Context, actorID, mediaID uuid.UUID, targetType string, targetID uuid.UUID, role string) error
	Content(ctx context.Context, userID, mediaID uuid.UUID) (io.ReadCloser, Object, error)
}

// проверка на этапе компиляции: сервис реализует интерфейс обработчика.
var _ ServiceAPI = (*Service)(nil)

// Handler — HTTP-обработчики медиаобъектов и их привязок.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса медиа.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// objectJSON — представление медиаобъекта в ответах API. storageKey наружу не
// отдаётся: клиенту не нужно знать путь в хранилище, оригинал доступен через
// /media/{id}/content.
type objectJSON struct {
	ID           uuid.UUID  `json:"id"`
	TreeID       uuid.UUID  `json:"treeId"`
	Kind         string     `json:"kind"`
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

// linkJSON — представление привязки в ответах API.
type linkJSON struct {
	MediaID    uuid.UUID `json:"mediaId"`
	TargetType string    `json:"targetType"`
	TargetID   uuid.UUID `json:"targetId"`
	Role       string    `json:"role"`
	Position   int       `json:"position"`
}

type objectListJSON struct {
	Media []objectJSON `json:"media"`
}

// linkRequest — тело POST /media/{mediaId}/links.
type linkRequest struct {
	TargetType string    `json:"targetType"`
	TargetID   uuid.UUID `json:"targetId"`
	Role       string    `json:"role"`
	Position   int       `json:"position"`
}

// Register вешает маршруты медиа на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
// Пользователь берётся из authz.WithUserID, установленного middleware сессии.
//
// PATCH /media/{mediaId} намеренно не заведён: контракт EP-007 §5 описывает
// только GET и DELETE отдельного объекта; Update сервиса используется
// внутренними сценариями (привязка источника, подпись при загрузке).
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees/{treeId}/media", h.List)
	mux.HandleFunc("POST "+base+"/trees/{treeId}/media", h.Upload)
	mux.HandleFunc("GET "+base+"/media/{mediaId}", h.Get)
	mux.HandleFunc("DELETE "+base+"/media/{mediaId}", h.Delete)
	mux.HandleFunc("GET "+base+"/media/{mediaId}/content", h.Content)
	mux.HandleFunc("POST "+base+"/media/{mediaId}/links", h.Link)
	mux.HandleFunc("DELETE "+base+"/media/{mediaId}/links", h.Unlink)
}

// List обрабатывает GET /trees/{treeId}/media?kind=.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	objects, err := h.Service.List(r.Context(), userID, treeID, r.URL.Query().Get("kind"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := objectListJSON{Media: make([]objectJSON, 0, len(objects))}
	for _, object := range objects {
		body.Media = append(body.Media, toObjectJSON(object))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// Upload обрабатывает POST /trees/{treeId}/media. Тело — multipart/form-data с
// обязательным полем file; необязательные поля kind, caption и sourceId.
// Повторная загрузка того же файла в дерево возвращает 200 и существующий
// объект вместо 201.
func (h *Handler) Upload(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, MaxUploadBytes+multipartOverhead)
	if err := r.ParseMultipartForm(multipartMemory); err != nil {
		var maxErr *http.MaxBytesError
		switch {
		case errors.As(err, &maxErr), errors.Is(err, multipart.ErrMessageTooLarge):
			writeTooLarge(w)
		default:
			httpx.WriteError(w, http.StatusBadRequest, "validation_error",
				"тело запроса должно быть multipart/form-data с полем file")
		}
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	file, header, err := r.FormFile("file")
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "поле file обязательно")
		return
	}
	defer func() { _ = file.Close() }()

	in := UploadInput{
		Kind:         r.FormValue("kind"),
		OriginalName: header.Filename,
		Caption:      r.FormValue("caption"),
	}
	if raw := strings.TrimSpace(r.FormValue("sourceId")); raw != "" {
		sourceID, err := uuid.Parse(raw)
		if err != nil || sourceID == uuid.Nil {
			httpx.WriteError(w, http.StatusBadRequest, "validation_error", "некорректный sourceId")
			return
		}
		in.SourceID = &sourceID
	}

	object, created, err := h.Service.Upload(r.Context(), userID, treeID, in, file)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	status := http.StatusOK
	if created {
		status = http.StatusCreated
	}
	httpx.WriteJSON(w, status, toObjectJSON(object))
}

// Get обрабатывает GET /media/{mediaId}.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	mediaID, ok := pathUUID(w, r, "mediaId")
	if !ok {
		return
	}

	object, err := h.Service.Get(r.Context(), userID, mediaID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toObjectJSON(object))
}

// Delete обрабатывает DELETE /media/{mediaId}: мягкое удаление, файл остаётся
// в хранилище до обслуживания.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	mediaID, ok := pathUUID(w, r, "mediaId")
	if !ok {
		return
	}

	if err := h.Service.Delete(r.Context(), userID, mediaID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Content обрабатывает GET /media/{mediaId}/content: отдаёт оригинал с
// Content-Type по сохранённому MIME, inline-размещением, ETag по SHA-256 и
// приватным кэшированием.
func (h *Handler) Content(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	mediaID, ok := pathUUID(w, r, "mediaId")
	if !ok {
		return
	}

	reader, object, err := h.Service.Content(r.Context(), userID, mediaID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	defer func() { _ = reader.Close() }()

	contentType := object.Mime
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	etag := `"` + object.SHA256 + `"`
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", contentDisposition(object.OriginalName))
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private")
	w.Header().Set("X-Content-Type-Options", "nosniff")

	if matchesETag(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Length", strconv.FormatInt(object.SizeBytes, 10))
	w.WriteHeader(http.StatusOK)
	_, _ = io.Copy(w, reader)
}

// Link обрабатывает POST /media/{mediaId}/links.
func (h *Handler) Link(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	mediaID, ok := pathUUID(w, r, "mediaId")
	if !ok {
		return
	}
	var req linkRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	link, err := h.Service.Link(r.Context(), userID, mediaID, LinkInput{
		TargetType: req.TargetType,
		TargetID:   req.TargetID,
		Role:       req.Role,
		Position:   req.Position,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toLinkJSON(link))
}

// Unlink обрабатывает DELETE /media/{mediaId}/links. Параметры цели передаются
// в query: targetType, targetId и необязательный role (по умолчанию other).
func (h *Handler) Unlink(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	mediaID, ok := pathUUID(w, r, "mediaId")
	if !ok {
		return
	}

	query := r.URL.Query()
	targetID, err := uuid.Parse(strings.TrimSpace(query.Get("targetId")))
	if err != nil || targetID == uuid.Nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "некорректный targetId")
		return
	}
	if err := h.Service.Unlink(r.Context(), userID, mediaID,
		query.Get("targetType"), targetID, query.Get("role")); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// authUser достаёт пользователя из контекста или отвечает 401.
func authUser(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	userID, ok := authz.UserIDFrom(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, "unauthorized", "требуется аутентификация")
		return uuid.Nil, false
	}
	return userID, true
}

// pathUUID разбирает UUID из переменной пути или отвечает 400.
func pathUUID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	raw := strings.TrimSpace(r.PathValue(name))
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "некорректный идентификатор в пути")
		return uuid.Nil, false
	}
	return id, true
}

// decodeJSON читает ровно один JSON-объект из тела запроса.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "тело запроса должно быть JSON-объектом")
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "в теле запроса лишние данные")
		return false
	}
	return true
}

// writeTooLarge отвечает 413 единым кодом контракта: request_too_large.
func writeTooLarge(w http.ResponseWriter) {
	httpx.WriteError(w, http.StatusRequestEntityTooLarge, "request_too_large",
		fmt.Sprintf("файл больше %d МБ", MaxUploadMB))
}

// writeServiceError переводит доменные ошибки в единый формат ошибок API.
func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrTooLarge):
		writeTooLarge(w)
	case errors.Is(err, ErrValidation):
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "проверьте параметры запроса")
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "данные не найдены")
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "недостаточно прав")
	case errors.Is(err, ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "conflict", "такая запись уже существует")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
	}
}

// contentDisposition строит inline-заголовок с именем файла. mime.FormatMediaType
// сам выбирает RFC 2231 для не-ASCII имён; пустое имя даёт просто inline.
func contentDisposition(name string) string {
	if strings.TrimSpace(name) == "" {
		return "inline"
	}
	if value := mime.FormatMediaType("inline", map[string]string{"filename": name}); value != "" {
		return value
	}
	return "inline"
}

// matchesETag сравнивает If-None-Match с ETag, поддерживая список значений,
// слабые теги и звёздочку.
func matchesETag(header, etag string) bool {
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		part = strings.TrimPrefix(part, "W/")
		if part == "*" || part == etag {
			return true
		}
	}
	return false
}

// toObjectJSON переводит доменный объект в представление API.
func toObjectJSON(object Object) objectJSON {
	return objectJSON{
		ID:           object.ID,
		TreeID:       object.TreeID,
		Kind:         object.Kind,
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

// toLinkJSON переводит привязку в представление API.
func toLinkJSON(link Link) linkJSON {
	return linkJSON{
		MediaID:    link.MediaID,
		TargetType: link.TargetType,
		TargetID:   link.TargetID,
		Role:       link.Role,
		Position:   link.Position,
	}
}
