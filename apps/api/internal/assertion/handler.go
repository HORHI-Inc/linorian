package assertion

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

// maxRequestBody — верхняя граница тела JSON-запроса assertion API.
const maxRequestBody = 1 << 20

// ServiceAPI — операции сервиса утверждений, нужные HTTP-слою. Интерфейс
// позволяет подменять сервис в тестах обработчика.
type ServiceAPI interface {
	Create(ctx context.Context, actorID, treeID uuid.UUID, in Input) (Assertion, error)
	Get(ctx context.Context, userID, assertionID uuid.UUID) (Assertion, error)
	List(ctx context.Context, userID, treeID uuid.UUID, subjectType string, subjectID uuid.UUID) ([]Assertion, error)
	Update(ctx context.Context, actorID, assertionID uuid.UUID, in UpdateInput) (Assertion, error)
	Delete(ctx context.Context, actorID, assertionID uuid.UUID) error
	Evidence(ctx context.Context, userID, assertionID uuid.UUID) ([]Evidence, error)
	AddEvidence(ctx context.Context, actorID, assertionID, citationID uuid.UUID, direction, note string) (Evidence, error)
	RemoveEvidence(ctx context.Context, actorID, assertionID, citationID uuid.UUID, direction string) error
}

// Handler — HTTP-обработчики утверждений и доказательств.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса утверждений.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты утверждений на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
// Пользователь берётся из authz.WithUserID, установленного middleware сессии.
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees/{treeId}/assertions", h.ListAssertions)
	mux.HandleFunc("POST "+base+"/trees/{treeId}/assertions", h.CreateAssertion)
	mux.HandleFunc("GET "+base+"/assertions/{assertionId}", h.GetAssertion)
	mux.HandleFunc("PATCH "+base+"/assertions/{assertionId}", h.UpdateAssertion)
	mux.HandleFunc("DELETE "+base+"/assertions/{assertionId}", h.DeleteAssertion)
	mux.HandleFunc("GET "+base+"/assertions/{assertionId}/evidence", h.ListEvidence)
	mux.HandleFunc("POST "+base+"/assertions/{assertionId}/evidence", h.AddEvidence)
	mux.HandleFunc("DELETE "+base+"/assertions/{assertionId}/evidence/{citationId}", h.RemoveEvidence)
}

// assertionJSON — представление утверждения в ответах API.
type assertionJSON struct {
	ID           uuid.UUID       `json:"id"`
	TreeID       uuid.UUID       `json:"treeId"`
	SubjectType  string          `json:"subjectType"`
	SubjectID    uuid.UUID       `json:"subjectId"`
	Predicate    string          `json:"predicate"`
	Value        json.RawMessage `json:"value"`
	DisplayText  string          `json:"displayText"`
	Status       string          `json:"status"`
	AuthorUserID *uuid.UUID      `json:"authorUserId"`
	Version      int64           `json:"version"`
}

// evidenceJSON — доказательство утверждения в ответах API.
type evidenceJSON struct {
	AssertionID uuid.UUID `json:"assertionId"`
	CitationID  uuid.UUID `json:"citationId"`
	Direction   string    `json:"direction"`
	Note        string    `json:"note"`
}

type assertionEnvelope struct {
	Assertion assertionJSON `json:"assertion"`
}

type assertionDetail struct {
	Assertion assertionJSON  `json:"assertion"`
	Evidence  []evidenceJSON `json:"evidence"`
}

type assertionList struct {
	Assertions []assertionJSON `json:"assertions"`
}

type evidenceEnvelope struct {
	Evidence evidenceJSON `json:"evidence"`
}

type evidenceList struct {
	Evidence []evidenceJSON `json:"evidence"`
}

// createAssertionRequest — тело POST /trees/{treeId}/assertions.
type createAssertionRequest struct {
	SubjectType string          `json:"subjectType"`
	SubjectID   uuid.UUID       `json:"subjectId"`
	Predicate   string          `json:"predicate"`
	Value       json.RawMessage `json:"value"`
	DisplayText string          `json:"displayText"`
	Status      string          `json:"status"`
}

// updateAssertionRequest — тело PATCH /assertions/{assertionId}. Поля
// заменяются целиком; субъект не меняется. version — ожидаемая версия для
// оптимистичной блокировки (0 — без проверки).
type updateAssertionRequest struct {
	Predicate   string          `json:"predicate"`
	Value       json.RawMessage `json:"value"`
	DisplayText string          `json:"displayText"`
	Status      string          `json:"status"`
	Version     int64           `json:"version"`
}

// addEvidenceRequest — тело POST /assertions/{assertionId}/evidence.
type addEvidenceRequest struct {
	CitationID uuid.UUID `json:"citationId"`
	Direction  string    `json:"direction"`
	Note       string    `json:"note"`
}

