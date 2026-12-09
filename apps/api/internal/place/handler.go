package place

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

// maxRequestBody — верхняя граница тела JSON-запроса мест.
const maxRequestBody = 1 << 20

// ServiceAPI — операции сервиса мест, нужные HTTP-слою. Интерфейс позволяет
// подменять сервис в тестах обработчика без базы.
type ServiceAPI interface {
	Create(ctx context.Context, actorID, treeID uuid.UUID, in PlaceInput) (Place, error)
	Get(ctx context.Context, userID, placeID uuid.UUID) (Place, error)
	List(ctx context.Context, userID, treeID uuid.UUID, q string) ([]Place, error)
	Update(ctx context.Context, actorID, placeID uuid.UUID, in PlaceInput) (Place, error)
	Delete(ctx context.Context, actorID, placeID uuid.UUID) error
	AddName(ctx context.Context, actorID, placeID uuid.UUID, in NameInput) (Name, error)
	Names(ctx context.Context, userID, placeID uuid.UUID) ([]Name, error)
	UpdateName(ctx context.Context, actorID, nameID uuid.UUID, in NameInput) (Name, error)
	DeleteName(ctx context.Context, actorID, nameID uuid.UUID) error
	MapPoints(ctx context.Context, userID, treeID uuid.UUID) ([]MapPoint, error)
}

// Handler — HTTP-обработчики мест, их названий и карты.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса мест.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты мест на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
// Пользователь берётся из authz.WithUserID, установленного middleware сессии.
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees/{treeId}/places", h.List)
	mux.HandleFunc("POST "+base+"/trees/{treeId}/places", h.Create)
	mux.HandleFunc("GET "+base+"/places/{placeId}", h.Get)
	mux.HandleFunc("PATCH "+base+"/places/{placeId}", h.Update)
	mux.HandleFunc("DELETE "+base+"/places/{placeId}", h.Delete)
	mux.HandleFunc("GET "+base+"/places/{placeId}/names", h.Names)
	mux.HandleFunc("POST "+base+"/places/{placeId}/names", h.AddName)
	mux.HandleFunc("PATCH "+base+"/place-names/{nameId}", h.UpdateName)
	mux.HandleFunc("DELETE "+base+"/place-names/{nameId}", h.DeleteName)
	mux.HandleFunc("GET "+base+"/trees/{treeId}/map", h.MapPoints)
}

// placeJSON — представление места в ответах API.
type placeJSON struct {
	ID          uuid.UUID  `json:"id"`
	TreeID      uuid.UUID  `json:"treeId"`
	ParentID    *uuid.UUID `json:"parentId"`
	Kind        string     `json:"kind"`
	Latitude    *float64   `json:"latitude"`
	Longitude   *float64   `json:"longitude"`
	CoordSource string     `json:"coordSource"`
	License     string     `json:"license"`
	Notes       string     `json:"notes"`
	Version     int64      `json:"version"`
}

// nameJSON — представление названия места в ответах API.
type nameJSON struct {
	ID              uuid.UUID `json:"id"`
	TreeID          uuid.UUID `json:"treeId"`
	PlaceID         uuid.UUID `json:"placeId"`
	Name            string    `json:"name"`
	Language        string    `json:"language"`
	Transliteration string    `json:"transliteration"`
	PeriodStart     *int      `json:"periodStart"`
	PeriodEnd       *int      `json:"periodEnd"`
	Preferred       bool      `json:"preferred"`
}

// mapPointJSON — точка карты в ответе GET /trees/{treeId}/map.
type mapPointJSON struct {
	ID        uuid.UUID `json:"id"`
	Display   string    `json:"display"`
	Kind      string    `json:"kind"`
	Latitude  float64   `json:"latitude"`
	Longitude float64   `json:"longitude"`
}

// placeDetailJSON — место вместе со всеми названиями (детальный ответ).
type placeDetailJSON struct {
	placeJSON
	Names []nameJSON `json:"names"`
}

// placeRequest — тело создания и правки места. nil в parentId и координатах
// означает «не задано»; при правке поля заменяются целиком.
type placeRequest struct {
	ParentID    *uuid.UUID `json:"parentId"`
	Kind        string     `json:"kind"`
	Latitude    *float64   `json:"latitude"`
	Longitude   *float64   `json:"longitude"`
	CoordSource string     `json:"coordSource"`
	License     string     `json:"license"`
	Notes       string     `json:"notes"`
	Version     int64      `json:"version"`
}

func (req placeRequest) input() PlaceInput {
	return PlaceInput{
		ParentID:    req.ParentID,
		Kind:        req.Kind,
		Latitude:    req.Latitude,
		Longitude:   req.Longitude,
		CoordSource: req.CoordSource,
		License:     req.License,
		Notes:       req.Notes,
		Version:     req.Version,
	}
}

// nameRequest — тело создания и правки названия места.
type nameRequest struct {
	Name            string `json:"name"`
	Language        string `json:"language"`
	Transliteration string `json:"transliteration"`
	PeriodStart     *int   `json:"periodStart"`
	PeriodEnd       *int   `json:"periodEnd"`
	Preferred       bool   `json:"preferred"`
}

