package treeview

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

// testUser — пользователь для контекста запроса.
var testUser = uuid.MustParse("11111111-1111-1111-1111-111111111111")

// fakeService подменяет доменный слой в тестах HTTP и запоминает аргументы.
type fakeService struct {
	searchFn func(context.Context, uuid.UUID, uuid.UUID, string, int) ([]Hit, error)
	graphFn  func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, int) (Graph, error)

	searchCalled bool
	searchUser   uuid.UUID
	searchTree   uuid.UUID
	searchQuery  string
	searchLimit  int

	graphCalled     bool
	graphUser       uuid.UUID
	graphTree       uuid.UUID
	graphCenter     uuid.UUID
	graphAncestor   int
	graphDescendant int
}

func (f *fakeService) Search(ctx context.Context, userID, treeID uuid.UUID, query string, limit int) ([]Hit, error) {
	f.searchCalled = true
	f.searchUser = userID
	f.searchTree = treeID
	f.searchQuery = query
	f.searchLimit = limit
	if f.searchFn == nil {
		return nil, nil
	}
	return f.searchFn(ctx, userID, treeID, query, limit)
}

func (f *fakeService) Graph(ctx context.Context, userID, treeID, centerID uuid.UUID, ancestorDepth, descendantDepth int) (Graph, error) {
	f.graphCalled = true
	f.graphUser = userID
	f.graphTree = treeID
	f.graphCenter = centerID
	f.graphAncestor = ancestorDepth
	f.graphDescendant = descendantDepth
	if f.graphFn == nil {
		return Graph{}, nil
	}
	return f.graphFn(ctx, userID, treeID, centerID, ancestorDepth, descendantDepth)
}

// newTestMux собирает mux с маршрутами treeview.
func newTestMux(service ServiceAPI) *http.ServeMux {
	mux := http.NewServeMux()
	NewHandler(service).Register(mux, "/api/v1")
	return mux
}

// doRequest выполняет запрос через mux; user == nil означает анонимный запрос.
func doRequest(mux *http.ServeMux, method, target string, user *uuid.UUID) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if user != nil {
		req = req.WithContext(authz.WithUserID(req.Context(), *user))
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// decodeError разбирает единый формат ошибки API.
func decodeError(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorResponse {
	t.Helper()
	var body httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("разобрать ошибку %q: %v", rec.Body.String(), err)
	}
	return body
}

// TestSearchHandler проверяет разбор параметров и ответ поиска.
func TestSearchHandler(t *testing.T) {
	service := &fakeService{searchFn: func(context.Context, uuid.UUID, uuid.UUID, string, int) ([]Hit, error) {
		return []Hit{{
			PersonID: testCenter,
			NameID:   uuid.MustParse("44444444-4444-4444-4444-444444444444"),
			Display:  "Иван Романов",
			Surname:  "Романов",
			Given:    "Иван",
			Score:    0.75,
		}}, nil
	}}
	rec := doRequest(newTestMux(service), http.MethodGet,
		"/api/v1/trees/"+testTree.String()+"/search?q=Иван&limit=5", &testUser)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело %s", rec.Code, rec.Body.String())
	}
	if !service.searchCalled {
		t.Fatal("сервис поиска не вызван")
	}
	if service.searchUser != testUser || service.searchTree != testTree {
		t.Fatalf("сервис получил пользователя %v и дерево %v", service.searchUser, service.searchTree)
	}
	if service.searchQuery != "Иван" {
		t.Fatalf("сервис получил запрос %q, хотим %q", service.searchQuery, "Иван")
	}
	if service.searchLimit != 5 {
		t.Fatalf("сервис получил лимит %d, хотим 5", service.searchLimit)
	}

	var body struct {
		Hits []Hit `json:"hits"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("разобрать ответ: %v", err)
	}
	if len(body.Hits) != 1 || body.Hits[0].PersonID != testCenter || body.Hits[0].Display != "Иван Романов" {
		t.Fatalf("неожиданный ответ поиска: %+v", body.Hits)
	}
}

// TestSearchHandlerDefaults проверяет лимит по умолчанию и пустой массив в
// ответе, когда совпадений нет.
func TestSearchHandlerDefaults(t *testing.T) {
	service := &fakeService{}
	rec := doRequest(newTestMux(service), http.MethodGet,
		"/api/v1/trees/"+testTree.String()+"/search?q=иван", &testUser)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело %s", rec.Code, rec.Body.String())
	}
	if service.searchLimit != DefaultSearchLimit {
		t.Fatalf("лимит = %d, хотим %d", service.searchLimit, DefaultSearchLimit)
	}
	var body struct {
		Hits []Hit `json:"hits"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("разобрать ответ: %v", err)
	}
	if body.Hits == nil || len(body.Hits) != 0 {
		t.Fatalf("hits = %#v, хотим пустой массив", body.Hits)
	}
	if got := rec.Body.String(); got != "{\"hits\":[]}\n" {
		t.Fatalf("тело = %q, хотим пустой массив hits", got)
	}
}

