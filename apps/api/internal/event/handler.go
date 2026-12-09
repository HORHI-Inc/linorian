package event

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/dateexpr"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

// maxRequestBody — верхняя граница тела JSON-запроса событий.
const maxRequestBody = 1 << 20

// ServiceAPI — операции сервиса событий, нужные HTTP-слою. Интерфейс позволяет
// подменять сервис в тестах обработчика без базы.
type ServiceAPI interface {
	Create(ctx context.Context, actorID, treeID uuid.UUID, in EventInput, participants []ParticipantInput) (Event, error)
	Get(ctx context.Context, userID, eventID uuid.UUID) (Event, []Participant, error)
	List(ctx context.Context, userID, treeID uuid.UUID, kind string, limit, offset int) ([]Event, error)
	Update(ctx context.Context, actorID, eventID uuid.UUID, in EventInput) (Event, error)
	Delete(ctx context.Context, actorID, eventID uuid.UUID) error
	AddParticipant(ctx context.Context, actorID, eventID uuid.UUID, in ParticipantInput) (Participant, error)
	RemoveParticipant(ctx context.Context, actorID, eventID uuid.UUID, personID uuid.UUID, role string) error
}

// Handler — HTTP-обработчики событий и участников.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса событий.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты событий на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
// Пользователь берётся из authz.WithUserID, установленного middleware сессии.
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees/{treeId}/events", h.List)
	mux.HandleFunc("POST "+base+"/trees/{treeId}/events", h.Create)
	mux.HandleFunc("GET "+base+"/events/{eventId}", h.Get)
	mux.HandleFunc("PATCH "+base+"/events/{eventId}", h.Update)
	mux.HandleFunc("DELETE "+base+"/events/{eventId}", h.Delete)
	mux.HandleFunc("POST "+base+"/events/{eventId}/participants", h.AddParticipant)
	mux.HandleFunc("DELETE "+base+"/events/{eventId}/participants", h.RemoveParticipant)
	mux.HandleFunc("GET "+base+"/persons/{personId}/events", h.ListForPerson)
}

// eventJSON — представление события в ответах API.
type eventJSON struct {
	ID          uuid.UUID `json:"id"`
	TreeID      uuid.UUID `json:"treeId"`
	Kind        string    `json:"kind"`
	CustomKind  string    `json:"customKind,omitempty"`
	PlaceText   string    `json:"placeText,omitempty"`
	Description string    `json:"description,omitempty"`
	Date        *dateJSON `json:"date,omitempty"`
	Version     int64     `json:"version"`
}

// dateJSON — дата события: исходная строка, точность, календарь и границы.
type dateJSON struct {
	Raw       string  `json:"raw"`
	Calendar  string  `json:"calendar"`
	Precision string  `json:"precision"`
	Qualifier string  `json:"qualifier"`
	Earliest  *string `json:"earliest,omitempty"`
	Latest    *string `json:"latest,omitempty"`
	Comment   string  `json:"comment,omitempty"`
}

// participantJSON — участник события в ответах API.
type participantJSON struct {
	PersonID uuid.UUID `json:"personId"`
	Role     string    `json:"role"`
	Position int       `json:"position"`
}

type eventListJSON struct {
	Events []eventJSON `json:"events"`
}

type eventDetailJSON struct {
	Event        eventJSON         `json:"event"`
	Participants []participantJSON `json:"participants"`
}

// eventRequest — тело создания и правки события. Участники читаются только при
// создании; дальше ими управляют отдельные маршруты.
type eventRequest struct {
	Kind         string               `json:"kind"`
	CustomKind   string               `json:"customKind"`
	Date         *dateRequest         `json:"date"`
	PlaceText    string               `json:"placeText"`
	Description  string               `json:"description"`
	Participants []participantRequest `json:"participants"`
}

// dateRequest — дата в запросе: границы — строки YYYY-MM-DD или RFC 3339.
type dateRequest struct {
	Raw       string  `json:"raw"`
	Calendar  string  `json:"calendar"`
	Precision string  `json:"precision"`
	Qualifier string  `json:"qualifier"`
	Earliest  *string `json:"earliest"`
	Latest    *string `json:"latest"`
}

// participantRequest — участник события.
type participantRequest struct {
	PersonID uuid.UUID `json:"personId"`
	Role     string    `json:"role"`
	Position int       `json:"position"`
}

