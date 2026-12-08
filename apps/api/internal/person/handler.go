package person

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

// maxRequestBody — верхняя граница тела JSON-запроса персон.
const maxRequestBody = 1 << 20

// ServiceAPI — операции сервиса, нужные HTTP-слою. Интерфейс позволяет
// подменять сервис в тестах обработчика.
type ServiceAPI interface {
	Create(ctx context.Context, actorID, treeID uuid.UUID, in CreateInput) (Person, error)
	Get(ctx context.Context, userID, personID uuid.UUID) (Person, error)
	List(ctx context.Context, userID, treeID uuid.UUID, limit, offset int) ([]Person, error)
	Update(ctx context.Context, actorID, personID uuid.UUID, patch UpdatePatch) (Person, error)
	Delete(ctx context.Context, actorID, personID uuid.UUID) error
	AddName(ctx context.Context, actorID, personID uuid.UUID, in NameInput) (Name, error)
	Names(ctx context.Context, userID, personID uuid.UUID) ([]Name, error)
	UpdateName(ctx context.Context, actorID, nameID uuid.UUID, in NameInput) (Name, error)
	DeleteName(ctx context.Context, actorID, nameID uuid.UUID) error
}

// counter — необязательная возможность сервиса посчитать все персоны дерева.
// Handler проверяет её через утверждение типа: фейки в тестах могут её не
// реализовывать, тогда total равен размеру полученной страницы.
type counter interface {
	Count(ctx context.Context, userID, treeID uuid.UUID) (int, error)
}

// Сервис обязан реализовывать контракт HTTP-слоя и дополнительный счётчик.
var (
	_ ServiceAPI = (*Service)(nil)
	_ counter    = (*Service)(nil)
)

// Handler — HTTP-обработчики персон и имён.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса персон.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты персон на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
// Пользователь берётся из authz.WithUserID, установленного middleware сессии.
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees/{treeId}/persons", h.List)
	mux.HandleFunc("POST "+base+"/trees/{treeId}/persons", h.Create)
	mux.HandleFunc("GET "+base+"/persons/{personId}", h.Get)
	mux.HandleFunc("PATCH "+base+"/persons/{personId}", h.Update)
	mux.HandleFunc("DELETE "+base+"/persons/{personId}", h.Delete)
	mux.HandleFunc("GET "+base+"/persons/{personId}/names", h.Names)
	mux.HandleFunc("POST "+base+"/persons/{personId}/names", h.AddName)
	mux.HandleFunc("PATCH "+base+"/names/{nameId}", h.UpdateName)
	mux.HandleFunc("DELETE "+base+"/names/{nameId}", h.DeleteName)
}

