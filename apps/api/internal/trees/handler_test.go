package trees_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

var errUnexpectedCall = errors.New("fake: неожиданный вызов сервиса")

// fakeService реализует trees.ServiceAPI; незаданный метод считается ошибкой.
type fakeService struct {
	createFn       func(ctx context.Context, userID uuid.UUID, name string) (trees.Tree, error)
	listFn         func(ctx context.Context, userID uuid.UUID) ([]trees.Tree, error)
	getFn          func(ctx context.Context, userID, treeID uuid.UUID) (trees.Tree, authz.Role, error)
	renameFn       func(ctx context.Context, userID, treeID uuid.UUID, name string) (trees.Tree, error)
	deleteFn       func(ctx context.Context, userID, treeID uuid.UUID) error
	membersFn      func(ctx context.Context, userID, treeID uuid.UUID) ([]trees.Member, error)
	setRoleFn      func(ctx context.Context, actorID, treeID, targetID uuid.UUID, role authz.Role) error
	removeMemberFn func(ctx context.Context, actorID, treeID, targetID uuid.UUID) error
}

func (f *fakeService) Create(ctx context.Context, userID uuid.UUID, name string) (trees.Tree, error) {
	if f.createFn != nil {
		return f.createFn(ctx, userID, name)
	}
	return trees.Tree{}, errUnexpectedCall
}

func (f *fakeService) ListForUser(ctx context.Context, userID uuid.UUID) ([]trees.Tree, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) Get(ctx context.Context, userID, treeID uuid.UUID) (trees.Tree, authz.Role, error) {
	if f.getFn != nil {
		return f.getFn(ctx, userID, treeID)
	}
	return trees.Tree{}, "", errUnexpectedCall
}

func (f *fakeService) Rename(ctx context.Context, userID, treeID uuid.UUID, name string) (trees.Tree, error) {
	if f.renameFn != nil {
		return f.renameFn(ctx, userID, treeID, name)
	}
	return trees.Tree{}, errUnexpectedCall
}

func (f *fakeService) Delete(ctx context.Context, userID, treeID uuid.UUID) error {
	if f.deleteFn != nil {
		return f.deleteFn(ctx, userID, treeID)
	}
	return errUnexpectedCall
}

func (f *fakeService) Members(ctx context.Context, userID, treeID uuid.UUID) ([]trees.Member, error) {
	if f.membersFn != nil {
		return f.membersFn(ctx, userID, treeID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) SetRole(ctx context.Context, actorID, treeID, targetID uuid.UUID, role authz.Role) error {
	if f.setRoleFn != nil {
		return f.setRoleFn(ctx, actorID, treeID, targetID, role)
	}
	return errUnexpectedCall
}

func (f *fakeService) RemoveMember(ctx context.Context, actorID, treeID, targetID uuid.UUID) error {
	if f.removeMemberFn != nil {
		return f.removeMemberFn(ctx, actorID, treeID, targetID)
	}
	return errUnexpectedCall
}

func newHandler(service trees.ServiceAPI) http.Handler {
	mux := http.NewServeMux()
	trees.NewHandler(service).Register(mux, "/api/v1")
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
	id := uuid.New()
	base := "/api/v1/trees/" + id.String()
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"список", http.MethodGet, "/api/v1/trees", ""},
		{"создание", http.MethodPost, "/api/v1/trees", `{"name":"Романовы"}`},
		{"чтение", http.MethodGet, base, ""},
		{"переименование", http.MethodPatch, base, `{"name":"Романовы"}`},
		{"удаление", http.MethodDelete, base, ""},
		{"участники", http.MethodGet, base + "/members", ""},
		{"смена роли", http.MethodPatch, base + "/members/" + uuid.NewString(), `{"role":"editor"}`},
		{"удаление участника", http.MethodDelete, base + "/members/" + uuid.NewString(), ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := newHandler(&fakeService{})
			rec := doRequest(t, handler, tt.method, tt.path, tt.body, uuid.Nil)

			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusUnauthorized, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != "unauthorized" {
				t.Errorf("код ошибки: получили %q, хотим unauthorized", got)
			}
		})
	}
}

