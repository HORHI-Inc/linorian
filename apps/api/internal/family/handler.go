package family

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

// maxRequestBody — верхняя граница тела JSON-запроса семейного API.
const maxRequestBody = 1 << 20

// ServiceAPI — операции сервиса семьи, нужные HTTP-слою. Интерфейс позволяет
// подменять сервис в тестах обработчика.
type ServiceAPI interface {
	CreateUnion(ctx context.Context, actorID, treeID uuid.UUID, in UnionInput, partners []PartnerInput) (Union, error)
	GetUnion(ctx context.Context, userID, unionID uuid.UUID) (Union, []Partner, error)
	UpdateUnion(ctx context.Context, actorID, unionID uuid.UUID, in UnionInput) (Union, error)
	DeleteUnion(ctx context.Context, actorID, unionID uuid.UUID) error
	ListUnions(ctx context.Context, userID, treeID uuid.UUID) ([]Union, error)
	AddPartner(ctx context.Context, actorID, unionID, personID uuid.UUID) error
	RemovePartner(ctx context.Context, actorID, unionID, personID uuid.UUID) error
	CreateLink(ctx context.Context, actorID, treeID uuid.UUID, in LinkInput) (Link, error)
	ListLinks(ctx context.Context, userID, treeID uuid.UUID) ([]Link, error)
	DeleteLink(ctx context.Context, actorID, linkID uuid.UUID) error
}

// Handler — HTTP-обработчики семейных союзов, партнёров и связей.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса семьи.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты семьи на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
// Пользователь берётся из authz.WithUserID, установленного middleware сессии.
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees/{treeId}/family-unions", h.ListUnions)
	mux.HandleFunc("POST "+base+"/trees/{treeId}/family-unions", h.CreateUnion)
	mux.HandleFunc("GET "+base+"/family-unions/{unionId}", h.GetUnion)
	mux.HandleFunc("PATCH "+base+"/family-unions/{unionId}", h.UpdateUnion)
	mux.HandleFunc("DELETE "+base+"/family-unions/{unionId}", h.DeleteUnion)
	mux.HandleFunc("POST "+base+"/family-unions/{unionId}/partners", h.AddPartner)
	mux.HandleFunc("DELETE "+base+"/family-unions/{unionId}/partners/{personId}", h.RemovePartner)
	mux.HandleFunc("GET "+base+"/trees/{treeId}/parent-child-links", h.ListLinks)
	mux.HandleFunc("POST "+base+"/trees/{treeId}/parent-child-links", h.CreateLink)
	mux.HandleFunc("DELETE "+base+"/parent-child-links/{linkId}", h.DeleteLink)
}

// unionJSON — представление союза в ответах API.
type unionJSON struct {
	ID          uuid.UUID  `json:"id"`
	TreeID      uuid.UUID  `json:"treeId"`
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	StartDateID *uuid.UUID `json:"startDateId"`
	EndDateID   *uuid.UUID `json:"endDateId"`
	PlaceText   string     `json:"placeText"`
	Notes       string     `json:"notes"`
	Version     int64      `json:"version"`
}

// unionWithPartnersJSON — союз вместе с участниками (детальный ответ).
type unionWithPartnersJSON struct {
	unionJSON
	Partners []partnerJSON `json:"partners"`
}

// partnerJSON — участник союза в ответах API.
type partnerJSON struct {
	UnionID  uuid.UUID `json:"unionId"`
	PersonID uuid.UUID `json:"personId"`
	Role     string    `json:"role"`
	Position int       `json:"position"`
}

// linkJSON — связь родитель–ребёнок в ответах API.
type linkJSON struct {
	ID        uuid.UUID `json:"id"`
	TreeID    uuid.UUID `json:"treeId"`
	ParentID  uuid.UUID `json:"parentId"`
	ChildID   uuid.UUID `json:"childId"`
	Kind      string    `json:"kind"`
	Certainty string    `json:"certainty"`
	Notes     string    `json:"notes"`
}

