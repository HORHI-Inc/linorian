package treeview

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

// ServiceAPI — операции сервиса, нужные HTTP-слою. Интерфейс позволяет
// подменять сервис в тестах обработчика без базы.
type ServiceAPI interface {
	Search(ctx context.Context, userID, treeID uuid.UUID, query string, limit int) ([]Hit, error)
	Graph(ctx context.Context, userID, treeID, centerID uuid.UUID, ancestorDepth, descendantDepth int) (Graph, error)
}

// Сервис обязан реализовывать контракт HTTP-слоя.
var _ ServiceAPI = (*Service)(nil)

// Handler — HTTP-обработчики поиска и среза графа.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса treeview.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты поиска и графа на mux под префиксом prefix.
// Префикс задаётся без завершающего слэша, например "/api/v1"; пустая строка —
// корень. Пользователь берётся из authz.WithUserID, установленного middleware
// сессии. Оба маршрута доступны любой роли дерева.
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees/{treeId}/search", h.Search)
	mux.HandleFunc("GET "+base+"/trees/{treeId}/graph", h.Graph)
}

// searchResponse — ответ поиска: список совпадений без общего количества.
// Формат страницы повторяет остальные списки API: именованный массив.
type searchResponse struct {
	Hits []Hit `json:"hits"`
}

// Search обрабатывает GET /trees/{treeId}/search?q=&limit=.
func (h *Handler) Search(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	limit, ok := queryInt(w, r, "limit", DefaultSearchLimit)
	if !ok {
		return
	}

	hits, err := h.Service.Search(r.Context(), userID, treeID,
		r.URL.Query().Get("q"), limit)
	if err != nil {
		writeServiceError(w, err)
		return
	}

	body := searchResponse{Hits: make([]Hit, 0, len(hits))}
	body.Hits = append(body.Hits, hits...)
	httpx.WriteJSON(w, http.StatusOK, body)
}

// Graph обрабатывает GET /trees/{treeId}/graph?centerPersonId=&ancestorDepth=&descendantDepth=.
// Центр обязателен; глубины необязательны, по умолчанию DefaultDepth, значения
// больше MaxDepth подрезает сервис.
func (h *Handler) Graph(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	rawCenter := strings.TrimSpace(r.URL.Query().Get("centerPersonId"))
	if rawCenter == "" {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "параметр centerPersonId обязателен")
		return
	}
	centerID, err := uuid.Parse(rawCenter)
	if err != nil || centerID == uuid.Nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "некорректный параметр centerPersonId")
		return
	}

	ancestorDepth, ok := queryInt(w, r, "ancestorDepth", DefaultDepth)
	if !ok {
		return
	}
	descendantDepth, ok := queryInt(w, r, "descendantDepth", DefaultDepth)
	if !ok {
		return
	}

	graph, err := h.Service.Graph(r.Context(), userID, treeID, centerID,
		ancestorDepth, descendantDepth)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	if graph.Nodes == nil {
		graph.Nodes = make([]Node, 0)
	}
	if graph.Edges == nil {
		graph.Edges = make([]Edge, 0)
	}
	httpx.WriteJSON(w, http.StatusOK, graph)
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
