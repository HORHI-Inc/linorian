package source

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

// maxRequestBody — верхняя граница тела JSON-запроса API источников.
const maxRequestBody = 1 << 20

// ServiceAPI — операции сервиса источников, нужные HTTP-слою. Интерфейс
// позволяет подменять сервис в тестах обработчика.
type ServiceAPI interface {
	CreateRepository(ctx context.Context, actorID, treeID uuid.UUID, in RepositoryInput) (Repository, error)
	GetRepository(ctx context.Context, userID, repositoryID uuid.UUID) (Repository, error)
	ListRepositories(ctx context.Context, userID, treeID uuid.UUID) ([]Repository, error)
	UpdateRepository(ctx context.Context, actorID, repositoryID uuid.UUID, in RepositoryInput) (Repository, error)
	DeleteRepository(ctx context.Context, actorID, repositoryID uuid.UUID) error

	CreateSource(ctx context.Context, actorID, treeID uuid.UUID, in SourceInput) (Source, error)
	GetSource(ctx context.Context, userID, sourceID uuid.UUID) (Source, error)
	ListSources(ctx context.Context, userID, treeID uuid.UUID) ([]Source, error)
	SearchSources(ctx context.Context, userID, treeID uuid.UUID, query string) ([]Source, error)
	UpdateSource(ctx context.Context, actorID, sourceID uuid.UUID, in SourceInput) (Source, error)
	DeleteSource(ctx context.Context, actorID, sourceID uuid.UUID) error

	CreateCitation(ctx context.Context, actorID, sourceID uuid.UUID, in CitationInput) (Citation, error)
	GetCitation(ctx context.Context, userID, citationID uuid.UUID) (Citation, error)
	ListCitations(ctx context.Context, userID, sourceID uuid.UUID) ([]Citation, error)
	UpdateCitation(ctx context.Context, actorID, citationID uuid.UUID, in CitationInput) (Citation, error)
	DeleteCitation(ctx context.Context, actorID, citationID uuid.UUID) error
}

// Handler — HTTP-обработчики архивов, источников и цитат.
type Handler struct {
	Service ServiceAPI
}

// NewHandler создаёт обработчик поверх сервиса источников.
func NewHandler(service ServiceAPI) *Handler {
	return &Handler{Service: service}
}

// Register вешает маршруты источников на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
// Пользователь берётся из authz.WithUserID, установленного middleware сессии.
func (h *Handler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")

	mux.HandleFunc("GET "+base+"/trees/{treeId}/repositories", h.ListRepositories)
	mux.HandleFunc("POST "+base+"/trees/{treeId}/repositories", h.CreateRepository)
	mux.HandleFunc("GET "+base+"/repositories/{repositoryId}", h.GetRepository)
	mux.HandleFunc("PATCH "+base+"/repositories/{repositoryId}", h.UpdateRepository)
	mux.HandleFunc("DELETE "+base+"/repositories/{repositoryId}", h.DeleteRepository)

	mux.HandleFunc("GET "+base+"/trees/{treeId}/sources", h.ListSources)
	mux.HandleFunc("POST "+base+"/trees/{treeId}/sources", h.CreateSource)
	mux.HandleFunc("GET "+base+"/sources/{sourceId}", h.GetSource)
	mux.HandleFunc("PATCH "+base+"/sources/{sourceId}", h.UpdateSource)
	mux.HandleFunc("DELETE "+base+"/sources/{sourceId}", h.DeleteSource)

	mux.HandleFunc("GET "+base+"/sources/{sourceId}/citations", h.ListCitations)
	mux.HandleFunc("POST "+base+"/sources/{sourceId}/citations", h.CreateCitation)
	mux.HandleFunc("GET "+base+"/citations/{citationId}", h.GetCitation)
	mux.HandleFunc("PATCH "+base+"/citations/{citationId}", h.UpdateCitation)
	mux.HandleFunc("DELETE "+base+"/citations/{citationId}", h.DeleteCitation)
}