// personJSON — представление персоны в ответах API без имён.
type personJSON struct {
	ID           uuid.UUID  `json:"id"`
	TreeID       uuid.UUID  `json:"treeId"`
	Sex          string     `json:"sex"`
	LivingStatus string     `json:"livingStatus"`
	Visibility   string     `json:"visibility"`
	BirthDateID  *uuid.UUID `json:"birthDateId"`
	DeathDateID  *uuid.UUID `json:"deathDateId"`
	Notes        string     `json:"notes"`
	Version      int64      `json:"version"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

// nameJSON — представление имени персоны в ответах API.
type nameJSON struct {
	ID         uuid.UUID `json:"id"`
	TreeID     uuid.UUID `json:"treeId"`
	PersonID   uuid.UUID `json:"personId"`
	Kind       string    `json:"kind"`
	Given      string    `json:"given"`
	Surname    string    `json:"surname"`
	Patronymic string    `json:"patronymic"`
	Language   string    `json:"language"`
	Script     string    `json:"script"`
	Preferred  bool      `json:"preferred"`
	FullText   string    `json:"fullText"`
}

// personDetailJSON — персона с предпочтительным именем и всеми вариантами.
// Используется в GET /persons/{personId}; в списке и после создания имён нет.
type personDetailJSON struct {
	personJSON
	Name  *nameJSON  `json:"name"`
	Names []nameJSON `json:"names"`
}

type personListJSON struct {
	Persons []personJSON `json:"persons"`
	Total   int          `json:"total"`
}

type nameListJSON struct {
	Names []nameJSON `json:"names"`
}

// nameRequest — тело создания и изменения имени.
type nameRequest struct {
	Kind       string `json:"kind"`
	Given      string `json:"given"`
	Surname    string `json:"surname"`
	Patronymic string `json:"patronymic"`
	Language   string `json:"language"`
	Script     string `json:"script"`
	Preferred  bool   `json:"preferred"`
}

func (req nameRequest) input() NameInput {
	return NameInput{
		Kind:       req.Kind,
		Given:      req.Given,
		Surname:    req.Surname,
		Patronymic: req.Patronymic,
		Language:   req.Language,
		Script:     req.Script,
		Preferred:  req.Preferred,
	}
}

// createRequest — тело POST /trees/{treeId}/persons.
type createRequest struct {
	Name         nameRequest `json:"name"`
	Sex          string      `json:"sex"`
	LivingStatus string      `json:"livingStatus"`
	Visibility   string      `json:"visibility"`
	Notes        string      `json:"notes"`
}

// updateRequest — тело PATCH /persons/{personId}: только переданные поля.
type updateRequest struct {
	Sex          *string `json:"sex"`
	LivingStatus *string `json:"livingStatus"`
	Visibility   *string `json:"visibility"`
	Notes        *string `json:"notes"`
	Version      *int64  `json:"version"`
}

func (req updateRequest) patch() UpdatePatch {
	return UpdatePatch{
		Sex:          req.Sex,
		LivingStatus: req.LivingStatus,
		Visibility:   req.Visibility,
		Notes:        req.Notes,
		Version:      req.Version,
	}
}

// List обрабатывает GET /trees/{treeId}/persons.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	limit, ok := queryInt(w, r, "limit", 0)
	if !ok {
		return
	}
	offset, ok := queryInt(w, r, "offset", 0)
	if !ok {
		return
	}

	persons, err := h.Service.List(r.Context(), userID, treeID, limit, offset)
	if err != nil {
		writeServiceError(w, err)
		return
	}

	total := len(persons)
	if counter, ok := h.Service.(counter); ok {
		total, err = counter.Count(r.Context(), userID, treeID)
		if err != nil {
			writeServiceError(w, err)
			return
		}
	}

	body := personListJSON{
		Persons: make([]personJSON, 0, len(persons)),
		Total:   total,
	}
	for _, p := range persons {
		body.Persons = append(body.Persons, toPersonJSON(p))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// Create обрабатывает POST /trees/{treeId}/persons.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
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

	p, err := h.Service.Create(r.Context(), userID, treeID, CreateInput{
		Name:         req.Name.input(),
		Sex:          req.Sex,
		LivingStatus: req.LivingStatus,
		Visibility:   req.Visibility,
		Notes:        req.Notes,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toPersonJSON(p))
}

// Get обрабатывает GET /persons/{personId}: персона вместе с именем и всеми
// вариантами имени.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	personID, ok := pathUUID(w, r, "personId")
	if !ok {
		return
	}

	p, err := h.Service.Get(r.Context(), userID, personID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	names, err := h.Service.Names(r.Context(), userID, personID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toPersonDetailJSON(p, names))
}

// Update обрабатывает PATCH /persons/{personId}.
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	personID, ok := pathUUID(w, r, "personId")
	if !ok {
		return
	}
	var req updateRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	p, err := h.Service.Update(r.Context(), userID, personID, req.patch())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toPersonJSON(p))
}

// Delete обрабатывает DELETE /persons/{personId}.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	personID, ok := pathUUID(w, r, "personId")
	if !ok {
		return
	}

	if err := h.Service.Delete(r.Context(), userID, personID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// Names обрабатывает GET /persons/{personId}/names.
func (h *Handler) Names(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	personID, ok := pathUUID(w, r, "personId")
	if !ok {
		return
	}

	names, err := h.Service.Names(r.Context(), userID, personID)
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

// AddName обрабатывает POST /persons/{personId}/names.
func (h *Handler) AddName(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	personID, ok := pathUUID(w, r, "personId")
	if !ok {
		return
	}
	var req nameRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	name, err := h.Service.AddName(r.Context(), userID, personID, req.input())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toNameJSON(name))
}

// UpdateName обрабатывает PATCH /names/{nameId}.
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

	name, err := h.Service.UpdateName(r.Context(), userID, nameID, req.input())
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toNameJSON(name))
}

// DeleteName обрабатывает DELETE /names/{nameId}.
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

// queryInt разбирает необязательный числовой параметр запроса.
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
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "недостаточно прав")
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "персона или имя не найдены")
	case errors.Is(err, ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "conflict", "персона изменена другим пользователем")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
	}
}

func toPersonJSON(p Person) personJSON {
	return personJSON{
		ID:           p.ID,
		TreeID:       p.TreeID,
		Sex:          p.Sex,
		LivingStatus: p.LivingStatus,
		Visibility:   p.Visibility,
		BirthDateID:  p.BirthDateID,
		DeathDateID:  p.DeathDateID,
		Notes:        p.Notes,
		Version:      p.Version,
		CreatedAt:    p.CreatedAt,
		UpdatedAt:    p.UpdatedAt,
	}
}

func toNameJSON(name Name) nameJSON {
	return nameJSON{
		ID:         name.ID,
		TreeID:     name.TreeID,
		PersonID:   name.PersonID,
		Kind:       name.Kind,
		Given:      name.Given,
		Surname:    name.Surname,
		Patronymic: name.Patronymic,
		Language:   name.Language,
		Script:     name.Script,
		Preferred:  name.Preferred,
		FullText:   name.FullText,
	}
}

// toPersonDetailJSON собирает персону с предпочтительным именем и списком
// вариантов. Если предпочтительное не отмечено, берётся первое по порядку.
func toPersonDetailJSON(p Person, names []Name) personDetailJSON {
	detail := personDetailJSON{
		personJSON: toPersonJSON(p),
		Names:      make([]nameJSON, 0, len(names)),
	}
	for _, name := range names {
		detail.Names = append(detail.Names, toNameJSON(name))
	}
	for i := range names {
		if names[i].Preferred {
			name := toNameJSON(names[i])
			detail.Name = &name
			break
		}
	}
	if detail.Name == nil && len(names) > 0 {
		name := toNameJSON(names[0])
		detail.Name = &name
	}
	return detail
}
