package export

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/treeview"
	"github.com/google/uuid"
)

// ServiceAPI — операции сервиса, нужные HTTP-слою. Интерфейс позволяет
// подменять сервис в тестах обработчика без базы.
type ServiceAPI interface {
	Build(ctx context.Context, userID, treeID, centerID uuid.UUID, up, down int) (Scene, error)
}

// Сервис обязан реализовывать контракт HTTP-слоя.
var _ ServiceAPI = (*Service)(nil)

// Handler — HTTP-обработчики экспорта сцены дерева.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса export.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты экспорта на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
// Пользователь берётся из authz.WithUserID, установленного middleware сессии.
//
//	GET {prefix}/trees/{treeId}/export.svg
//	GET {prefix}/trees/{treeId}/export.pdf
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees/{treeId}/export.svg", h.ExportSVG)
	mux.HandleFunc("GET "+base+"/trees/{treeId}/export.pdf", h.ExportPDF)
}

// ExportSVG обрабатывает GET /trees/{treeId}/export.svg?centerPersonId=&ancestorDepth=&descendantDepth=
// и отдаёт SVG вложением.
func (h *Handler) ExportSVG(w http.ResponseWriter, r *http.Request) {
	scene, treeID, ok := h.buildScene(w, r)
	if !ok {
		return
	}
	body, err := RenderSVG(scene)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "не удалось собрать SVG")
		return
	}
	writeAttachment(w, treeID, ".svg", "image/svg+xml", body)
}

// ExportPDF обрабатывает GET /trees/{treeId}/export.pdf?centerPersonId=&ancestorDepth=&descendantDepth=
// и отдаёт PDF вложением.
func (h *Handler) ExportPDF(w http.ResponseWriter, r *http.Request) {
	scene, treeID, ok := h.buildScene(w, r)
	if !ok {
		return
	}
	body, err := RenderPDF(scene)
	if err != nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "не удалось собрать PDF")
		return
	}
	writeAttachment(w, treeID, ".pdf", "application/pdf", body)
}

// buildScene разбирает общие для обоих форматов параметры и собирает сцену.
// При ошибке ответ уже записан, третий результат false.
func (h *Handler) buildScene(w http.ResponseWriter, r *http.Request) (Scene, uuid.UUID, bool) {
	userID, ok := authUser(w, r)
	if !ok {
		return Scene{}, uuid.Nil, false
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return Scene{}, uuid.Nil, false
	}

	rawCenter := strings.TrimSpace(r.URL.Query().Get("centerPersonId"))
	if rawCenter == "" {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "параметр centerPersonId обязателен")
		return Scene{}, uuid.Nil, false
	}
	centerID, err := uuid.Parse(rawCenter)
	if err != nil || centerID == uuid.Nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "некорректный параметр centerPersonId")
		return Scene{}, uuid.Nil, false
	}

	ancestorDepth, ok := queryInt(w, r, "ancestorDepth", treeview.DefaultDepth)
	if !ok {
		return Scene{}, uuid.Nil, false
	}
	descendantDepth, ok := queryInt(w, r, "descendantDepth", treeview.DefaultDepth)
	if !ok {
		return Scene{}, uuid.Nil, false
	}

	if h.Service == nil {
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "экспорт не подключён")
		return Scene{}, uuid.Nil, false
	}
	scene, err := h.Service.Build(r.Context(), userID, treeID, centerID, ancestorDepth, descendantDepth)
	if err != nil {
		writeServiceError(w, err)
		return Scene{}, uuid.Nil, false
	}
	return scene, treeID, true
}

// writeAttachment отдаёт готовый документ вложением с запретом кэширования:
// в сцене персональные данные, и промежуточные прокси не должны их хранить.
func writeAttachment(w http.ResponseWriter, treeID uuid.UUID, extension, contentType string, body []byte) {
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="linorian-tree-`+treeID.String()+extension+`"`)
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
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

// queryInt разбирает необязательный неотрицательный числовой параметр запроса.
func queryInt(w http.ResponseWriter, r *http.Request, name string, fallback int) (int, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return fallback, true
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "некорректный параметр "+name)
		return 0, false
	}
	return value, true
}

// writeServiceError переводит доменные ошибки в единый формат ошибок API.
func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrValidation):
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "проверьте параметры запроса")
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "недостаточно прав")
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "дерево или персона не найдены")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
	}
}
