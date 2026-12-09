package source_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/source"
	"github.com/google/uuid"
)

var errUnexpectedCall = errors.New("fake: неожиданный вызов сервиса")

// fakeService реализует source.ServiceAPI; незаданный метод считается ошибкой.
type fakeService struct {
	createRepositoryFn func(ctx context.Context, actorID, treeID uuid.UUID, in source.RepositoryInput) (source.Repository, error)
	getRepositoryFn    func(ctx context.Context, userID, repositoryID uuid.UUID) (source.Repository, error)
	listRepositoriesFn func(ctx context.Context, userID, treeID uuid.UUID) ([]source.Repository, error)
	updateRepositoryFn func(ctx context.Context, actorID, repositoryID uuid.UUID, in source.RepositoryInput) (source.Repository, error)
	deleteRepositoryFn func(ctx context.Context, actorID, repositoryID uuid.UUID) error

	createSourceFn  func(ctx context.Context, actorID, treeID uuid.UUID, in source.SourceInput) (source.Source, error)
	getSourceFn     func(ctx context.Context, userID, sourceID uuid.UUID) (source.Source, error)
	listSourcesFn   func(ctx context.Context, userID, treeID uuid.UUID) ([]source.Source, error)
	searchSourcesFn func(ctx context.Context, userID, treeID uuid.UUID, query string) ([]source.Source, error)
	updateSourceFn  func(ctx context.Context, actorID, sourceID uuid.UUID, in source.SourceInput) (source.Source, error)
	deleteSourceFn  func(ctx context.Context, actorID, sourceID uuid.UUID) error

	createCitationFn func(ctx context.Context, actorID, sourceID uuid.UUID, in source.CitationInput) (source.Citation, error)
	getCitationFn    func(ctx context.Context, userID, citationID uuid.UUID) (source.Citation, error)
	listCitationsFn  func(ctx context.Context, userID, sourceID uuid.UUID) ([]source.Citation, error)
	updateCitationFn func(ctx context.Context, actorID, citationID uuid.UUID, in source.CitationInput) (source.Citation, error)
	deleteCitationFn func(ctx context.Context, actorID, citationID uuid.UUID) error
}

func (f *fakeService) CreateRepository(ctx context.Context, actorID, treeID uuid.UUID, in source.RepositoryInput) (source.Repository, error) {
	if f.createRepositoryFn != nil {
		return f.createRepositoryFn(ctx, actorID, treeID, in)
	}
	return source.Repository{}, errUnexpectedCall
}

func (f *fakeService) GetRepository(ctx context.Context, userID, repositoryID uuid.UUID) (source.Repository, error) {
	if f.getRepositoryFn != nil {
		return f.getRepositoryFn(ctx, userID, repositoryID)
	}
	return source.Repository{}, errUnexpectedCall
}

