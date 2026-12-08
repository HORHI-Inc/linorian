// HTTP-слой приглашений: JSON-маршруты поверх доменного сервиса.
//
// Пользователь берётся из authz.WithUserID, установленного middleware сессии;
// без него — 401. Ошибки сервиса переводятся в единый формат httpx.ErrorResponse
// и не раскрывают внутренние детали.

package invitations

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// Коды ошибок API. Строки стабильны: по ним клиент различает ситуации, поэтому
// меняются только вместе с OpenAPI.
const (
	codeUnauthorized      = "unauthorized"
	codeForbidden         = "forbidden"
	codeNotFound          = "not_found"
	codeValidation        = "validation_error"
	codeInvitationInvalid = "invitation_invalid"
	codeInvitationExpired = "invitation_expired"
	codeTooManyAdmins     = "too_many_admins"
	codeInternal          = "internal_error"
)

// maxRequestBodyBytes ограничивает тело запроса приглашения: полей здесь не
// больше, чем email и роль.
const maxRequestBodyBytes = 64 << 10

// ServiceAPI — операции сервиса приглашений, нужные HTTP-слою. Интерфейс
// позволяет подменять сервис в тестах обработчика.
type ServiceAPI interface {
	Create(ctx context.Context, actorID, treeID uuid.UUID, email string, role authz.Role) (string, Invitation, error)
	List(ctx context.Context, actorID, treeID uuid.UUID) ([]Invitation, error)
	Revoke(ctx context.Context, actorID, invID uuid.UUID) error
	Accept(ctx context.Context, userID uuid.UUID, token string) (trees.Tree, error)
}

// Боевой сервис обязан реализовывать интерфейс HTTP-слоя.
var _ ServiceAPI = (*Service)(nil)

// Handler — HTTP-обработчики приглашений.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса приглашений.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты приглашений на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
//
//	POST   {prefix}/trees/{treeId}/invitations      → Create
//	GET    {prefix}/trees/{treeId}/invitations      → List
//	DELETE {prefix}/invitations/{invitationId}      → Revoke
//	POST   {prefix}/invitations/{token}/accept      → Accept
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("POST "+base+"/trees/{treeId}/invitations", h.Create)
	mux.HandleFunc("GET "+base+"/trees/{treeId}/invitations", h.List)
	mux.HandleFunc("DELETE "+base+"/invitations/{invitationId}", h.Revoke)
	mux.HandleFunc("POST "+base+"/invitations/{token}/accept", h.Accept)
}

// invitationJSON — представление приглашения в ответах API. Токена здесь нет:
// он показывается только в ответе на создание.
type invitationJSON struct {
	ID         uuid.UUID  `json:"id"`
	TreeID     uuid.UUID  `json:"treeId"`
	Email      string     `json:"email"`
	Role       authz.Role `json:"role"`
	CreatedAt  time.Time  `json:"createdAt"`
	ExpiresAt  time.Time  `json:"expiresAt"`
	AcceptedAt *time.Time `json:"acceptedAt"`
}

// createResponse — ответ на создание: приглашение и одноразовый токен.
type createResponse struct {
	Invitation invitationJSON `json:"invitation"`
	Token      string         `json:"token"`
}

// invitationListJSON — список приглашений дерева.
type invitationListJSON struct {
	Invitations []invitationJSON `json:"invitations"`
}

// treeJSON — дерево в ответе на принятие приглашения. Поля совпадают с
// контрактом пакета trees.
type treeJSON struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	OwnerUserID uuid.UUID `json:"ownerUserId"`
	Visibility  string    `json:"visibility"`
}

// createRequest — тело POST /trees/{treeId}/invitations. Пустой email —
// приглашение по ссылке без привязки к адресу.
type createRequest struct {
	Email string `json:"email"`
	Role  string `json:"role"`
}

// Create обрабатывает POST /trees/{treeId}/invitations: создаёт приглашение и
// отвечает 201 с приглашением и токеном. Токен показывается один раз.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	var req createRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	role, valid := authz.ParseRole(req.Role)
	if !valid {
		httpx.WriteError(w, http.StatusBadRequest, codeValidation, "неизвестная роль приглашённого")
		return
	}

	token, invitation, err := h.Service.Create(r.Context(), userID, treeID, req.Email, role)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, createResponse{
		Invitation: toInvitationJSON(invitation),
		Token:      token,
	})
}