type unionListJSON struct {
	Unions []unionJSON `json:"unions"`
}

type linkListJSON struct {
	Links []linkJSON `json:"links"`
}

// createUnionRequest — тело POST /trees/{treeId}/family-unions.
type createUnionRequest struct {
	Kind        string           `json:"kind"`
	Status      string           `json:"status"`
	StartDateID *uuid.UUID       `json:"startDateId"`
	EndDateID   *uuid.UUID       `json:"endDateId"`
	PlaceText   string           `json:"placeText"`
	Notes       string           `json:"notes"`
	Partners    []partnerRequest `json:"partners"`
}

// partnerRequest — участник в теле создания союза.
type partnerRequest struct {
	PersonID uuid.UUID `json:"personId"`
	Role     string    `json:"role"`
	Position int       `json:"position"`
}

// updateUnionRequest — тело PATCH /family-unions/{unionId}. Поля заменяются
// целиком, version — ожидаемая версия для оптимистичной блокировки (0 — без
// проверки).
type updateUnionRequest struct {
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	StartDateID *uuid.UUID `json:"startDateId"`
	EndDateID   *uuid.UUID `json:"endDateId"`
	PlaceText   string     `json:"placeText"`
	Notes       string     `json:"notes"`
	Version     int64      `json:"version"`
}

// partnerPersonRequest — тело POST /family-unions/{unionId}/partners.
type partnerPersonRequest struct {
	PersonID uuid.UUID `json:"personId"`
}

// linkRequest — тело POST /trees/{treeId}/parent-child-links.
type linkRequest struct {
	ParentID  uuid.UUID `json:"parentId"`
	ChildID   uuid.UUID `json:"childId"`
	Kind      string    `json:"kind"`
	Certainty string    `json:"certainty"`
	Notes     string    `json:"notes"`
}