func (f *fakeService) ListRepositories(ctx context.Context, userID, treeID uuid.UUID) ([]source.Repository, error) {
	if f.listRepositoriesFn != nil {
		return f.listRepositoriesFn(ctx, userID, treeID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) UpdateRepository(ctx context.Context, actorID, repositoryID uuid.UUID, in source.RepositoryInput) (source.Repository, error) {
	if f.updateRepositoryFn != nil {
		return f.updateRepositoryFn(ctx, actorID, repositoryID, in)
	}
	return source.Repository{}, errUnexpectedCall
}

func (f *fakeService) DeleteRepository(ctx context.Context, actorID, repositoryID uuid.UUID) error {
	if f.deleteRepositoryFn != nil {
		return f.deleteRepositoryFn(ctx, actorID, repositoryID)
	}
	return errUnexpectedCall
}

func (f *fakeService) CreateSource(ctx context.Context, actorID, treeID uuid.UUID, in source.SourceInput) (source.Source, error) {
	if f.createSourceFn != nil {
		return f.createSourceFn(ctx, actorID, treeID, in)
	}
	return source.Source{}, errUnexpectedCall
}

func (f *fakeService) GetSource(ctx context.Context, userID, sourceID uuid.UUID) (source.Source, error) {
	if f.getSourceFn != nil {
		return f.getSourceFn(ctx, userID, sourceID)
	}
	return source.Source{}, errUnexpectedCall
}

func (f *fakeService) ListSources(ctx context.Context, userID, treeID uuid.UUID) ([]source.Source, error) {
	if f.listSourcesFn != nil {
		return f.listSourcesFn(ctx, userID, treeID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) SearchSources(ctx context.Context, userID, treeID uuid.UUID, query string) ([]source.Source, error) {
	if f.searchSourcesFn != nil {
		return f.searchSourcesFn(ctx, userID, treeID, query)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) UpdateSource(ctx context.Context, actorID, sourceID uuid.UUID, in source.SourceInput) (source.Source, error) {
	if f.updateSourceFn != nil {
		return f.updateSourceFn(ctx, actorID, sourceID, in)
	}
	return source.Source{}, errUnexpectedCall
}

func (f *fakeService) DeleteSource(ctx context.Context, actorID, sourceID uuid.UUID) error {
	if f.deleteSourceFn != nil {
		return f.deleteSourceFn(ctx, actorID, sourceID)
	}
	return errUnexpectedCall
}

func (f *fakeService) CreateCitation(ctx context.Context, actorID, sourceID uuid.UUID, in source.CitationInput) (source.Citation, error) {
	if f.createCitationFn != nil {
		return f.createCitationFn(ctx, actorID, sourceID, in)
	}
	return source.Citation{}, errUnexpectedCall
}

func (f *fakeService) GetCitation(ctx context.Context, userID, citationID uuid.UUID) (source.Citation, error) {
	if f.getCitationFn != nil {
		return f.getCitationFn(ctx, userID, citationID)
	}
	return source.Citation{}, errUnexpectedCall
}

func (f *fakeService) ListCitations(ctx context.Context, userID, sourceID uuid.UUID) ([]source.Citation, error) {
	if f.listCitationsFn != nil {
		return f.listCitationsFn(ctx, userID, sourceID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) UpdateCitation(ctx context.Context, actorID, citationID uuid.UUID, in source.CitationInput) (source.Citation, error) {
	if f.updateCitationFn != nil {
		return f.updateCitationFn(ctx, actorID, citationID, in)
	}
	return source.Citation{}, errUnexpectedCall
}

func (f *fakeService) DeleteCitation(ctx context.Context, actorID, citationID uuid.UUID) error {
	if f.deleteCitationFn != nil {
		return f.deleteCitationFn(ctx, actorID, citationID)
	}
	return errUnexpectedCall
}

func newHandler(service source.ServiceAPI) http.Handler {
	mux := http.NewServeMux()
	source.NewHandler(service).Register(mux, "/api/v1")
	return mux
}

func doRequest(t *testing.T, handler http.Handler, method, path, body string, userID uuid.UUID) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if userID != uuid.Nil {
		req = req.WithContext(authz.WithUserID(req.Context(), userID))
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorResponse {
	t.Helper()
	var body httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v; тело: %q", err, rec.Body.String())
	}
	return body
}

func TestHandlerRequiresAuth(t *testing.T) {
	entityID := uuid.NewString()
	treeID := uuid.NewString()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"список единиц хранения", http.MethodGet, "/api/v1/trees/" + treeID + "/repositories", ""},
		{"создание единицы хранения", http.MethodPost, "/api/v1/trees/" + treeID + "/repositories", `{}`},
		{"чтение единицы хранения", http.MethodGet, "/api/v1/repositories/" + entityID, ""},
		{"правка единицы хранения", http.MethodPatch, "/api/v1/repositories/" + entityID, `{}`},
		{"удаление единицы хранения", http.MethodDelete, "/api/v1/repositories/" + entityID, ""},
		{"список источников", http.MethodGet, "/api/v1/trees/" + treeID + "/sources", ""},
		{"создание источника", http.MethodPost, "/api/v1/trees/" + treeID + "/sources", `{}`},
		{"чтение источника", http.MethodGet, "/api/v1/sources/" + entityID, ""},
		{"правка источника", http.MethodPatch, "/api/v1/sources/" + entityID, `{}`},
		{"удаление источника", http.MethodDelete, "/api/v1/sources/" + entityID, ""},
		{"список цитат", http.MethodGet, "/api/v1/sources/" + entityID + "/citations", ""},
		{"создание цитаты", http.MethodPost, "/api/v1/sources/" + entityID + "/citations", `{}`},
		{"чтение цитаты", http.MethodGet, "/api/v1/citations/" + entityID, ""},
		{"правка цитаты", http.MethodPatch, "/api/v1/citations/" + entityID, `{}`},
		{"удаление цитаты", http.MethodDelete, "/api/v1/citations/" + entityID, ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, newHandler(&fakeService{}), tt.method, tt.path, tt.body, uuid.Nil)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("статус: получили %d, хотим 401; тело: %s", rec.Code, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != "unauthorized" {
				t.Errorf("код ошибки: получили %q, хотим unauthorized", got)
			}
		})
	}
}

func TestHandlerCreateRepository(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	repositoryID := uuid.New()
	parentID := uuid.New()
	placeID := uuid.New()
	var gotInput source.RepositoryInput

	fake := &fakeService{
		createRepositoryFn: func(_ context.Context, actorID, gotTreeID uuid.UUID, in source.RepositoryInput) (source.Repository, error) {
			if actorID != userID || gotTreeID != treeID {
				t.Errorf("получили actor=%v tree=%v, хотим %v %v", actorID, gotTreeID, userID, treeID)
			}
			gotInput = in
			return source.Repository{
				ID:            repositoryID,
				TreeID:        treeID,
				ParentID:      in.ParentID,
				Kind:          in.Kind,
				Name:          in.Name,
				ReferenceCode: in.ReferenceCode,
				PlaceID:       in.PlaceID,
				Notes:         in.Notes,
			}, nil
		},
	}

	body := `{"parentId":"` + parentID.String() + `","kind":"fond","name":"Фонд 19",` +
		`"referenceCode":"ф. 19","placeId":"` + placeID.String() + `","notes":"архив"}`
	rec := doRequest(t, newHandler(fake), http.MethodPost,
		"/api/v1/trees/"+treeID.String()+"/repositories", body, userID)

	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.ParentID == nil || *gotInput.ParentID != parentID {
		t.Errorf("parentId: получили %v", gotInput.ParentID)
	}
	if gotInput.PlaceID == nil || *gotInput.PlaceID != placeID {
		t.Errorf("placeId: получили %v", gotInput.PlaceID)
	}
	if gotInput.Kind != "fond" || gotInput.Name != "Фонд 19" ||
		gotInput.ReferenceCode != "ф. 19" || gotInput.Notes != "архив" {
		t.Errorf("вход: получили %+v", gotInput)
	}

	var resp struct {
		ID            uuid.UUID  `json:"id"`
		TreeID        uuid.UUID  `json:"treeId"`
		ParentID      *uuid.UUID `json:"parentId"`
		Kind          string     `json:"kind"`
		Name          string     `json:"name"`
		ReferenceCode string     `json:"referenceCode"`
		PlaceID       *uuid.UUID `json:"placeId"`
		Notes         string     `json:"notes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if resp.ID != repositoryID || resp.TreeID != treeID || resp.Kind != "fond" ||
		resp.Name != "Фонд 19" || resp.ReferenceCode != "ф. 19" {
		t.Errorf("ответ: получили %+v", resp)
	}
	if resp.ParentID == nil || *resp.ParentID != parentID {
		t.Errorf("parentId в ответе: получили %v", resp.ParentID)
	}
}

func TestHandlerCreateSource(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	sourceID := uuid.New()
	repositoryID := uuid.New()
	year := 1900
	var gotInput source.SourceInput

	fake := &fakeService{
		createSourceFn: func(_ context.Context, actorID, gotTreeID uuid.UUID, in source.SourceInput) (source.Source, error) {
			if actorID != userID || gotTreeID != treeID {
				t.Errorf("получили actor=%v tree=%v", actorID, gotTreeID)
			}
			gotInput = in
			return source.Source{
				ID:           sourceID,
				TreeID:       treeID,
				RepositoryID: in.RepositoryID,
				Kind:         in.Kind,
				Title:        in.Title,
				Author:       in.Author,
				Publication:  in.Publication,
				Year:         in.Year,
				URL:          in.URL,
			}, nil
		},
	}

	body := `{"repositoryId":"` + repositoryID.String() + `","kind":"book","title":"Сборник",` +
		`"author":"Иван","publication":"СПб","year":1900,"url":"https://example.org"}`
	rec := doRequest(t, newHandler(fake), http.MethodPost,
		"/api/v1/trees/"+treeID.String()+"/sources", body, userID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.RepositoryID == nil || *gotInput.RepositoryID != repositoryID {
		t.Errorf("repositoryId: получили %v", gotInput.RepositoryID)
	}
	if gotInput.Year == nil || *gotInput.Year != year {
		t.Errorf("year: получили %v", gotInput.Year)
	}
	if gotInput.Kind != "book" || gotInput.Title != "Сборник" || gotInput.Author != "Иван" ||
		gotInput.Publication != "СПб" || gotInput.URL != "https://example.org" {
		t.Errorf("вход: получили %+v", gotInput)
	}

	var resp struct {
		ID           uuid.UUID  `json:"id"`
		TreeID       uuid.UUID  `json:"treeId"`
		RepositoryID *uuid.UUID `json:"repositoryId"`
		Kind         string     `json:"kind"`
		Title        string     `json:"title"`
		Year         *int       `json:"year"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if resp.ID != sourceID || resp.TreeID != treeID || resp.Kind != "book" ||
		resp.Title != "Сборник" || resp.Year == nil || *resp.Year != 1900 {
		t.Errorf("ответ: получили %+v", resp)
	}
	if resp.RepositoryID == nil || *resp.RepositoryID != repositoryID {
		t.Errorf("repositoryId в ответе: получили %v", resp.RepositoryID)
	}
}

func TestHandlerCreateCitation(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	sourceID := uuid.New()
	citationID := uuid.New()
	var gotInput source.CitationInput

	fake := &fakeService{
		createCitationFn: func(_ context.Context, actorID, gotSourceID uuid.UUID, in source.CitationInput) (source.Citation, error) {
			if actorID != userID || gotSourceID != sourceID {
				t.Errorf("получили actor=%v source=%v", actorID, gotSourceID)
			}
			gotInput = in
			return source.Citation{
				ID:             citationID,
				TreeID:         treeID,
				SourceID:       sourceID,
				Page:           in.Page,
				Sheet:          in.Sheet,
				Quote:          in.Quote,
				Interpretation: in.Interpretation,
				Fragment:       in.Fragment,
			}, nil
		},
	}

	body := `{"page":"12","sheet":"12 об.","quote":"родился","interpretation":"сын",` +
		`"fragment":{"x":0.25,"y":0.5}}`
	rec := doRequest(t, newHandler(fake), http.MethodPost,
		"/api/v1/sources/"+sourceID.String()+"/citations", body, userID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.Page != "12" || gotInput.Sheet != "12 об." ||
		gotInput.Quote != "родился" || gotInput.Interpretation != "сын" {
		t.Errorf("вход: получили %+v", gotInput)
	}
	var fragment map[string]any
	if err := json.Unmarshal(gotInput.Fragment, &fragment); err != nil {
		t.Fatalf("fragment входа: %v", err)
	}
	if fragment["x"] != 0.25 || fragment["y"] != 0.5 {
		t.Errorf("fragment входа: получили %v", fragment)
	}

	var resp struct {
		ID       uuid.UUID       `json:"id"`
		TreeID   uuid.UUID       `json:"treeId"`
		SourceID uuid.UUID       `json:"sourceId"`
		Quote    string          `json:"quote"`
		Fragment json.RawMessage `json:"fragment"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if resp.ID != citationID || resp.TreeID != treeID || resp.SourceID != sourceID ||
		resp.Quote != "родился" {
		t.Errorf("ответ: получили %+v", resp)
	}
	var respFragment map[string]any
	if err := json.Unmarshal(resp.Fragment, &respFragment); err != nil {
		t.Fatalf("fragment ответа: %v", err)
	}
	if respFragment["x"] != 0.25 {
		t.Errorf("fragment ответа: получили %v", respFragment)
	}
}

func TestHandlerListEnvelopes(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	sourceID := uuid.New()

	t.Run("пустые списки — пустые массивы", func(t *testing.T) {
		fake := &fakeService{
			listRepositoriesFn: func(context.Context, uuid.UUID, uuid.UUID) ([]source.Repository, error) {
				return []source.Repository{}, nil
			},
			listSourcesFn: func(context.Context, uuid.UUID, uuid.UUID) ([]source.Source, error) {
				return []source.Source{}, nil
			},
			listCitationsFn: func(context.Context, uuid.UUID, uuid.UUID) ([]source.Citation, error) {
				return []source.Citation{}, nil
			},
		}
		for _, item := range []struct {
			path  string
			field string
		}{
			{"/api/v1/trees/" + treeID.String() + "/repositories", "repositories"},
			{"/api/v1/trees/" + treeID.String() + "/sources", "sources"},
			{"/api/v1/sources/" + sourceID.String() + "/citations", "citations"},
		} {
			rec := doRequest(t, newHandler(fake), http.MethodGet, item.path, "", userID)
			if rec.Code != http.StatusOK {
				t.Fatalf("%s: статус %d, хотим 200; тело: %s", item.path, rec.Code, rec.Body.String())
			}
			var body map[string]json.RawMessage
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatalf("%s: ответ не JSON: %v", item.path, err)
			}
			if string(body[item.field]) != "[]" {
				t.Errorf("%s: %s = %s, хотим []", item.path, item.field, body[item.field])
			}
		}
	})

	t.Run("списки с элементами", func(t *testing.T) {
		fake := &fakeService{
			listRepositoriesFn: func(context.Context, uuid.UUID, uuid.UUID) ([]source.Repository, error) {
				return []source.Repository{{ID: uuid.New(), TreeID: treeID, Kind: "archive", Name: "Архив"}}, nil
			},
			listSourcesFn: func(context.Context, uuid.UUID, uuid.UUID) ([]source.Source, error) {
				return []source.Source{{ID: uuid.New(), TreeID: treeID, Kind: "book", Title: "Книга"}}, nil
			},
			listCitationsFn: func(context.Context, uuid.UUID, uuid.UUID) ([]source.Citation, error) {
				return []source.Citation{{ID: uuid.New(), TreeID: treeID, SourceID: sourceID, Quote: "цитата"}}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/repositories", "", userID)
		var repositories struct {
			Repositories []struct {
				Kind string `json:"kind"`
			} `json:"repositories"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &repositories); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(repositories.Repositories) != 1 || repositories.Repositories[0].Kind != "archive" {
			t.Errorf("единицы хранения: получили %+v", repositories.Repositories)
		}

		rec = doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/sources", "", userID)
		var sources struct {
			Sources []struct {
				Title string `json:"title"`
			} `json:"sources"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &sources); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(sources.Sources) != 1 || sources.Sources[0].Title != "Книга" {
			t.Errorf("источники: получили %+v", sources.Sources)
		}

		rec = doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/sources/"+sourceID.String()+"/citations", "", userID)
		var citations struct {
			Citations []struct {
				Quote string `json:"quote"`
			} `json:"citations"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &citations); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(citations.Citations) != 1 || citations.Citations[0].Quote != "цитата" {
			t.Errorf("цитаты: получили %+v", citations.Citations)
		}
	})
}

func TestHandlerSearchSources(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	var gotQuery string

	fake := &fakeService{
		searchSourcesFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID, query string) ([]source.Source, error) {
			if gotUserID != userID || gotTreeID != treeID {
				t.Errorf("получили user=%v tree=%v", gotUserID, gotTreeID)
			}
			gotQuery = query
			return []source.Source{{ID: uuid.New(), TreeID: treeID, Kind: "document", Title: "Метрика"}}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodGet,
		"/api/v1/trees/"+treeID.String()+"/sources?q="+url.QueryEscape("метрика"), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	if gotQuery != "метрика" {
		t.Errorf("q: получили %q, хотим %q", gotQuery, "метрика")
	}
	var body struct {
		Sources []struct {
			Title string `json:"title"`
		} `json:"sources"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if len(body.Sources) != 1 || body.Sources[0].Title != "Метрика" {
		t.Errorf("источники: получили %+v", body.Sources)
	}
}

func TestHandlerGetEntities(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	repositoryID := uuid.New()
	sourceID := uuid.New()
	citationID := uuid.New()
	repository := source.Repository{
		ID: repositoryID, TreeID: treeID, Kind: "archive", Name: "Архив", ReferenceCode: "Ф. 1",
	}
	parent := source.Source{
		ID: sourceID, TreeID: treeID, Kind: "document", Title: "Метрика", Year: intPtr(1900),
	}
	citation := source.Citation{
		ID: citationID, TreeID: treeID, SourceID: sourceID, Page: "12", Quote: "родился",
		Fragment: json.RawMessage(`{"x":0.25}`),
	}

	fake := &fakeService{
		getRepositoryFn: func(_ context.Context, gotUserID, gotID uuid.UUID) (source.Repository, error) {
			if gotUserID != userID || gotID != repositoryID {
				t.Errorf("GetRepository: получили user=%v id=%v", gotUserID, gotID)
			}
			return repository, nil
		},
		getSourceFn: func(_ context.Context, gotUserID, gotID uuid.UUID) (source.Source, error) {
			if gotUserID != userID || gotID != sourceID {
				t.Errorf("GetSource: получили user=%v id=%v", gotUserID, gotID)
			}
			return parent, nil
		},
		getCitationFn: func(_ context.Context, gotUserID, gotID uuid.UUID) (source.Citation, error) {
			if gotUserID != userID || gotID != citationID {
				t.Errorf("GetCitation: получили user=%v id=%v", gotUserID, gotID)
			}
			return citation, nil
		},
	}
	handler := newHandler(fake)

	rec := doRequest(t, handler, http.MethodGet, "/api/v1/repositories/"+repositoryID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("GetRepository: статус %d; тело: %s", rec.Code, rec.Body.String())
	}
	var repositoryBody struct {
		ID            uuid.UUID `json:"id"`
		Name          string    `json:"name"`
		ReferenceCode string    `json:"referenceCode"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &repositoryBody); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if repositoryBody.ID != repositoryID || repositoryBody.Name != "Архив" ||
		repositoryBody.ReferenceCode != "Ф. 1" {
		t.Errorf("единица хранения: получили %+v", repositoryBody)
	}

	rec = doRequest(t, handler, http.MethodGet, "/api/v1/sources/"+sourceID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("GetSource: статус %d; тело: %s", rec.Code, rec.Body.String())
	}
	var sourceBody struct {
		ID    uuid.UUID `json:"id"`
		Title string    `json:"title"`
		Year  *int      `json:"year"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &sourceBody); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if sourceBody.ID != sourceID || sourceBody.Title != "Метрика" ||
		sourceBody.Year == nil || *sourceBody.Year != 1900 {
		t.Errorf("источник: получили %+v", sourceBody)
	}

	rec = doRequest(t, handler, http.MethodGet, "/api/v1/citations/"+citationID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("GetCitation: статус %d; тело: %s", rec.Code, rec.Body.String())
	}
	var citationBody struct {
		ID       uuid.UUID       `json:"id"`
		SourceID uuid.UUID       `json:"sourceId"`
		Fragment json.RawMessage `json:"fragment"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &citationBody); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if citationBody.ID != citationID || citationBody.SourceID != sourceID {
		t.Errorf("цитата: получили %+v", citationBody)
	}
	if string(citationBody.Fragment) != `{"x":0.25}` {
		t.Errorf("fragment: получили %s", citationBody.Fragment)
	}
}

func TestHandlerUpdateEntities(t *testing.T) {
	userID := uuid.New()
	repositoryID := uuid.New()
	sourceID := uuid.New()
	citationID := uuid.New()
	var (
		gotRepository source.RepositoryInput
		gotSource     source.SourceInput
		gotCitation   source.CitationInput
	)

	fake := &fakeService{
		updateRepositoryFn: func(_ context.Context, actorID, gotID uuid.UUID, in source.RepositoryInput) (source.Repository, error) {
			if actorID != userID || gotID != repositoryID {
				t.Errorf("UpdateRepository: получили actor=%v id=%v", actorID, gotID)
			}
			gotRepository = in
			return source.Repository{ID: repositoryID, Kind: in.Kind, Name: in.Name}, nil
		},
		updateSourceFn: func(_ context.Context, actorID, gotID uuid.UUID, in source.SourceInput) (source.Source, error) {
			if actorID != userID || gotID != sourceID {
				t.Errorf("UpdateSource: получили actor=%v id=%v", actorID, gotID)
			}
			gotSource = in
			return source.Source{ID: sourceID, Kind: in.Kind, Title: in.Title}, nil
		},
		updateCitationFn: func(_ context.Context, actorID, gotID uuid.UUID, in source.CitationInput) (source.Citation, error) {
			if actorID != userID || gotID != citationID {
				t.Errorf("UpdateCitation: получили actor=%v id=%v", actorID, gotID)
			}
			gotCitation = in
			return source.Citation{ID: citationID, Page: in.Page, Quote: in.Quote}, nil
		},
	}
	handler := newHandler(fake)

	rec := doRequest(t, handler, http.MethodPatch, "/api/v1/repositories/"+repositoryID.String(),
		`{"kind":"library","name":"Библиотека"}`, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("UpdateRepository: статус %d; тело: %s", rec.Code, rec.Body.String())
	}
	if gotRepository.Kind != "library" || gotRepository.Name != "Библиотека" {
		t.Errorf("UpdateRepository вход: получили %+v", gotRepository)
	}

	rec = doRequest(t, handler, http.MethodPatch, "/api/v1/sources/"+sourceID.String(),
		`{"title":"Книга","year":1910}`, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("UpdateSource: статус %d; тело: %s", rec.Code, rec.Body.String())
	}
	if gotSource.Title != "Книга" || gotSource.Year == nil || *gotSource.Year != 1910 {
		t.Errorf("UpdateSource вход: получили %+v", gotSource)
	}

	rec = doRequest(t, handler, http.MethodPatch, "/api/v1/citations/"+citationID.String(),
		`{"page":"13","fragment":null}`, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("UpdateCitation: статус %d; тело: %s", rec.Code, rec.Body.String())
	}
	if gotCitation.Page != "13" || string(gotCitation.Fragment) != "null" {
		t.Errorf("UpdateCitation вход: получили %+v (fragment %q)", gotCitation, gotCitation.Fragment)
	}
}

func TestHandlerDeleteEntities(t *testing.T) {
	userID := uuid.New()
	repositoryID := uuid.New()
	sourceID := uuid.New()
	citationID := uuid.New()
	var deleted []string

	fake := &fakeService{
		deleteRepositoryFn: func(_ context.Context, actorID, gotID uuid.UUID) error {
			if actorID != userID || gotID != repositoryID {
				t.Errorf("DeleteRepository: получили actor=%v id=%v", actorID, gotID)
			}
			deleted = append(deleted, "repository")
			return nil
		},
		deleteSourceFn: func(_ context.Context, actorID, gotID uuid.UUID) error {
			if actorID != userID || gotID != sourceID {
				t.Errorf("DeleteSource: получили actor=%v id=%v", actorID, gotID)
			}
			deleted = append(deleted, "source")
			return nil
		},
		deleteCitationFn: func(_ context.Context, actorID, gotID uuid.UUID) error {
			if actorID != userID || gotID != citationID {
				t.Errorf("DeleteCitation: получили actor=%v id=%v", actorID, gotID)
			}
			deleted = append(deleted, "citation")
			return nil
		},
	}
	handler := newHandler(fake)

	for _, item := range []struct {
		path string
	}{
		{"/api/v1/repositories/" + repositoryID.String()},
		{"/api/v1/sources/" + sourceID.String()},
		{"/api/v1/citations/" + citationID.String()},
	} {
		rec := doRequest(t, handler, http.MethodDelete, item.path, "", userID)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("%s: статус %d, хотим 204; тело: %s", item.path, rec.Code, rec.Body.String())
		}
		if rec.Body.Len() != 0 {
			t.Errorf("%s: у 204 не должно быть тела, получили %q", item.path, rec.Body.String())
		}
	}
	if len(deleted) != 3 {
		t.Errorf("удалений: получили %v, хотим 3 вызова", deleted)
	}
}

func TestHandlerValidation(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.NewString()
	entityID := uuid.NewString()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"список единиц хранения: не UUID дерева", http.MethodGet,
			"/api/v1/trees/not-a-uuid/repositories", ""},
		{"создание единицы хранения: битый JSON", http.MethodPost,
			"/api/v1/trees/" + treeID + "/repositories", `{"name":`},
		{"создание единицы хранения: пустое тело", http.MethodPost,
			"/api/v1/trees/" + treeID + "/repositories", ""},
		{"создание единицы хранения: два объекта", http.MethodPost,
			"/api/v1/trees/" + treeID + "/repositories", `{"name":"a"}{"name":"b"}`},
		{"создание единицы хранения: родитель не UUID", http.MethodPost,
			"/api/v1/trees/" + treeID + "/repositories", `{"name":"a","parentId":"вчера"}`},
		{"чтение единицы хранения: не UUID", http.MethodGet,
			"/api/v1/repositories/not-a-uuid", ""},
		{"правка единицы хранения: не UUID", http.MethodPatch,
			"/api/v1/repositories/not-a-uuid", `{}`},
		{"удаление единицы хранения: не UUID", http.MethodDelete,
			"/api/v1/repositories/not-a-uuid", ""},
		{"создание источника: архив не UUID", http.MethodPost,
			"/api/v1/trees/" + treeID + "/sources", `{"title":"x","repositoryId":"архив"}`},
		{"чтение источника: не UUID", http.MethodGet, "/api/v1/sources/not-a-uuid", ""},
		{"правка источника: год не число", http.MethodPatch,
			"/api/v1/sources/" + entityID, `{"year":"давно"}`},
		{"удаление источника: не UUID", http.MethodDelete, "/api/v1/sources/not-a-uuid", ""},
		{"список цитат: не UUID источника", http.MethodGet,
			"/api/v1/sources/not-a-uuid/citations", ""},
		{"создание цитаты: битый fragment", http.MethodPost,
			"/api/v1/sources/" + entityID + "/citations", `{"fragment":`},
		{"чтение цитаты: не UUID", http.MethodGet, "/api/v1/citations/not-a-uuid", ""},
		{"правка цитаты: не UUID", http.MethodPatch, "/api/v1/citations/not-a-uuid", `{}`},
		{"удаление цитаты: не UUID", http.MethodDelete, "/api/v1/citations/not-a-uuid", ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, newHandler(&fakeService{}), tt.method, tt.path, tt.body, userID)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("статус: получили %d, хотим 400; тело: %s", rec.Code, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != "validation_error" {
				t.Errorf("код ошибки: получили %q, хотим validation_error", got)
			}
		})
	}

	// Доменная ошибка валидации из сервиса тоже даёт 400.
	t.Run("создание источника: пустое название от сервиса", func(t *testing.T) {
		fake := &fakeService{
			createSourceFn: func(context.Context, uuid.UUID, uuid.UUID, source.SourceInput) (source.Source, error) {
				return source.Source{}, source.ErrValidation
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodPost,
			"/api/v1/trees/"+treeID+"/sources", `{"title":"x"}`, userID)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("статус: получили %d, хотим 400; тело: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestHandlerErrorMapping(t *testing.T) {
	userID := uuid.New()
	repositoryID := uuid.New()

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"валидация", source.ErrValidation, http.StatusBadRequest, "validation_error"},
		{"не найдено", source.ErrNotFound, http.StatusNotFound, "not_found"},
		{"запрещено", source.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"конфликт", source.ErrConflict, http.StatusConflict, "conflict"},
		{"внутренняя ошибка", errors.New("connection refused"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeService{
				getRepositoryFn: func(context.Context, uuid.UUID, uuid.UUID) (source.Repository, error) {
					return source.Repository{}, tt.err
				},
			}
			rec := doRequest(t, newHandler(fake), http.MethodGet,
				"/api/v1/repositories/"+repositoryID.String(), "", userID)
			if rec.Code != tt.wantStatus {
				t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != tt.wantCode {
				t.Errorf("код ошибки: получили %q, хотим %q", got, tt.wantCode)
			}
		})
	}
}

func TestHandlerRegisterPrefix(t *testing.T) {
	userID := uuid.New()
	repositoryID := uuid.New()

	fake := &fakeService{
		getRepositoryFn: func(_ context.Context, _ uuid.UUID, id uuid.UUID) (source.Repository, error) {
			return source.Repository{ID: id}, nil
		},
	}
	mux := http.NewServeMux()
	source.NewHandler(fake).Register(mux, "/api/v1/")

	rec := doRequest(t, mux, http.MethodGet, "/api/v1/repositories/"+repositoryID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}

	// Метод вне маршрута получает 405 от ServeMux.
	rec = doRequest(t, mux, http.MethodPut, "/api/v1/repositories/"+repositoryID.String(), "", userID)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("статус для PUT: получили %d, хотим 405", rec.Code)
	}

	// Соседний маршрут дерева на месте: список источников.
	fake.listSourcesFn = func(context.Context, uuid.UUID, uuid.UUID) ([]source.Source, error) {
		return nil, nil
	}
	rec = doRequest(t, mux, http.MethodGet, "/api/v1/trees/"+uuid.NewString()+"/sources", "", userID)
	if rec.Code != http.StatusOK {
		t.Errorf("статус списка источников: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
}