func TestHandlerList(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	t.Run("несколько деревьев", func(t *testing.T) {
		fake := &fakeService{
			listFn: func(_ context.Context, gotUserID uuid.UUID) ([]trees.Tree, error) {
				if gotUserID != userID {
					t.Errorf("userID: получили %v, хотим %v", gotUserID, userID)
				}
				return []trees.Tree{{
					ID:          treeID,
					Name:        "Романовы",
					OwnerUserID: userID,
					Visibility:  "private",
				}}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/trees", "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
		}

		var body struct {
			Trees []struct {
				ID          uuid.UUID `json:"id"`
				Name        string    `json:"name"`
				OwnerUserID uuid.UUID `json:"ownerUserId"`
				Visibility  string    `json:"visibility"`
			} `json:"trees"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v; тело: %q", err, rec.Body.String())
		}
		if len(body.Trees) != 1 {
			t.Fatalf("деревьев: получили %d, хотим 1", len(body.Trees))
		}
		if body.Trees[0].ID != treeID || body.Trees[0].Name != "Романовы" {
			t.Errorf("дерево: получили %+v", body.Trees[0])
		}
		if body.Trees[0].OwnerUserID != userID || body.Trees[0].Visibility != "private" {
			t.Errorf("поля дерева: получили %+v", body.Trees[0])
		}
	})

	t.Run("пустой список — пустой массив", func(t *testing.T) {
		fake := &fakeService{
			listFn: func(context.Context, uuid.UUID) ([]trees.Tree, error) { return []trees.Tree{}, nil },
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/trees", "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200", rec.Code)
		}
		var body struct {
			Trees []json.RawMessage `json:"trees"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if body.Trees == nil {
			t.Errorf("trees должен быть [], получили null: %s", rec.Body.String())
		}
	})
}

func TestHandlerCreate(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	var gotName string

	fake := &fakeService{
		createFn: func(_ context.Context, gotUserID uuid.UUID, name string) (trees.Tree, error) {
			if gotUserID != userID {
				t.Errorf("userID: получили %v, хотим %v", gotUserID, userID)
			}
			gotName = name
			return trees.Tree{ID: treeID, Name: "Романовы", OwnerUserID: userID, Visibility: "private"}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodPost, "/api/v1/trees", `{"name":"Романовы"}`, userID)

	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
	if gotName != "Романовы" {
		t.Errorf("имя в сервис: получили %q, хотим %q", gotName, "Романовы")
	}
	var body struct {
		ID   uuid.UUID `json:"id"`
		Name string    `json:"name"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.ID != treeID || body.Name != "Романовы" {
		t.Errorf("ответ: получили %+v", body)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type: получили %q", ct)
	}
}

func TestHandlerGet(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	fake := &fakeService{
		getFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID) (trees.Tree, authz.Role, error) {
			if gotUserID != userID || gotTreeID != treeID {
				t.Errorf("получили userID=%v treeID=%v, хотим %v %v", gotUserID, gotTreeID, userID, treeID)
			}
			return trees.Tree{ID: treeID, Name: "Романовы", OwnerUserID: userID, Visibility: "private"},
				authz.RoleEditor, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/trees/"+treeID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		ID   uuid.UUID  `json:"id"`
		Name string     `json:"name"`
		Role authz.Role `json:"role"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.ID != treeID || body.Name != "Романовы" || body.Role != authz.RoleEditor {
		t.Errorf("ответ: получили %+v", body)
	}
}

func TestHandlerRename(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	var gotName string

	fake := &fakeService{
		renameFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID, name string) (trees.Tree, error) {
			if gotUserID != userID || gotTreeID != treeID {
				t.Errorf("получили userID=%v treeID=%v, хотим %v %v", gotUserID, gotTreeID, userID, treeID)
			}
			gotName = name
			return trees.Tree{ID: treeID, Name: name, OwnerUserID: userID, Visibility: "private"}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodPatch, "/api/v1/trees/"+treeID.String(), `{"name":"Романовы"}`, userID)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	if gotName != "Романовы" {
		t.Errorf("имя в сервис: получили %q", gotName)
	}
}

func TestHandlerDelete(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	called := false

	fake := &fakeService{
		deleteFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID) error {
			if gotUserID != userID || gotTreeID != treeID {
				t.Errorf("получили userID=%v treeID=%v, хотим %v %v", gotUserID, gotTreeID, userID, treeID)
			}
			called = true
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodDelete, "/api/v1/trees/"+treeID.String(), "", userID)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if !called {
		t.Error("сервис Delete не вызван")
	}
	if rec.Body.Len() != 0 {
		t.Errorf("у 204 не должно быть тела, получили %q", rec.Body.String())
	}
}

func TestHandlerMembers(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	memberID := uuid.New()

	fake := &fakeService{
		membersFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID) ([]trees.Member, error) {
			if gotUserID != userID || gotTreeID != treeID {
				t.Errorf("получили userID=%v treeID=%v, хотим %v %v", gotUserID, gotTreeID, userID, treeID)
			}
			return []trees.Member{
				{TreeID: treeID, UserID: userID, Role: authz.RoleTreeAdmin},
				{TreeID: treeID, UserID: memberID, Role: authz.RoleViewer},
			}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/trees/"+treeID.String()+"/members", "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Members []struct {
			TreeID uuid.UUID  `json:"treeId"`
			UserID uuid.UUID  `json:"userId"`
			Role   authz.Role `json:"role"`
		} `json:"members"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if len(body.Members) != 2 {
		t.Fatalf("участников: получили %d, хотим 2", len(body.Members))
	}
	if body.Members[0].Role != authz.RoleTreeAdmin || body.Members[1].Role != authz.RoleViewer {
		t.Errorf("роли участников: получили %+v", body.Members)
	}
}

func TestHandlerSetRole(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	targetID := uuid.New()
	var gotRole authz.Role

	fake := &fakeService{
		setRoleFn: func(_ context.Context, gotActorID, gotTreeID, gotTargetID uuid.UUID, role authz.Role) error {
			if gotActorID != userID || gotTreeID != treeID || gotTargetID != targetID {
				t.Errorf("получили actor=%v tree=%v target=%v", gotActorID, gotTreeID, gotTargetID)
			}
			gotRole = role
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodPatch,
		"/api/v1/trees/"+treeID.String()+"/members/"+targetID.String(), `{"role":"editor"}`, userID)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if gotRole != authz.RoleEditor {
		t.Errorf("роль в сервис: получили %q, хотим editor", gotRole)
	}
}

func TestHandlerRemoveMember(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	targetID := uuid.New()
	called := false

	fake := &fakeService{
		removeMemberFn: func(_ context.Context, gotActorID, gotTreeID, gotTargetID uuid.UUID) error {
			if gotActorID != userID || gotTreeID != treeID || gotTargetID != targetID {
				t.Errorf("получили actor=%v tree=%v target=%v", gotActorID, gotTreeID, gotTargetID)
			}
			called = true
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodDelete,
		"/api/v1/trees/"+treeID.String()+"/members/"+targetID.String(), "", userID)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if !called {
		t.Error("сервис RemoveMember не вызван")
	}
}

func TestHandlerValidation(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.NewString()
	memberID := uuid.NewString()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"создание: битый JSON", http.MethodPost, "/api/v1/trees", `{"name":`},
		{"создание: пустое тело", http.MethodPost, "/api/v1/trees", ""},
		{"создание: два объекта", http.MethodPost, "/api/v1/trees", `{"name":"a"}{"name":"b"}`},
		{"чтение: не UUID", http.MethodGet, "/api/v1/trees/not-a-uuid", ""},
		{"удаление: не UUID", http.MethodDelete, "/api/v1/trees/not-a-uuid", ""},
		{"переименование: битый JSON", http.MethodPatch, "/api/v1/trees/" + treeID, `{"name":`},
		{"смена роли: неизвестная роль", http.MethodPatch,
			"/api/v1/trees/" + treeID + "/members/" + memberID, `{"role":"owner"}`},
		{"смена роли: пустая роль", http.MethodPatch,
			"/api/v1/trees/" + treeID + "/members/" + memberID, `{"role":""}`},
		{"удаление участника: не UUID", http.MethodDelete,
			"/api/v1/trees/" + treeID + "/members/not-a-uuid", ""},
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
}

func TestHandlerErrorMapping(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"валидация", trees.ErrValidation, http.StatusBadRequest, "validation_error"},
		{"не найдено", trees.ErrNotFound, http.StatusNotFound, "not_found"},
		{"запрещено", trees.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"много админов", trees.ErrTooManyAdmins, http.StatusConflict, "too_many_admins"},
		{"владелец защищён", trees.ErrOwnerProtected, http.StatusConflict, "owner_protected"},
		{"внутренняя ошибка", errors.New("connection refused"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeService{
				getFn: func(context.Context, uuid.UUID, uuid.UUID) (trees.Tree, authz.Role, error) {
					return trees.Tree{}, "", tt.err
				},
			}
			rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/trees/"+treeID.String(), "", userID)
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
	treeID := uuid.New()
	var gotTreeID uuid.UUID

	fake := &fakeService{
		getFn: func(_ context.Context, _ uuid.UUID, id uuid.UUID) (trees.Tree, authz.Role, error) {
			gotTreeID = id
			return trees.Tree{ID: id, OwnerUserID: userID}, authz.RoleTreeAdmin, nil
		},
	}
	mux := http.NewServeMux()
	trees.NewHandler(fake).Register(mux, "/api/v1/")

	rec := doRequest(t, mux, http.MethodGet, "/api/v1/trees/"+treeID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	if gotTreeID != treeID {
		t.Errorf("treeID из пути: получили %v, хотим %v", gotTreeID, treeID)
	}

	// Метод вне маршрута получает 405 от ServeMux.
	rec = doRequest(t, mux, http.MethodPost, "/api/v1/trees/"+treeID.String(), "", userID)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("статус для POST /trees/{id}: получили %d, хотим 405", rec.Code)
	}
}
