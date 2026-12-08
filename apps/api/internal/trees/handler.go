package trees

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

// maxRequestBody — верхняя граница тела JSON-запроса деревьев.
const maxRequestBody = 1 << 20

// ServiceAPI — операции сервиса деревьев, нужные HTTP-слою. Интерфейс
// позволяет подменять сервис в тестах обработчика.
type ServiceAPI interface {
	Create(ctx context.Context, userID uuid.UUID, name string) (Tree, error)
	ListForUser(ctx context.Context, userID uuid.UUID) ([]Tree, error)
	Get(ctx context.Context, userID, treeID uuid.UUID) (Tree, authz.Role, error)
	Rename(ctx context.Context, userID, treeID uuid.UUID, name string) (Tree, error)
	Delete(ctx context.Context, userID, treeID uuid.UUID) error
	Members(ctx context.Context, userID, treeID uuid.UUID) ([]Member, error)
	SetRole(ctx context.Context, actorID, treeID, targetID uuid.UUID, role authz.Role) error
	RemoveMember(ctx context.Context, actorID, treeID, targetID uuid.UUID) error
}

// Handler — HTTP-обработчики деревьев и участников.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса деревьев.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты деревьев на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
// Пользователь берётся из authz.WithUserID, установленного middleware сессии.
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees", h.List)
	mux.HandleFunc("POST "+base+"/trees", h.Create)
	mux.HandleFunc("GET "+base+"/trees/{treeId}", h.Get)
	mux.HandleFunc("PATCH "+base+"/trees/{treeId}", h.Rename)
	mux.HandleFunc("DELETE "+base+"/trees/{treeId}", h.Delete)
	mux.HandleFunc("GET "+base+"/trees/{treeId}/members", h.Members)
	mux.HandleFunc("PATCH "+base+"/trees/{treeId}/members/{userId}", h.SetRole)
	mux.HandleFunc("DELETE "+base+"/trees/{treeId}/members/{userId}", h.RemoveMember)
}

// treeJSON — представление дерева в ответах API.
type treeJSON struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	OwnerUserID uuid.UUID `json:"ownerUserId"`
	Visibility  string    `json:"visibility"`
}

// treeWithRoleJSON — дерево вместе с ролью текущего пользователя.
type treeWithRoleJSON struct {
	ID          uuid.UUID  `json:"id"`
	Name        string     `json:"name"`
	OwnerUserID uuid.UUID  `json:"ownerUserId"`
	Visibility  string     `json:"visibility"`
	Role        authz.Role `json:"role"`
}

// memberJSON — участник дерева в ответах API.
type memberJSON struct {
	TreeID uuid.UUID  `json:"treeId"`
	UserID uuid.UUID  `json:"userId"`
	Role   authz.Role `json:"role"`
}

type treeListJSON struct {
	Trees []treeJSON `json:"trees"`
}

type memberListJSON struct {
	Members []memberJSON `json:"members"`
}

type nameRequest struct {
	Name string `json:"name"`
}

type roleRequest struct {
	Role string `json:"role"`
}

// List обрабатывает GET /trees.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}

	list, err := h.Service.ListForUser(r.Context(), userID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := treeListJSON{Trees: make([]treeJSON, 0, len(list))}
	for _, tree := range list {
		body.Trees = append(body.Trees, toTreeJSON(tree))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// Create обрабатывает POST /trees.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	var req nameRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	tree, err := h.Service.Create(r.Context(), userID, req.Name)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toTreeJSON(tree))
}

// Get обрабатывает GET /trees/{treeId}.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	tree, role, err := h.Service.Get(r.Context(), userID, treeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, treeWithRoleJSON{
		ID:          tree.ID,
		Name:        tree.Name,
		OwnerUserID: tree.OwnerUserID,
		Visibility:  tree.Visibility,
		Role:        role,
	})
}

// Rename обрабатывает PATCH /trees/{treeId}.
func (h *Handler) Rename(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	var req nameRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	tree, err := h.Service.Rename(r.Context(), userID, treeID, req.Name)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toTreeJSON(tree))
}

// Delete обрабатывает DELETE /trees/{treeId}.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	if err := h.Service.Delete(r.Context(), userID, treeID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Members обрабатывает GET /trees/{treeId}/members.
func (h *Handler) Members(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	list, err := h.Service.Members(r.Context(), userID, treeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := memberListJSON{Members: make([]memberJSON, 0, len(list))}
	for _, member := range list {
		body.Members = append(body.Members, memberJSON{
			TreeID: member.TreeID,
			UserID: member.UserID,
			Role:   member.Role,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// SetRole обрабатывает PATCH /trees/{treeId}/members/{userId}.
func (h *Handler) SetRole(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	targetID, ok := pathUUID(w, r, "userId")
	if !ok {
		return
	}
	var req roleRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	role, valid := authz.ParseRole(req.Role)
	if !valid {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "неизвестная роль участника")
		return
	}

	if err := h.Service.SetRole(r.Context(), userID, treeID, targetID, role); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RemoveMember обрабатывает DELETE /trees/{treeId}/members/{userId}.
func (h *Handler) RemoveMember(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	targetID, ok := pathUUID(w, r, "userId")
	if !ok {
		return
	}

	if err := h.Service.RemoveMember(r.Context(), userID, treeID, targetID); err != nil {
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
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBody)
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

// writeServiceError переводит доменные ошибки в единый формат ошибок API.
func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrValidation):
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "проверьте параметры запроса")
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "дерево или участник не найдены")
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "недостаточно прав")
	case errors.Is(err, ErrTooManyAdmins):
		httpx.WriteError(w, http.StatusConflict, "too_many_admins",
			fmt.Sprintf("в дереве уже %d администратора", MaxTreeAdmins))
	case errors.Is(err, ErrOwnerProtected):
		httpx.WriteError(w, http.StatusConflict, "owner_protected",
			"владельца дерева нельзя исключить или понизить")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
	}
}

// toTreeJSON переводит доменное дерево в представление API.
func toTreeJSON(tree Tree) treeJSON {
	return treeJSON{
		ID:          tree.ID,
		Name:        tree.Name,
		OwnerUserID: tree.OwnerUserID,
		Visibility:  tree.Visibility,
	}
}