// repositoryJSON — единица хранения в ответах API.
type repositoryJSON struct {
	ID            uuid.UUID  `json:"id"`
	TreeID        uuid.UUID  `json:"treeId"`
	ParentID      *uuid.UUID `json:"parentId"`
	Kind          string     `json:"kind"`
	Name          string     `json:"name"`
	ReferenceCode string     `json:"referenceCode"`
	PlaceID       *uuid.UUID `json:"placeId"`
	Notes         string     `json:"notes"`
	Version       int64      `json:"version,omitempty"`
}

// sourceJSON — источник в ответах API.
type sourceJSON struct {
	ID               uuid.UUID  `json:"id"`
	TreeID           uuid.UUID  `json:"treeId"`
	RepositoryID     *uuid.UUID `json:"repositoryId"`
	Kind             string     `json:"kind"`
	Title            string     `json:"title"`
	Author           string     `json:"author"`
	Publication      string     `json:"publication"`
	Year             *int       `json:"year"`
	URL              string     `json:"url"`
	ArchiveReference string     `json:"archiveReference"`
	License          string     `json:"license"`
	AccessTerms      string     `json:"accessTerms"`
	Notes            string     `json:"notes"`
	Version          int64      `json:"version,omitempty"`
}

// citationJSON — цитата в ответах API. Fragment отдаётся как исходный JSON
// (json.RawMessage), nil кодируется в null.
type citationJSON struct {
	ID             uuid.UUID       `json:"id"`
	TreeID         uuid.UUID       `json:"treeId"`
	SourceID       uuid.UUID       `json:"sourceId"`
	Page           string          `json:"page"`
	Sheet          string          `json:"sheet"`
	Quote          string          `json:"quote"`
	Interpretation string          `json:"interpretation"`
	Fragment       json.RawMessage `json:"fragment"`
	Version        int64           `json:"version,omitempty"`
}

type repositoryListJSON struct {
	Repositories []repositoryJSON `json:"repositories"`
}

type sourceListJSON struct {
	Sources []sourceJSON `json:"sources"`
}

type citationListJSON struct {
	Citations []citationJSON `json:"citations"`
}

// repositoryRequest — тело POST /trees/{treeId}/repositories и PATCH
// /repositories/{repositoryId}. PATCH заменяет поля целиком.
type repositoryRequest struct {
	ParentID      *uuid.UUID `json:"parentId"`
	Kind          string     `json:"kind"`
	Name          string     `json:"name"`
	ReferenceCode string     `json:"referenceCode"`
	PlaceID       *uuid.UUID `json:"placeId"`
	Notes         string     `json:"notes"`
}

// sourceRequest — тело POST /trees/{treeId}/sources и PATCH /sources/{sourceId}.
// PATCH заменяет поля целиком.
type sourceRequest struct {
	RepositoryID     *uuid.UUID `json:"repositoryId"`
	Kind             string     `json:"kind"`
	Title            string     `json:"title"`
	Author           string     `json:"author"`
	Publication      string     `json:"publication"`
	Year             *int       `json:"year"`
	URL              string     `json:"url"`
	ArchiveReference string     `json:"archiveReference"`
	License          string     `json:"license"`
	AccessTerms      string     `json:"accessTerms"`
	Notes            string     `json:"notes"`
}

// citationRequest — тело POST /sources/{sourceId}/citations и PATCH
// /citations/{citationId}. PATCH заменяет поля целиком.
type citationRequest struct {
	Page           string          `json:"page"`
	Sheet          string          `json:"sheet"`
	Quote          string          `json:"quote"`
	Interpretation string          `json:"interpretation"`
	Fragment       json.RawMessage `json:"fragment"`
}