// List обрабатывает GET /trees/{treeId}/events.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	limit, err := queryInt(r, "limit", DefaultLimit)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "limit должен быть неотрицательным числом")
		return
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "offset должен быть неотрицательным числом")
		return
	}
	kind := strings.TrimSpace(r.URL.Query().Get("kind"))

	list, err := h.Service.List(r.Context(), userID, treeID, kind, limit, offset)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := eventListJSON{Events: make([]eventJSON, 0, len(list))}
	for _, event := range list {
		body.Events = append(body.Events, toEventJSON(event))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// personEvents — необязательное расширение сервиса событий: выборка событий
// конкретной персоны. Обработчик проверяет интерфейс, чтобы тестовые фейки без
// метода продолжали работать.
type personEvents interface {
	ListForPerson(ctx context.Context, userID, personID uuid.UUID, limit, offset int) ([]Event, error)
}

// ListForPerson обрабатывает GET /persons/{personId}/events.
func (h *Handler) ListForPerson(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	personID, ok := pathUUID(w, r, "personId")
	if !ok {
		return
	}
	service, ok := h.Service.(personEvents)
	if !ok {
		httpx.WriteError(w, http.StatusNotImplemented, "internal_error", "выборка событий персоны не поддерживается")
		return
	}
	limit, err := queryInt(r, "limit", DefaultLimit)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "limit должен быть неотрицательным числом")
		return
	}
	offset, err := queryInt(r, "offset", 0)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "offset должен быть неотрицательным числом")
		return
	}

	list, err := service.ListForPerson(r.Context(), userID, personID, limit, offset)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := eventListJSON{Events: make([]eventJSON, 0, len(list))}
	for _, event := range list {
		body.Events = append(body.Events, toEventJSON(event))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// Create обрабатывает POST /trees/{treeId}/events.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	var req eventRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	input, participants, ok := convertEventRequest(w, req)
	if !ok {
		return
	}

	event, err := h.Service.Create(r.Context(), userID, treeID, input, participants)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toEventJSON(event))
}

// Get обрабатывает GET /events/{eventId}.
func (h *Handler) Get(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	eventID, ok := pathUUID(w, r, "eventId")
	if !ok {
		return
	}

	event, participants, err := h.Service.Get(r.Context(), userID, eventID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := eventDetailJSON{
		Event:        toEventJSON(event),
		Participants: make([]participantJSON, 0, len(participants)),
	}
	for _, participant := range participants {
		body.Participants = append(body.Participants, toParticipantJSON(participant))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// Update обрабатывает PATCH /events/{eventId}.
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	eventID, ok := pathUUID(w, r, "eventId")
	if !ok {
		return
	}
	var req eventRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	input, _, ok := convertEventRequest(w, req)
	if !ok {
		return
	}

	event, err := h.Service.Update(r.Context(), userID, eventID, input)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toEventJSON(event))
}

// Delete обрабатывает DELETE /events/{eventId}.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	eventID, ok := pathUUID(w, r, "eventId")
	if !ok {
		return
	}
	if err := h.Service.Delete(r.Context(), userID, eventID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// AddParticipant обрабатывает POST /events/{eventId}/participants.
func (h *Handler) AddParticipant(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	eventID, ok := pathUUID(w, r, "eventId")
	if !ok {
		return
	}
	var req participantRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.PersonID == uuid.Nil || strings.TrimSpace(req.Role) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "нужны personId и role")
		return
	}

	participant, err := h.Service.AddParticipant(r.Context(), userID, eventID, ParticipantInput{
		PersonID: req.PersonID,
		Role:     req.Role,
		Position: req.Position,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toParticipantJSON(participant))
}

// RemoveParticipant обрабатывает DELETE /events/{eventId}/participants.
// Пара «персона + роль» берётся из query (personId, role) или из JSON-тела
// {personId, role}: маршрут коллекции не содержит отдельных идентификаторов.
func (h *Handler) RemoveParticipant(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	eventID, ok := pathUUID(w, r, "eventId")
	if !ok {
		return
	}
	personID, role, ok := participantTarget(w, r)
	if !ok {
		return
	}
	if err := h.Service.RemoveParticipant(r.Context(), userID, eventID, personID, role); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// participantTarget разбирает цель удаления участника: query-параметры, а если
// их нет — JSON-тело запроса.
func participantTarget(w http.ResponseWriter, r *http.Request) (uuid.UUID, string, bool) {
	personRaw := strings.TrimSpace(r.URL.Query().Get("personId"))
	role := strings.TrimSpace(r.URL.Query().Get("role"))
	if personRaw != "" {
		personID, err := uuid.Parse(personRaw)
		if err != nil || personID == uuid.Nil {
			httpx.WriteError(w, http.StatusBadRequest, "validation_error", "некорректный personId")
			return uuid.Nil, "", false
		}
		if role == "" {
			httpx.WriteError(w, http.StatusBadRequest, "validation_error", "не указана роль участника")
			return uuid.Nil, "", false
		}
		return personID, role, true
	}
	var req participantRequest
	if !decodeJSON(w, r, &req) {
		return uuid.Nil, "", false
	}
	if req.PersonID == uuid.Nil || strings.TrimSpace(req.Role) == "" {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "нужны personId и role")
		return uuid.Nil, "", false
	}
	return req.PersonID, strings.TrimSpace(req.Role), true
}

// convertEventRequest переводит тело запроса в доменные значения. false —
// ответ об ошибке уже записан.
func convertEventRequest(w http.ResponseWriter, req eventRequest) (EventInput, []ParticipantInput, bool) {
	date, err := convertDate(req.Date)
	if err != nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", err.Error())
		return EventInput{}, nil, false
	}
	input := EventInput{
		Kind:        req.Kind,
		CustomKind:  req.CustomKind,
		Date:        date,
		PlaceText:   req.PlaceText,
		Description: req.Description,
	}
	participants := make([]ParticipantInput, 0, len(req.Participants))
	for _, participant := range req.Participants {
		participants = append(participants, ParticipantInput{
			PersonID: participant.PersonID,
			Role:     participant.Role,
			Position: participant.Position,
		})
	}
	return input, participants, true
}