// List обрабатывает GET /trees/{treeId}/invitations: список действующих и
// принятых приглашений дерева для администраторов.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	list, err := h.Service.List(r.Context(), userID, treeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := invitationListJSON{Invitations: make([]invitationJSON, 0, len(list))}
	for _, invitation := range list {
		body.Invitations = append(body.Invitations, toInvitationJSON(invitation))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// Revoke обрабатывает DELETE /invitations/{invitationId}: отзывает приглашение
// и отвечает 204.
func (h *Handler) Revoke(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	invitationID, ok := pathUUID(w, r, "invitationId")
	if !ok {
		return
	}

	if err := h.Service.Revoke(r.Context(), userID, invitationID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Accept обрабатывает POST /invitations/{token}/accept: принимает приглашение и
// отвечает 200 с деревом.
func (h *Handler) Accept(w http.ResponseWriter, r *http.Request) {
	noStore(w)
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	token := strings.TrimSpace(r.PathValue("token"))
	if token == "" {
		httpx.WriteError(w, http.StatusBadRequest, codeValidation, "некорректный токен приглашения")
		return
	}

	tree, err := h.Service.Accept(r.Context(), userID, token)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, treeJSON{
		ID:          tree.ID,
		Name:        tree.Name,
		OwnerUserID: tree.OwnerUserID,
		Visibility:  tree.Visibility,
	})
}

// authUser достаёт пользователя из контекста или отвечает 401.
func authUser(w http.ResponseWriter, r *http.Request) (uuid.UUID, bool) {
	userID, ok := authz.UserIDFrom(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, codeUnauthorized, "требуется аутентификация")
		return uuid.Nil, false
	}
	return userID, true
}

// pathUUID разбирает UUID из переменной пути или отвечает 400.
func pathUUID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	raw := strings.TrimSpace(r.PathValue(name))
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		httpx.WriteError(w, http.StatusBadRequest, codeValidation, "некорректный идентификатор в пути")
		return uuid.Nil, false
	}
	return id, true
}

// decodeJSON читает ровно один JSON-объект из тела запроса.
func decodeJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	dec := json.NewDecoder(r.Body)
	if err := dec.Decode(dst); err != nil {
		httpx.WriteError(w, http.StatusBadRequest, codeValidation, "тело запроса должно быть JSON-объектом")
		return false
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		httpx.WriteError(w, http.StatusBadRequest, codeValidation, "в теле запроса лишние данные")
		return false
	}
	return true
}

// writeServiceError переводит доменные ошибки в единый формат ошибок API.
func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrValidation):
		httpx.WriteError(w, http.StatusBadRequest, codeValidation, "проверьте параметры приглашения")
	case errors.Is(err, ErrInvitationExpired):
		httpx.WriteError(w, http.StatusGone, codeInvitationExpired, "срок приглашения истёк")
	case errors.Is(err, ErrInvitationInvalid):
		httpx.WriteError(w, http.StatusBadRequest, codeInvitationInvalid, "приглашение недействительно или уже использовано")
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, codeNotFound, "дерево или приглашение не найдены")
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, codeForbidden, "недостаточно прав")
	case errors.Is(err, trees.ErrTooManyAdmins):
		httpx.WriteError(w, http.StatusConflict, codeTooManyAdmins, "в дереве уже максимум администраторов")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, codeInternal, "внутренняя ошибка сервера")
	}
}

// noStore запрещает кэшировать ответы с токеном и данные приглашений.
func noStore(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
}

// toInvitationJSON переводит доменное приглашение в представление API.
func toInvitationJSON(invitation Invitation) invitationJSON {
	return invitationJSON{
		ID:         invitation.ID,
		TreeID:     invitation.TreeID,
		Email:      invitation.Email,
		Role:       invitation.Role,
		CreatedAt:  invitation.CreatedAt,
		ExpiresAt:  invitation.ExpiresAt,
		AcceptedAt: invitation.AcceptedAt,
	}
}
