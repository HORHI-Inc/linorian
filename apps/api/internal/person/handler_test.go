package person

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

// fakeService позволяет подменить доменный слой в тестах HTTP.
type fakeService struct {
	createFn     func(context.Context, uuid.UUID, uuid.UUID, CreateInput) (Person, error)
	getFn        func(context.Context, uuid.UUID, uuid.UUID) (Person, error)
	listFn       func(context.Context, uuid.UUID, uuid.UUID, int, int) ([]Person, error)
	countFn      func(context.Context, uuid.UUID, uuid.UUID) (int, error)
	updateFn     func(context.Context, uuid.UUID, uuid.UUID, UpdatePatch) (Person, error)
	deleteFn     func(context.Context, uuid.UUID, uuid.UUID) error
	addNameFn    func(context.Context, uuid.UUID, uuid.UUID, NameInput) (Name, error)
	namesFn      func(context.Context, uuid.UUID, uuid.UUID) ([]Name, error)
	updateNameFn func(context.Context, uuid.UUID, uuid.UUID, NameInput) (Name, error)
	deleteNameFn func(context.Context, uuid.UUID, uuid.UUID) error
}

func (f *fakeService) Create(ctx context.Context, actorID, treeID uuid.UUID, in CreateInput) (Person, error) {
	if f.createFn == nil {
		return Person{}, nil
	}
	return f.createFn(ctx, actorID, treeID, in)
}

func (f *fakeService) Get(ctx context.Context, userID, personID uuid.UUID) (Person, error) {
	if f.getFn == nil {
		return Person{}, nil
	}
	return f.getFn(ctx, userID, personID)
}

func (f *fakeService) List(ctx context.Context, userID, treeID uuid.UUID, limit, offset int) ([]Person, error) {
	if f.listFn == nil {
		return nil, nil
	}
	return f.listFn(ctx, userID, treeID, limit, offset)
}

func (f *fakeService) Count(ctx context.Context, userID, treeID uuid.UUID) (int, error) {
	if f.countFn == nil {
		return 0, nil
	}
	return f.countFn(ctx, userID, treeID)
}

func (f *fakeService) Update(ctx context.Context, actorID, personID uuid.UUID, patch UpdatePatch) (Person, error) {
	if f.updateFn == nil {
		return Person{}, nil
	}
	return f.updateFn(ctx, actorID, personID, patch)
}

func (f *fakeService) Delete(ctx context.Context, actorID, personID uuid.UUID) error {
	if f.deleteFn == nil {
		return nil
	}
	return f.deleteFn(ctx, actorID, personID)
}

func (f *fakeService) AddName(ctx context.Context, actorID, personID uuid.UUID, in NameInput) (Name, error) {
	if f.addNameFn == nil {
		return Name{}, nil
	}
	return f.addNameFn(ctx, actorID, personID, in)
}

func (f *fakeService) Names(ctx context.Context, userID, personID uuid.UUID) ([]Name, error) {
	if f.namesFn == nil {
		return nil, nil
	}
	return f.namesFn(ctx, userID, personID)
}

func (f *fakeService) UpdateName(ctx context.Context, actorID, nameID uuid.UUID, in NameInput) (Name, error) {
	if f.updateNameFn == nil {
		return Name{}, nil
	}
	return f.updateNameFn(ctx, actorID, nameID, in)
}

func (f *fakeService) DeleteName(ctx context.Context, actorID, nameID uuid.UUID) error {
	if f.deleteNameFn == nil {
		return nil
	}
	return f.deleteNameFn(ctx, actorID, nameID)
}

// testUser — пользователь для контекста запроса.
var testUser = uuid.MustParse("11111111-1111-1111-1111-111111111111")

// testPerson возвращает заполненную персону с фиксированными id.
func testPerson() Person {
	treeID := uuid.MustParse("22222222-2222-2222-2222-222222222222")
	return Person{
		ID:           uuid.MustParse("33333333-3333-3333-3333-333333333333"),
		TreeID:       treeID,
		Sex:          "male",
		LivingStatus: "deceased",
		Visibility:   "tree",
		Notes:        "император",
		Version:      2,
		CreatedAt:    time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
		UpdatedAt:    time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC),
	}
}

func testName(person Person, kind, given string, preferred bool) Name {
	return Name{
		ID:         uuid.New(),
		TreeID:     person.TreeID,
		PersonID:   person.ID,
		Kind:       kind,
		Given:      given,
		Surname:    "Романов",
		Patronymic: "Алексеевич",
		Language:   "ru",
		Script:     "cyrillic",
		Preferred:  preferred,
		FullText:   "петр романов алексеевич",
	}
}