// convertDate переводит дату запроса в dateexpr.Input.
func convertDate(req *dateRequest) (*dateexpr.Input, error) {
	if req == nil {
		return nil, nil
	}
	earliest, err := parseDateValue(req.Earliest)
	if err != nil {
		return nil, fmt.Errorf("earliest должен быть датой YYYY-MM-DD или RFC 3339")
	}
	latest, err := parseDateValue(req.Latest)
	if err != nil {
		return nil, fmt.Errorf("latest должен быть датой YYYY-MM-DD или RFC 3339")
	}
	return &dateexpr.Input{
		Raw:       req.Raw,
		Calendar:  req.Calendar,
		Precision: req.Precision,
		Qualifier: req.Qualifier,
		Earliest:  earliest,
		Latest:    latest,
	}, nil
}

// parseDateValue разбирает необязательную дату запроса.
func parseDateValue(raw *string) (*time.Time, error) {
	if raw == nil {
		return nil, nil
	}
	value := strings.TrimSpace(*raw)
	if value == "" {
		return nil, nil
	}
	for _, layout := range []string{"2006-01-02", time.RFC3339, "2006-01-02T15:04:05"} {
		parsed, err := time.Parse(layout, value)
		if err == nil {
			return &parsed, nil
		}
	}
	return nil, fmt.Errorf("некорректная дата %q", value)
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

// queryInt читает необязательный целый параметр запроса.
func queryInt(r *http.Request, name string, fallback int) (int, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < 0 {
		return 0, fmt.Errorf("query %s: %q", name, raw)
	}
	return value, nil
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
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "проверьте параметры события")
	case errors.Is(err, ErrNotFound):
		httpx.WriteError(w, http.StatusNotFound, "not_found", "событие не найдено")
	case errors.Is(err, ErrForbidden):
		httpx.WriteError(w, http.StatusForbidden, "forbidden", "недостаточно прав")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
	}
}

// toEventJSON переводит доменное событие в представление API.
func toEventJSON(event Event) eventJSON {
	return eventJSON{
		ID:          event.ID,
		TreeID:      event.TreeID,
		Kind:        event.Kind,
		CustomKind:  event.CustomKind,
		PlaceText:   event.PlaceText,
		Description: event.Description,
		Date:        toDateJSON(event.Date),
		Version:     event.Version,
	}
}

// toDateJSON переводит дату события в представление API.
func toDateJSON(date *dateexpr.Expression) *dateJSON {
	if date == nil {
		return nil
	}
	return &dateJSON{
		Raw:       date.Raw,
		Calendar:  date.Calendar,
		Precision: date.Precision,
		Qualifier: date.Qualifier,
		Earliest:  formatDate(date.Earliest),
		Latest:    formatDate(date.Latest),
		Comment:   date.Comment,
	}
}

// formatDate печатает необязательную дату как YYYY-MM-DD.
func formatDate(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := value.Format("2006-01-02")
	return &formatted
}

// toParticipantJSON переводит участника в представление API.
func toParticipantJSON(participant Participant) participantJSON {
	return participantJSON{
		PersonID: participant.PersonID,
		Role:     participant.Role,
		Position: participant.Position,
	}
}