// TestSearchHandlerBadParameters проверяет 400 на некорректный лимит и 401 без
// пользователя; сервис в этих случаях не вызывается.
func TestSearchHandlerBadParameters(t *testing.T) {
	t.Run("нет пользователя", func(t *testing.T) {
		service := &fakeService{}
		rec := doRequest(newTestMux(service), http.MethodGet,
			"/api/v1/trees/"+testTree.String()+"/search?q=иван", nil)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("статус = %d, хотим 401", rec.Code)
		}
		if service.searchCalled {
			t.Fatal("сервис не должен вызываться без пользователя")
		}
		if body := decodeError(t, rec); body.Error.Code != "unauthorized" {
			t.Fatalf("код ошибки = %q, хотим unauthorized", body.Error.Code)
		}
	})
	t.Run("некорректный лимит", func(t *testing.T) {
		service := &fakeService{}
		rec := doRequest(newTestMux(service), http.MethodGet,
			"/api/v1/trees/"+testTree.String()+"/search?q=иван&limit=много", &testUser)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("статус = %d, хотим 400", rec.Code)
		}
		if service.searchCalled {
			t.Fatal("сервис не должен вызываться при некорректном лимите")
		}
		if body := decodeError(t, rec); body.Error.Code != "validation_error" {
			t.Fatalf("код ошибки = %q, хотим validation_error", body.Error.Code)
		}
	})
	t.Run("отрицательный лимит", func(t *testing.T) {
		rec := doRequest(newTestMux(&fakeService{}), http.MethodGet,
			"/api/v1/trees/"+testTree.String()+"/search?q=иван&limit=-1", &testUser)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("статус = %d, хотим 400", rec.Code)
		}
	})
}

// TestSearchHandlerErrors проверяет перевод доменных ошибок в коды API.
func TestSearchHandlerErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"валидация", ErrValidation, http.StatusBadRequest, "validation_error"},
		{"запрещено", ErrForbidden, http.StatusForbidden, "forbidden"},
		{"не найдено", ErrNotFound, http.StatusNotFound, "not_found"},
		{"внутренняя", errors.New("boom"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeService{searchFn: func(context.Context, uuid.UUID, uuid.UUID, string, int) ([]Hit, error) {
				return nil, tt.err
			}}
			rec := doRequest(newTestMux(service), http.MethodGet,
				"/api/v1/trees/"+testTree.String()+"/search?q=иван", &testUser)
			if rec.Code != tt.wantStatus {
				t.Fatalf("статус = %d, хотим %d", rec.Code, tt.wantStatus)
			}
			if body := decodeError(t, rec); body.Error.Code != tt.wantCode {
				t.Fatalf("код ошибки = %q, хотим %q", body.Error.Code, tt.wantCode)
			}
		})
	}
}

// TestGraphHandler проверяет разбор центра и глубин, а также форму ответа.
func TestGraphHandler(t *testing.T) {
	birth := "1900-01-02"
	service := &fakeService{graphFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, int) (Graph, error) {
		return Graph{
			Nodes: []Node{{PersonID: testCenter, Display: "Иван Романов", Sex: "male", Birth: &birth}},
			Edges: []Edge{{Kind: EdgeKindPartner, From: testCenter, To: uuid.MustParse("55555555-5555-5555-5555-555555555555")}},
		}, nil
	}}
	rec := doRequest(newTestMux(service), http.MethodGet,
		"/api/v1/trees/"+testTree.String()+"/graph?centerPersonId="+testCenter.String()+"&ancestorDepth=1&descendantDepth=3",
		&testUser)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело %s", rec.Code, rec.Body.String())
	}
	if !service.graphCalled {
		t.Fatal("сервис графа не вызван")
	}
	if service.graphUser != testUser || service.graphTree != testTree || service.graphCenter != testCenter {
		t.Fatalf("сервис получил пользователя %v, дерево %v, центр %v",
			service.graphUser, service.graphTree, service.graphCenter)
	}
	if service.graphAncestor != 1 || service.graphDescendant != 3 {
		t.Fatalf("глубины = %d/%d, хотим 1/3", service.graphAncestor, service.graphDescendant)
	}

	var body Graph
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("разобрать ответ: %v", err)
	}
	if len(body.Nodes) != 1 || body.Nodes[0].Display != "Иван Романов" {
		t.Fatalf("неожиданные узлы: %+v", body.Nodes)
	}
	if len(body.Edges) != 1 || body.Edges[0].Kind != EdgeKindPartner {
		t.Fatalf("неожиданные рёбра: %+v", body.Edges)
	}
	if body.Truncated {
		t.Fatal("truncated = true, хотим false")
	}
}