// ListRepositories обрабатывает GET /trees/{treeId}/repositories.
func (h *Handler) ListRepositories(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	repositories, err := h.Service.ListRepositories(r.Context(), userID, treeID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := repositoryListJSON{Repositories: make([]repositoryJSON, 0, len(repositories))}
	for _, repository := range repositories {
		body.Repositories = append(body.Repositories, toRepositoryJSON(repository))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// CreateRepository обрабатывает POST /trees/{treeId}/repositories.
func (h *Handler) CreateRepository(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	var req repositoryRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	repository, err := h.Service.CreateRepository(r.Context(), userID, treeID,
		RepositoryInput{
			ParentID:      req.ParentID,
			Kind:          req.Kind,
			Name:          req.Name,
			ReferenceCode: req.ReferenceCode,
			PlaceID:       req.PlaceID,
			Notes:         req.Notes,
		})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toRepositoryJSON(repository))
}

// GetRepository обрабатывает GET /repositories/{repositoryId}.
func (h *Handler) GetRepository(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	repositoryID, ok := pathUUID(w, r, "repositoryId")
	if !ok {
		return
	}

	repository, err := h.Service.GetRepository(r.Context(), userID, repositoryID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toRepositoryJSON(repository))
}

// UpdateRepository обрабатывает PATCH /repositories/{repositoryId}.
func (h *Handler) UpdateRepository(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	repositoryID, ok := pathUUID(w, r, "repositoryId")
	if !ok {
		return
	}
	var req repositoryRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	repository, err := h.Service.UpdateRepository(r.Context(), userID, repositoryID,
		RepositoryInput{
			ParentID:      req.ParentID,
			Kind:          req.Kind,
			Name:          req.Name,
			ReferenceCode: req.ReferenceCode,
			PlaceID:       req.PlaceID,
			Notes:         req.Notes,
		})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toRepositoryJSON(repository))
}

// DeleteRepository обрабатывает DELETE /repositories/{repositoryId}.
func (h *Handler) DeleteRepository(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	repositoryID, ok := pathUUID(w, r, "repositoryId")
	if !ok {
		return
	}

	if err := h.Service.DeleteRepository(r.Context(), userID, repositoryID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListSources обрабатывает GET /trees/{treeId}/sources. Необязательный
// параметр ?q= фильтрует источники по названию (спека EP-007 §5).
func (h *Handler) ListSources(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}

	query := strings.TrimSpace(r.URL.Query().Get("q"))
	var (
		sources []Source
		err     error
	)
	if query == "" {
		sources, err = h.Service.ListSources(r.Context(), userID, treeID)
	} else {
		sources, err = h.Service.SearchSources(r.Context(), userID, treeID, query)
	}
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := sourceListJSON{Sources: make([]sourceJSON, 0, len(sources))}
	for _, item := range sources {
		body.Sources = append(body.Sources, toSourceJSON(item))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// CreateSource обрабатывает POST /trees/{treeId}/sources.
func (h *Handler) CreateSource(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	treeID, ok := pathUUID(w, r, "treeId")
	if !ok {
		return
	}
	var req sourceRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	created, err := h.Service.CreateSource(r.Context(), userID, treeID, toSourceInput(req))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toSourceJSON(created))
}

// GetSource обрабатывает GET /sources/{sourceId}.
func (h *Handler) GetSource(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	sourceID, ok := pathUUID(w, r, "sourceId")
	if !ok {
		return
	}

	found, err := h.Service.GetSource(r.Context(), userID, sourceID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toSourceJSON(found))
}

// UpdateSource обрабатывает PATCH /sources/{sourceId}.
func (h *Handler) UpdateSource(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	sourceID, ok := pathUUID(w, r, "sourceId")
	if !ok {
		return
	}
	var req sourceRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	updated, err := h.Service.UpdateSource(r.Context(), userID, sourceID, toSourceInput(req))
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toSourceJSON(updated))
}

// DeleteSource обрабатывает DELETE /sources/{sourceId}.
func (h *Handler) DeleteSource(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	sourceID, ok := pathUUID(w, r, "sourceId")
	if !ok {
		return
	}

	if err := h.Service.DeleteSource(r.Context(), userID, sourceID); err != nil {
		writeServiceError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// ListCitations обрабатывает GET /sources/{sourceId}/citations.
func (h *Handler) ListCitations(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	sourceID, ok := pathUUID(w, r, "sourceId")
	if !ok {
		return
	}

	citations, err := h.Service.ListCitations(r.Context(), userID, sourceID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	body := citationListJSON{Citations: make([]citationJSON, 0, len(citations))}
	for _, citation := range citations {
		body.Citations = append(body.Citations, toCitationJSON(citation))
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// CreateCitation обрабатывает POST /sources/{sourceId}/citations.
func (h *Handler) CreateCitation(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	sourceID, ok := pathUUID(w, r, "sourceId")
	if !ok {
		return
	}
	var req citationRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	created, err := h.Service.CreateCitation(r.Context(), userID, sourceID,
		CitationInput{
			Page:           req.Page,
			Sheet:          req.Sheet,
			Quote:          req.Quote,
			Interpretation: req.Interpretation,
			Fragment:       req.Fragment,
		})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusCreated, toCitationJSON(created))
}

// GetCitation обрабатывает GET /citations/{citationId}.
func (h *Handler) GetCitation(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	citationID, ok := pathUUID(w, r, "citationId")
	if !ok {
		return
	}

	found, err := h.Service.GetCitation(r.Context(), userID, citationID)
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toCitationJSON(found))
}

// UpdateCitation обрабатывает PATCH /citations/{citationId}.
func (h *Handler) UpdateCitation(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	citationID, ok := pathUUID(w, r, "citationId")
	if !ok {
		return
	}
	var req citationRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	updated, err := h.Service.UpdateCitation(r.Context(), userID, citationID,
		CitationInput{
			Page:           req.Page,
			Sheet:          req.Sheet,
			Quote:          req.Quote,
			Interpretation: req.Interpretation,
			Fragment:       req.Fragment,
		})
	if err != nil {
		writeServiceError(w, err)
		return
	}
	httpx.WriteJSON(w, http.StatusOK, toCitationJSON(updated))
}

// DeleteCitation обрабатывает DELETE /citations/{citationId}.
func (h *Handler) DeleteCitation(w http.ResponseWriter, r *http.Request) {
	userID, ok := authUser(w, r)
	if !ok {
		return
	}
	citationID, ok := pathUUID(w, r, "citationId")
	if !ok {
		return
	}

	if err := h.Service.DeleteCitation(r.Context(), userID, citationID); err != nil {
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
	case errors.Is(err, ErrConflict):
		httpx.WriteError(w, http.StatusConflict, "conflict", "такая запись уже существует")
	default:
		httpx.WriteError(w, http.StatusInternalServerError, "internal_error", "внутренняя ошибка сервера")
	}
}

// toSourceInput переводит тело запроса в доменный вход источника.
func toSourceInput(req sourceRequest) SourceInput {
	return SourceInput{
		RepositoryID:     req.RepositoryID,
		Kind:             req.Kind,
		Title:            req.Title,
		Author:           req.Author,
		Publication:      req.Publication,
		Year:             req.Year,
		URL:              req.URL,
		ArchiveReference: req.ArchiveReference,
		License:          req.License,
		AccessTerms:      req.AccessTerms,
		Notes:            req.Notes,
	}
}

// toRepositoryJSON переводит доменную единицу хранения в представление API.
func toRepositoryJSON(repository Repository) repositoryJSON {
	return repositoryJSON{
		ID:            repository.ID,
		TreeID:        repository.TreeID,
		ParentID:      repository.ParentID,
		Kind:          repository.Kind,
		Name:          repository.Name,
		ReferenceCode: repository.ReferenceCode,
		PlaceID:       repository.PlaceID,
		Notes:         repository.Notes,
		Version:       repository.Version,
	}
}

// toSourceJSON переводит доменный источник в представление API.
func toSourceJSON(source Source) sourceJSON {
	return sourceJSON{
		ID:               source.ID,
		TreeID:           source.TreeID,
		RepositoryID:     source.RepositoryID,
		Kind:             source.Kind,
		Title:            source.Title,
		Author:           source.Author,
		Publication:      source.Publication,
		Year:             source.Year,
		URL:              source.URL,
		ArchiveReference: source.ArchiveReference,
		License:          source.License,
		AccessTerms:      source.AccessTerms,
		Notes:            source.Notes,
		Version:          source.Version,
	}
}

// toCitationJSON переводит доменную цитату в представление API.
func toCitationJSON(citation Citation) citationJSON {
	return citationJSON{
		ID:             citation.ID,
		TreeID:         citation.TreeID,
		SourceID:       citation.SourceID,
		Page:           citation.Page,
		Sheet:          citation.Sheet,
		Quote:          citation.Quote,
		Interpretation: citation.Interpretation,
		Fragment:       citation.Fragment,
		Version:        citation.Version,
	}
}