// ListUnions обрабатывает GET /trees/{treeId}/family-unions.
func (h *Handler) ListUnions(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	unions, err := h.Service.ListUnions(r.Context(), userID, treeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := unionListJSON{Unions: make([]unionJSON, 0, len(unions))}
	for _, union := range unions {
		body.Unions = append(body.Unions, toUnionJSON(union))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// CreateUnion обрабатывает POST /trees/{treeId}/family-unions.
func (h *Handler) CreateUnion(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	var req createUnionRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	partners := make([]PartnerInput, 0, len(req.Partners))
	for _, partner := range req.Partners {
		partners = append(partners, PartnerInput{
			PersonID: partner.PersonID,
			Role:     partner.Role,
			Position: partner.Position,
		})
	}
	union, err := h.Service.CreateUnion(r.Context(), userID, treeID, UnionInput{
		Kind:        req.Kind,
		Status:      req.Status,
		StartDateID: req.StartDateID,
		EndDateID:   req.EndDateID,
		PlaceText:   req.PlaceText,
		Notes:       req.Notes,
	}, partners)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toUnionJSON(union))
}

// GetUnion обрабатывает GET /family-unions/{unionId}.
func (h *Handler) GetUnion(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	unionID, ok := pathUUID(w, r, "unionId")
	if !ok {
		return
	}

	union, partners, err := h.Service.GetUnion(r.Context(), userID, unionID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := unionWithPartnersJSON{
		unionJSON: toUnionJSON(union),
		Partners:  make([]partnerJSON, 0, len(partners)),
	}
	for _, partner := range partners {
		body.Partners = append(body.Partners, toPartnerJSON(partner))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// UpdateUnion обрабатывает PATCH /family-unions/{unionId}.
func (h *Handler) UpdateUnion(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	unionID, ok := pathUUID(w, r, "unionId")
	if !ok {
		return
	}
	var req updateUnionRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	union, err := h.Service.UpdateUnion(r.Context(), userID, unionID, UnionInput{
		Kind:        req.Kind,
		Status:      req.Status,
		StartDateID: req.StartDateID,
		EndDateID:   req.EndDateID,
		PlaceText:   req.PlaceText,
		Notes:       req.Notes,
		Version:     req.Version,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toUnionJSON(union))
}

// DeleteUnion обрабатывает DELETE /family-unions/{unionId}.
func (h *Handler) DeleteUnion(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	unionID, ok := pathUUID(w, r, "unionId")
	if !ok {
		return
	}

	if err := h.Service.DeleteUnion(r.Context(), userID, unionID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AddPartner обрабатывает POST /family-unions/{unionId}/partners.
func (h *Handler) AddPartner(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	unionID, ok := pathUUID(w, r, "unionId")
	if !ok {
		return
	}
	var req partnerPersonRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	if err := h.Service.AddPartner(r.Context(), userID, unionID, req.PersonID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// RemovePartner обрабатывает DELETE /family-unions/{unionId}/partners/{personId}.
func (h *Handler) RemovePartner(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	unionID, ok := pathUUID(w, r, "unionId")
	if !ok {
		return
	}
	personID, ok := pathUUID(w, r, "personId")
	if !ok {
		return
	}

	if err := h.Service.RemovePartner(r.Context(), userID, unionID, personID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListLinks обрабатывает GET /trees/{treeId}/parent-child-links.
func (h *Handler) ListLinks(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	links, err := h.Service.ListLinks(r.Context(), userID, treeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := linkListJSON{Links: make([]linkJSON, 0, len(links))}
	for _, link := range links {
		body.Links = append(body.Links, toLinkJSON(link))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// CreateLink обрабатывает POST /trees/{treeId}/parent-child-links.
func (h *Handler) CreateLink(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	var req linkRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	link, err := h.Service.CreateLink(r.Context(), userID, treeID, LinkInput{
		ParentID:  req.ParentID,
		ChildID:   req.ChildID,
		Kind:      req.Kind,
		Certainty: req.Certainty,
		Notes:     req.Notes,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toLinkJSON(link))
}

// DeleteLink обрабатывает DELETE /parent-child-links/{linkId}.
func (h *Handler) DeleteLink(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	linkID, ok := pathUUID(w, r, "linkId")
	if !ok {
		return
	}

	if err := h.Service.DeleteLink(r.Context(), userID, linkID); err != nil {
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
// Коды совпадают с остальным API: unauthorized|forbidden|not_found|
// validation_error|conflict|internal_error.
func writeServiceError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrValidation):
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "проверьте параметры запроса")
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "данные не найдены")
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "недостаточно прав")
	case errors.Is(err, ErrVersionConflict):
		httpx.WriteError(w, http.StatusConflict, "conflict",
			"союз изменён другим пользователем, перечитайте данные")
	case errors.Is(err, ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "conflict", "такая запись уже существует")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
	}
}

// toUnionJSON переводит доменный союз в представление API.
func toUnionJSON(union Union) unionJSON {
	return unionJSON{
		ID:          union.ID,
		TreeID:      union.TreeID,
		Kind:        union.Kind,
		Status:      union.Status,
		StartDateID: union.StartDateID,
		EndDateID:   union.EndDateID,
		PlaceText:   union.PlaceText,
		Notes:       union.Notes,
		Version:     union.Version,
	}
}

// toPartnerJSON переводит участника союза в представление API.
func toPartnerJSON(partner Partner) partnerJSON {
	return partnerJSON{
		UnionID:  partner.UnionID,
		PersonID: partner.PersonID,
		Role:     partner.Role,
		Position: partner.Position,
	}
}

// toLinkJSON переводит связь в представление API.
func toLinkJSON(link Link) linkJSON {
	return linkJSON{
		ID:        link.ID,
		TreeID:    link.TreeID,
		ParentID:  link.ParentID,
		ChildID:   link.ChildID,
		Kind:      link.Kind,
		Certainty: link.Certainty,
		Notes:     link.Notes,
	}
}