// TestGraphHandlerDefaults проверяет глубины по умолчанию и пустые массивы в
// ответе, когда граф пуст.
func TestGraphHandlerDefaults(t *testing.T) {
	service := &fakeService{}
	rec := doRequest(newTestMux(service), http.MethodGet,
		"/api/v1/trees/"+testTree.String()+"/graph?centerPersonId="+testCenter.String(), &testUser)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело %s", rec.Code, rec.Body.String())
	}
	if service.graphAncestor != DefaultDepth || service.graphDescendant != DefaultDepth {
		t.Fatalf("глубины = %d/%d, хотим %d/%d",
			service.graphAncestor, service.graphDescendant, DefaultDepth, DefaultDepth)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatalf("разобрать ответ: %v", err)
	}
	if string(raw["nodes"]) != "[]" || string(raw["edges"]) != "[]" {
		t.Fatalf("nodes/edges = %s/%s, хотим пустые массивы", raw["nodes"], raw["edges"])
	}
	if string(raw["truncated"]) != "false" {
		t.Fatalf("truncated = %s, хотим false", raw["truncated"])
	}
}

// TestGraphHandlerZeroDepth проверяет, что глубина 0 передаётся как есть, а не
// заменяется значением по умолчанию.
func TestGraphHandlerZeroDepth(t *testing.T) {
	service := &fakeService{}
	rec := doRequest(newTestMux(service), http.MethodGet,
		"/api/v1/trees/"+testTree.String()+"/graph?centerPersonId="+testCenter.String()+"&ancestorDepth=0&descendantDepth=0",
		&testUser)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело %s", rec.Code, rec.Body.String())
	}
	if service.graphAncestor != 0 || service.graphDescendant != 0 {
		t.Fatalf("глубины = %d/%d, хотим 0/0", service.graphAncestor, service.graphDescendant)
	}
}

// TestGraphHandlerBadParameters проверяет обязательный центр и некорректные
// глубины: сервис не должен вызываться.
func TestGraphHandlerBadParameters(t *testing.T) {
	tests := []struct {
		name   string
		target string
	}{
		{"без центра", "/api/v1/trees/" + testTree.String() + "/graph"},
		{"пустой центр", "/api/v1/trees/" + testTree.String() + "/graph?centerPersonId="},
		{"некорректный центр", "/api/v1/trees/" + testTree.String() + "/graph?centerPersonId=не-uuid"},
		{"нулевой центр", "/api/v1/trees/" + testTree.String() + "/graph?centerPersonId=00000000-0000-0000-0000-000000000000"},
		{"отрицательная глубина", "/api/v1/trees/" + testTree.String() + "/graph?centerPersonId=" + testCenter.String() + "&ancestorDepth=-1"},
		{"нечисловая глубина", "/api/v1/trees/" + testTree.String() + "/graph?centerPersonId=" + testCenter.String() + "&descendantDepth=два"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeService{}
			rec := doRequest(newTestMux(service), http.MethodGet, tt.target, &testUser)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("статус = %d, хотим 400; тело %s", rec.Code, rec.Body.String())
			}
			if service.graphCalled {
				t.Fatal("сервис не должен вызываться при некорректных параметрах")
			}
			if body := decodeError(t, rec); body.Error.Code != "validation_error" {
				t.Fatalf("код ошибки = %q, хотим validation_error", body.Error.Code)
			}
		})
	}
}

// TestGraphHandlerErrors проверяет перевод доменных ошибок графа в коды API.
func TestGraphHandlerErrors(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"запрещено", ErrForbidden, http.StatusForbidden, "forbidden"},
		{"не найдено", ErrNotFound, http.StatusNotFound, "not_found"},
		{"внутренняя", errors.New("boom"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := &fakeService{graphFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, int, int) (Graph, error) {
				return Graph{}, tt.err
			}}
			rec := doRequest(newTestMux(service), http.MethodGet,
				"/api/v1/trees/"+testTree.String()+"/graph?centerPersonId="+testCenter.String(), &testUser)
			if rec.Code != tt.wantStatus {
				t.Fatalf("статус = %d, хотим %d", rec.Code, tt.wantStatus)
			}
			if body := decodeError(t, rec); body.Error.Code != tt.wantCode {
				t.Fatalf("код ошибки = %q, хотим %q", body.Error.Code, tt.wantCode)
			}
		})
	}
}

// TestRegisterRoutes проверяет, что маршруты висят на ожидаемых путях и
// неизвестный путь не перехватывается.
func TestRegisterRoutes(t *testing.T) {
	mux := newTestMux(&fakeService{})
	rec := doRequest(mux, http.MethodGet, "/api/v1/trees/"+testTree.String()+"/unknown", &testUser)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("неизвестный путь: статус = %d, хотим 404", rec.Code)
	}
}