// ListAssertions обрабатывает GET /trees/{treeId}/assertions с необязательным
// фильтром ?subjectType=&subjectId=.
func (h *Handler) ListAssertions(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	subjectType := strings.TrimSpace(r.URL.Query().Get("subjectType"))
	subjectID, ok := queryUUID(w, r, "subjectId")
	if !ok {
		return
	}

	items, err := h.Service.List(r.Context(), userID, treeID, subjectType, subjectID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := assertionList{Assertions: make([]assertionJSON, 0, len(items))}
	for _, item := range items {
		body.Assertions = append(body.Assertions, toAssertionJSON(item))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// CreateAssertion обрабатывает POST /trees/{treeId}/assertions.
func (h *Handler) CreateAssertion(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	var req createAssertionRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	created, err := h.Service.Create(r.Context(), userID, treeID, Input{
		SubjectType: req.SubjectType,
		SubjectID:   req.SubjectID,
		Predicate:   req.Predicate,
		Value:       req.Value,
		DisplayText: req.DisplayText,
		Status:      req.Status,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, assertionEnvelope{Assertion: toAssertionJSON(created)})
}

// GetAssertion обрабатывает GET /assertions/{assertionId}: утверждение и его
// доказательства одним ответом.
func (h *Handler) GetAssertion(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	assertionID, ok := pathUUID(w, r, "assertionId")
	if !ok {
		return
	}

	item, err := h.Service.Get(r.Context(), userID, assertionID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	evidence, err := h.Service.Evidence(r.Context(), userID, assertionID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := assertionDetail{
		Assertion: toAssertionJSON(item),
		Evidence:  make([]evidenceJSON, 0, len(evidence)),
	}
	for _, e := range evidence {
		body.Evidence = append(body.Evidence, toEvidenceJSON(e))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// UpdateAssertion обрабатывает PATCH /assertions/{assertionId}.
func (h *Handler) UpdateAssertion(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	assertionID, ok := pathUUID(w, r, "assertionId")
	if !ok {
		return
	}
	var req updateAssertionRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	updated, err := h.Service.Update(r.Context(), userID, assertionID, UpdateInput{
		Predicate:   req.Predicate,
		Value:       req.Value,
		DisplayText: req.DisplayText,
		Status:      req.Status,
		Version:     req.Version,
	})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, assertionEnvelope{Assertion: toAssertionJSON(updated)})
}

// DeleteAssertion обрабатывает DELETE /assertions/{assertionId}.
func (h *Handler) DeleteAssertion(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	assertionID, ok := pathUUID(w, r, "assertionId")
	if !ok {
		return
	}

	if err := h.Service.Delete(r.Context(), userID, assertionID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListEvidence обрабатывает GET /assertions/{assertionId}/evidence.
func (h *Handler) ListEvidence(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	assertionID, ok := pathUUID(w, r, "assertionId")
	if !ok {
		return
	}

	items, err := h.Service.Evidence(r.Context(), userID, assertionID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := evidenceList{Evidence: make([]evidenceJSON, 0, len(items))}
	for _, item := range items {
		body.Evidence = append(body.Evidence, toEvidenceJSON(item))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// AddEvidence обрабатывает POST /assertions/{assertionId}/evidence.
func (h *Handler) AddEvidence(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	assertionID, ok := pathUUID(w, r, "assertionId")
	if !ok {
		return
	}
	var req addEvidenceRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	created, err := h.Service.AddEvidence(r.Context(), userID, assertionID,
		req.CitationID, req.Direction, req.Note)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, evidenceEnvelope{Evidence: toEvidenceJSON(created)})
}

// RemoveEvidence обрабатывает
// DELETE /assertions/{assertionId}/evidence/{citationId}?direction=.
func (h *Handler) RemoveEvidence(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	assertionID, ok := pathUUID(w, r, "assertionId")
	if !ok {
		return
	}
	citationID, ok := pathUUID(w, r, "citationId")
	if !ok {
		return
	}
	direction := strings.TrimSpace(r.URL.Query().Get("direction"))

	if err := h.Service.RemoveEvidence(r.Context(), userID, assertionID, citationID, direction); err != nil {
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

// queryUUID разбирает необязательный UUID из параметра запроса. Пустая строка
// означает «фильтр не задан» — это uuid.Nil без ошибки.
func queryUUID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	raw := strings.TrimSpace(r.URL.Query().Get(name))
	if raw == "" {
		return uuid.Nil, true
	}
	id, err := uuid.Parse(raw)
	if err != nil || id == uuid.Nil {
		httpx.WriteError(w, http.StatusBadRequest, "validation_error", "некорректный идентификатор в параметре запроса")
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
			"утверждение изменено другим пользователем, перечитайте данные")
	case errors.Is(err, ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "conflict", "такая запись уже существует")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
	}
}

// toAssertionJSON переводит доменное утверждение в представление API.
func toAssertionJSON(item Assertion) assertionJSON {
	return assertionJSON{
		ID:           item.ID,
		TreeID:       item.TreeID,
		SubjectType:  item.SubjectType,
		SubjectID:    item.SubjectID,
		Predicate:    item.Predicate,
		Value:        item.Value,
		DisplayText:  item.DisplayText,
		Status:       item.Status,
		AuthorUserID: item.AuthorUserID,
		Version:      item.Version,
	}
}

// toEvidenceJSON переводит доказательство в представление API.
func toEvidenceJSON(item Evidence) evidenceJSON {
	return evidenceJSON{
		AssertionID: item.AssertionID,
		CitationID:  item.CitationID,
		Direction:   item.Direction,
		Note:        item.Note,
	}
}