// newMux собирает обработчик с фейком и возвращает mux и id для запросов.
func newMux(service ServiceAPI) *http.ServeMux {
	mux := http.NewServeMux()
	NewHandler(service).Register(mux, "/api/v1")
	return mux
}

// do выполняет запрос от имени testUser.
func do(t *testing.T, mux *http.ServeMux, method, target, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, target, reader)
	req = req.WithContext(authz.WithUserID(req.Context(), testUser))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

// decodeError разбирает единый формат ошибки API.
func decodeError(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorResponse {
	t.Helper()
	var resp httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("ответ не JSON: %v: %s", err, rec.Body.String())
	}
	return resp
}

// TestHandlerRequiresAuth проверяет 401 без пользователя в контексте.
func TestHandlerRequiresAuth(t *testing.T) {
	mux := newMux(&fakeService{})
	req := httptest.NewRequest(http.MethodGet, "/api/v1/persons/"+uuid.NewString(), nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("статус = %d, хотим 401", rec.Code)
	}
	if got := decodeError(t, rec).Error.Code; got != "unauthorized" {
		t.Errorf("код ошибки = %q, хотим unauthorized", got)
	}
}

// TestHandlerGetPersonDetail проверяет GET персоны: name — предпочтительное
// имя, names — все варианты, поля в camelCase.
func TestHandlerGetPersonDetail(t *testing.T) {
	p := testPerson()
	primary := testName(p, "birth", "Пётр", false)
	alias := testName(p, "alias", "Пётр Великий", true)
	svc := &fakeService{
		getFn: func(context.Context, uuid.UUID, uuid.UUID) (Person, error) {
			return p, nil
		},
		namesFn: func(context.Context, uuid.UUID, uuid.UUID) ([]Name, error) {
			return []Name{primary, alias}, nil
		},
	}

	rec := do(t, newMux(svc), http.MethodGet, "/api/v1/persons/"+p.ID.String(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d: %s", rec.Code, rec.Body.String())
	}

	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body["livingStatus"] != "deceased" {
		t.Errorf("livingStatus = %v", body["livingStatus"])
	}
	if body["birthDateId"] != nil {
		t.Errorf("birthDateId = %v, хотим null", body["birthDateId"])
	}
	name, ok := body["name"].(map[string]any)
	if !ok {
		t.Fatalf("name = %#v, хотим объект", body["name"])
	}
	if name["fullText"] != "петр романов алексеевич" {
		t.Errorf("fullText = %v", name["fullText"])
	}
	if name["preferred"] != true {
		t.Errorf("name не предпочтительное: %v", name["preferred"])
	}
	names, ok := body["names"].([]any)
	if !ok || len(names) != 2 {
		t.Fatalf("names = %#v, хотим 2 элемента", body["names"])
	}
}

// TestHandlerListPersons проверяет формат списка, total и параметры страницы.
func TestHandlerListPersons(t *testing.T) {
	first := testPerson()
	second := testPerson()
	second.ID = uuid.New()
	treeID := first.TreeID

	var gotLimit, gotOffset int
	svc := &fakeService{
		listFn: func(_ context.Context, userID, gotTree uuid.UUID, limit, offset int) ([]Person, error) {
			if userID != testUser || gotTree != treeID {
				t.Errorf("List(%v, %v), хотим (%v, %v)", userID, gotTree, testUser, treeID)
			}
			gotLimit, gotOffset = limit, offset
			return []Person{first, second}, nil
		},
		countFn: func(context.Context, uuid.UUID, uuid.UUID) (int, error) {
			return 5, nil
		},
	}

	rec := do(t, newMux(svc), http.MethodGet,
		"/api/v1/trees/"+treeID.String()+"/persons?limit=2&offset=3", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d: %s", rec.Code, rec.Body.String())
	}
	if gotLimit != 2 || gotOffset != 3 {
		t.Errorf("limit/offset = %d/%d, хотим 2/3", gotLimit, gotOffset)
	}

	var body struct {
		Persons []map[string]any `json:"persons"`
		Total   int              `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.Total != 5 {
		t.Errorf("total = %d, хотим 5", body.Total)
	}
	if len(body.Persons) != 2 {
		t.Errorf("persons = %d, хотим 2", len(body.Persons))
	}
	if _, ok := body.Persons[0]["name"]; ok {
		t.Error("в списке у персоны не должно быть name")
	}
}

// TestHandlerEmptyList проверяет, что пустой список сериализуется как [], а не null.
func TestHandlerEmptyList(t *testing.T) {
	treeID := uuid.New()
	svc := &fakeService{
		listFn: func(context.Context, uuid.UUID, uuid.UUID, int, int) ([]Person, error) {
			return nil, nil
		},
	}
	rec := do(t, newMux(svc), http.MethodGet, "/api/v1/trees/"+treeID.String()+"/persons", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), `"persons":[]`) {
		t.Errorf("тело = %s, хотим пустой массив persons", rec.Body.String())
	}
}

// TestHandlerCreatePerson проверяет разбор тела POST и ответ 201.
func TestHandlerCreatePerson(t *testing.T) {
	person := testPerson()
	var got CreateInput
	svc := &fakeService{
		createFn: func(_ context.Context, actorID, treeID uuid.UUID, in CreateInput) (Person, error) {
			if actorID != testUser || treeID != person.TreeID {
				t.Errorf("Create(%v, %v)", actorID, treeID)
			}
			got = in
			return person, nil
		},
	}
	body := `{
		"name": {"given": "Пётр", "surname": "Романов", "patronymic": "Алексеевич", "preferred": false},
		"sex": "male",
		"livingStatus": "deceased",
		"visibility": "tree",
		"notes": "император"
	}`
	rec := do(t, newMux(svc), http.MethodPost, "/api/v1/trees/"+person.TreeID.String()+"/persons", body)
	if rec.Code != http.StatusCreated {
		t.Fatalf("статус = %d: %s", rec.Code, rec.Body.String())
	}
	if got.Name.Given != "Пётр" || got.Name.Surname != "Романов" || got.Name.Kind != "" {
		t.Errorf("CreateInput.Name = %+v", got.Name)
	}
	if got.Sex != "male" || got.LivingStatus != "deceased" || got.Visibility != "tree" {
		t.Errorf("CreateInput = %+v", got)
	}
}

// TestHandlerUpdatePerson проверяет, что PATCH передаёт только заданные поля.
func TestHandlerUpdatePerson(t *testing.T) {
	person := testPerson()
	var got UpdatePatch
	svc := &fakeService{
		updateFn: func(_ context.Context, actorID, personID uuid.UUID, patch UpdatePatch) (Person, error) {
			if actorID != testUser || personID != person.ID {
				t.Errorf("Update(%v, %v)", actorID, personID)
			}
			got = patch
			person.Version++
			return person, nil
		},
	}
	body := `{"visibility": "private", "version": 2}`
	rec := do(t, newMux(svc), http.MethodPatch, "/api/v1/persons/"+person.ID.String(), body)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d: %s", rec.Code, rec.Body.String())
	}
	if got.Visibility == nil || *got.Visibility != "private" {
		t.Errorf("visibility = %v", got.Visibility)
	}
	if got.Sex != nil || got.Notes != nil {
		t.Errorf("непереданные поля попали в патч: %+v", got)
	}
	if got.Version == nil || *got.Version != 2 {
		t.Errorf("version = %v", got.Version)
	}
}

// TestHandlerDeletePerson проверяет 204.
func TestHandlerDeletePerson(t *testing.T) {
	person := testPerson()
	called := false
	svc := &fakeService{
		deleteFn: func(context.Context, uuid.UUID, uuid.UUID) error {
			called = true
			return nil
		},
	}
	rec := do(t, newMux(svc), http.MethodDelete, "/api/v1/persons/"+person.ID.String(), "")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус = %d: %s", rec.Code, rec.Body.String())
	}
	if !called {
		t.Error("сервис Delete не вызван")
	}
}

// TestHandlerNamesRoutes проверяет все четыре операции с именами.
func TestHandlerNamesRoutes(t *testing.T) {
	person := testPerson()
	name := testName(person, "alias", "Пётр Великий", true)

	t.Run("GET список имён", func(t *testing.T) {
		svc := &fakeService{
			namesFn: func(context.Context, uuid.UUID, uuid.UUID) ([]Name, error) {
				return []Name{name}, nil
			},
		}
		rec := do(t, newMux(svc), http.MethodGet, "/api/v1/persons/"+person.ID.String()+"/names", "")
		if rec.Code != http.StatusOK {
			t.Fatalf("статус = %d: %s", rec.Code, rec.Body.String())
		}
		var body nameListJSON
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(body.Names) != 1 || body.Names[0].FullText != name.FullText {
			t.Errorf("names = %+v", body.Names)
		}
	})

	t.Run("POST добавить имя", func(t *testing.T) {
		var got NameInput
		svc := &fakeService{
			addNameFn: func(_ context.Context, actorID, personID uuid.UUID, in NameInput) (Name, error) {
				if actorID != testUser || personID != person.ID {
					t.Errorf("AddName(%v, %v)", actorID, personID)
				}
				got = in
				return name, nil
			},
		}
		body := `{"kind": "alias", "given": "Пётр Великий", "preferred": true}`
		rec := do(t, newMux(svc), http.MethodPost, "/api/v1/persons/"+person.ID.String()+"/names", body)
		if rec.Code != http.StatusCreated {
			t.Fatalf("статус = %d: %s", rec.Code, rec.Body.String())
		}
		if got.Kind != "alias" || got.Given != "Пётр Великий" || !got.Preferred {
			t.Errorf("NameInput = %+v", got)
		}
	})

	t.Run("PATCH изменить имя", func(t *testing.T) {
		var got NameInput
		svc := &fakeService{
			updateNameFn: func(_ context.Context, actorID, nameID uuid.UUID, in NameInput) (Name, error) {
				if actorID != testUser || nameID != name.ID {
					t.Errorf("UpdateName(%v, %v)", actorID, nameID)
				}
				got = in
				return name, nil
			},
		}
		body := `{"given": "Пётр", "surname": "Романов"}`
		rec := do(t, newMux(svc), http.MethodPatch, "/api/v1/names/"+name.ID.String(), body)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус = %d: %s", rec.Code, rec.Body.String())
		}
		if got.Given != "Пётр" || got.Surname != "Романов" {
			t.Errorf("NameInput = %+v", got)
		}
	})

	t.Run("DELETE имя", func(t *testing.T) {
		called := false
		svc := &fakeService{
			deleteNameFn: func(context.Context, uuid.UUID, uuid.UUID) error {
				called = true
				return nil
			},
		}
		rec := do(t, newMux(svc), http.MethodDelete, "/api/v1/names/"+name.ID.String(), "")
		if rec.Code != http.StatusNoContent {
			t.Fatalf("статус = %d: %s", rec.Code, rec.Body.String())
		}
		if !called {
			t.Error("сервис DeleteName не вызван")
		}
	})
}

// TestHandlerServiceErrors проверяет перевод доменных ошибок в коды API.
func TestHandlerServiceErrors(t *testing.T) {
	person := testPerson()
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"валидация", ErrValidation, http.StatusBadRequest, "validation_error"},
		{"запрещено", ErrForbidden, http.StatusForbidden, "forbidden"},
		{"не найдено", ErrNotFound, http.StatusNotFound, "not_found"},
		{"конфликт", ErrConflict, http.StatusConflict, "conflict"},
		{"внутренняя", errors.New("база недоступна"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakeService{
				getFn: func(context.Context, uuid.UUID, uuid.UUID) (Person, error) {
					return Person{}, tt.err
				},
			}
			rec := do(t, newMux(svc), http.MethodGet, "/api/v1/persons/"+person.ID.String(), "")
			if rec.Code != tt.wantStatus {
				t.Fatalf("статус = %d, хотим %d: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != tt.wantCode {
				t.Errorf("код = %q, хотим %q", got, tt.wantCode)
			}
		})
	}
}

// TestHandlerBadRequests проверяет нечитаемые тела и некорректные параметры.
func TestHandlerBadRequests(t *testing.T) {
	person := testPerson()
	treeID := person.TreeID
	svc := &fakeService{}

	tests := []struct {
		name   string
		method string
		target string
		body   string
	}{
		{"кривой UUID персоны", http.MethodGet, "/api/v1/persons/not-a-uuid", ""},
		{"кривой UUID дерева", http.MethodGet, "/api/v1/trees/not-a-uuid/persons", ""},
		{"пустое тело", http.MethodPost, "/api/v1/trees/" + treeID.String() + "/persons", ""},
		{"лишние данные", http.MethodPost, "/api/v1/trees/" + treeID.String() + "/persons", `{"name":{}}{"x":1}`},
		{"отрицательный limit", http.MethodGet, "/api/v1/trees/" + treeID.String() + "/persons?limit=-1", ""},
		{"нечисловой offset", http.MethodGet, "/api/v1/trees/" + treeID.String() + "/persons?offset=x", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := do(t, newMux(svc), tt.method, tt.target, tt.body)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("статус = %d, хотим 400: %s", rec.Code, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != "validation_error" {
				t.Errorf("код = %q, хотим validation_error", got)
			}
		})
	}
}