func (req nameRequest) input() NameInput {
	return NameInput{
		Name:            req.Name,
		Language:        req.Language,
		Transliteration: req.Transliteration,
		PeriodStart:     req.PeriodStart,
		PeriodEnd:       req.PeriodEnd,
		Preferred:       req.Preferred,
	}
}

type placeListJSON struct {
	Places []placeJSON `json:"places"`
}

type nameListJSON struct {
	Names []nameJSON `json:"names"`
}

type mapListJSON struct {
	Points []mapPointJSON `json:"points"`
}

// List обрабатывает GET /trees/{treeId}/places. Необязательный q — поиск по
// названиям и транслитерациям мест.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	list, err := h.Service.List(r.Context(), userID, treeID, r.URL.Query().Get("q"))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := placeListJSON{Places: make([]placeJSON, 0, len(list))}
	for _, item := range list {
		body.Places = append(body.Places, toPlaceJSON(item))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// Create обрабатывает POST /trees/{treeId}/places.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	var req placeRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	created, err := h.Service.Create(r.Context(), userID, treeID, req.input())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toPlaceJSON(created))
}

// Get обрабатывает GET /places/{placeId}: место вместе со всеми названиями.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	placeID, ok := pathUUID(w, r, "placeId")
	if !ok {
		return
	}

	found, err := h.Service.Get(r.Context(), userID, placeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	names, err := h.Service.Names(r.Context(), userID, placeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := placeDetailJSON{
		placeJSON: toPlaceJSON(found),
		Names:     make([]nameJSON, 0, len(names)),
	}
	for _, name := range names {
		body.Names = append(body.Names, toNameJSON(name))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// Update обрабатывает PATCH /places/{placeId}.
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	placeID, ok := pathUUID(w, r, "placeId")
	if !ok {
		return
	}
	var req placeRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	updated, err := h.Service.Update(r.Context(), userID, placeID, req.input())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toPlaceJSON(updated))
}

// Delete обрабатывает DELETE /places/{placeId}.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	placeID, ok := pathUUID(w, r, "placeId")
	if !ok {
		return
	}

	if err := h.Service.Delete(r.Context(), userID, placeID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Names обрабатывает GET /places/{placeId}/names.
func (h *Handler) Names(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	placeID, ok := pathUUID(w, r, "placeId")
	if !ok {
		return
	}

	names, err := h.Service.Names(r.Context(), userID, placeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := nameListJSON{Names: make([]nameJSON, 0, len(names))}
	for _, name := range names {
		body.Names = append(body.Names, toNameJSON(name))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// AddName обрабатывает POST /places/{placeId}/names.
func (h *Handler) AddName(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	placeID, ok := pathUUID(w, r, "placeId")
	if !ok {
		return
	}
	var req nameRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	created, err := h.Service.AddName(r.Context(), userID, placeID, req.input())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toNameJSON(created))
}

// UpdateName обрабатывает PATCH /place-names/{nameId}.
func (h *Handler) UpdateName(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	nameID, ok := pathUUID(w, r, "nameId")
	if !ok {
		return
	}
	var req nameRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	updated, err := h.Service.UpdateName(r.Context(), userID, nameID, req.input())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toNameJSON(updated))
}

// DeleteName обрабатывает DELETE /place-names/{nameId}.
func (h *Handler) DeleteName(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	nameID, ok := pathUUID(w, r, "nameId")
	if !ok {
		return
	}

	if err := h.Service.DeleteName(r.Context(), userID, nameID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// MapPoints обрабатывает GET /trees/{treeId}/map: точки мест с координатами.
func (h *Handler) MapPoints(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	points, err := h.Service.MapPoints(r.Context(), userID, treeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := mapListJSON{Points: make([]mapPointJSON, 0, len(points))}
	for _, point := range points {
		body.Points = append(body.Points, mapPointJSON{
			ID:        point.ID,
			Display:   point.Display,
			Kind:      point.Kind,
			Latitude:  point.Latitude,
			Longitude: point.Longitude,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, body)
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
			"место изменено другим пользователем, перечитайте данные")
	case errors.Is(err, ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "conflict", "операция противоречит состоянию данных")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
	}
}

// toPlaceJSON переводит доменное место в представление API.
func toPlaceJSON(p Place) placeJSON {
	return placeJSON{
		ID:          p.ID,
		TreeID:      p.TreeID,
		ParentID:    p.ParentID,
		Kind:        p.Kind,
		Latitude:    p.Latitude,
		Longitude:   p.Longitude,
		CoordSource: p.CoordSource,
		License:     p.License,
		Notes:       p.Notes,
		Version:     p.Version,
	}
}

// toNameJSON переводит название места в представление API.
func toNameJSON(n Name) nameJSON {
	return nameJSON{
		ID:              n.ID,
		TreeID:          n.TreeID,
		PlaceID:         n.PlaceID,
		Name:            n.Name,
		Language:        n.Language,
		Transliteration: n.Transliteration,
		PeriodStart:     n.PeriodStart,
		PeriodEnd:       n.PeriodEnd,
		Preferred:       n.Preferred,
	}
}
