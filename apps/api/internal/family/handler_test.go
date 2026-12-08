package family_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/family"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

var errUnexpectedCall = errors.New("fake: неожиданный вызов сервиса")

// fakeService реализует family.ServiceAPI; незаданный метод считается ошибкой.
type fakeService struct {
	createUnionFn   func(ctx context.Context, actorID, treeID uuid.UUID, in family.UnionInput, partners []family.PartnerInput) (family.Union, error)
	getUnionFn      func(ctx context.Context, userID, unionID uuid.UUID) (family.Union, []family.Partner, error)
	updateUnionFn   func(ctx context.Context, actorID, unionID uuid.UUID, in family.UnionInput) (family.Union, error)
	deleteUnionFn   func(ctx context.Context, actorID, unionID uuid.UUID) error
	listUnionsFn    func(ctx context.Context, userID, treeID uuid.UUID) ([]family.Union, error)
	addPartnerFn    func(ctx context.Context, actorID, unionID, personID uuid.UUID) error
	removePartnerFn func(ctx context.Context, actorID, unionID, personID uuid.UUID) error
	createLinkFn    func(ctx context.Context, actorID, treeID uuid.UUID, in family.LinkInput) (family.Link, error)
	listLinksFn     func(ctx context.Context, userID, treeID uuid.UUID) ([]family.Link, error)
	deleteLinkFn    func(ctx context.Context, actorID, linkID uuid.UUID) error
}

func (f *fakeService) CreateUnion(ctx context.Context, actorID, treeID uuid.UUID, in family.UnionInput, partners []family.PartnerInput) (family.Union, error) {
	if f.createUnionFn != nil {
		return f.createUnionFn(ctx, actorID, treeID, in, partners)
	}
	return family.Union{}, errUnexpectedCall
}

func (f *fakeService) GetUnion(ctx context.Context, userID, unionID uuid.UUID) (family.Union, []family.Partner, error) {
	if f.getUnionFn != nil {
		return f.getUnionFn(ctx, userID, unionID)
	}
	return family.Union{}, nil, errUnexpectedCall
}

func (f *fakeService) UpdateUnion(ctx context.Context, actorID, unionID uuid.UUID, in family.UnionInput) (family.Union, error) {
	if f.updateUnionFn != nil {
		return f.updateUnionFn(ctx, actorID, unionID, in)
	}
	return family.Union{}, errUnexpectedCall
}

func (f *fakeService) DeleteUnion(ctx context.Context, actorID, unionID uuid.UUID) error {
	if f.deleteUnionFn != nil {
		return f.deleteUnionFn(ctx, actorID, unionID)
	}
	return errUnexpectedCall
}

func (f *fakeService) ListUnions(ctx context.Context, userID, treeID uuid.UUID) ([]family.Union, error) {
	if f.listUnionsFn != nil {
		return f.listUnionsFn(ctx, userID, treeID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) AddPartner(ctx context.Context, actorID, unionID, personID uuid.UUID) error {
	if f.addPartnerFn != nil {
		return f.addPartnerFn(ctx, actorID, unionID, personID)
	}
	return errUnexpectedCall
}

func (f *fakeService) RemovePartner(ctx context.Context, actorID, unionID, personID uuid.UUID) error {
	if f.removePartnerFn != nil {
		return f.removePartnerFn(ctx, actorID, unionID, personID)
	}
	return errUnexpectedCall
}

func (f *fakeService) CreateLink(ctx context.Context, actorID, treeID uuid.UUID, in family.LinkInput) (family.Link, error) {
	if f.createLinkFn != nil {
		return f.createLinkFn(ctx, actorID, treeID, in)
	}
	return family.Link{}, errUnexpectedCall
}

func (f *fakeService) ListLinks(ctx context.Context, userID, treeID uuid.UUID) ([]family.Link, error) {
	if f.listLinksFn != nil {
		return f.listLinksFn(ctx, userID, treeID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) DeleteLink(ctx context.Context, actorID, linkID uuid.UUID) error {
	if f.deleteLinkFn != nil {
		return f.deleteLinkFn(ctx, actorID, linkID)
	}
	return errUnexpectedCall
}

func newHandler(service family.ServiceAPI) http.Handler {
	mux := http.NewServeMux()
	family.NewHandler(service).Register(mux, "/api/v1")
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
	unionID := uuid.New()
	treeID := uuid.New()
	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"список союзов", http.MethodGet, "/api/v1/trees/" + treeID.String() + "/family-unions", ""},
		{"создание союза", http.MethodPost, "/api/v1/trees/" + treeID.String() + "/family-unions", `{}`},
		{"чтение союза", http.MethodGet, "/api/v1/family-unions/" + unionID.String(), ""},
		{"правка союза", http.MethodPatch, "/api/v1/family-unions/" + unionID.String(), `{}`},
		{"удаление союза", http.MethodDelete, "/api/v1/family-unions/" + unionID.String(), ""},
		{"добавление партнёра", http.MethodPost,
			"/api/v1/family-unions/" + unionID.String() + "/partners", `{}`},
		{"удаление партнёра", http.MethodDelete,
			"/api/v1/family-unions/" + unionID.String() + "/partners/" + uuid.NewString(), ""},
		{"список связей", http.MethodGet, "/api/v1/trees/" + treeID.String() + "/parent-child-links", ""},
		{"создание связи", http.MethodPost, "/api/v1/trees/" + treeID.String() + "/parent-child-links", `{}`},
		{"удаление связи", http.MethodDelete, "/api/v1/parent-child-links/" + uuid.NewString(), ""},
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

func TestHandlerCreateUnion(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	unionID := uuid.New()
	personA := uuid.New()
	personB := uuid.New()
	dateID := uuid.New()
	var (
		gotInput    family.UnionInput
		gotPartners []family.PartnerInput
	)

	fake := &fakeService{
		createUnionFn: func(_ context.Context, actorID, gotTreeID uuid.UUID, in family.UnionInput, partners []family.PartnerInput) (family.Union, error) {
			if actorID != userID || gotTreeID != treeID {
				t.Errorf("получили actor=%v tree=%v, хотим %v %v", actorID, gotTreeID, userID, treeID)
			}
			gotInput = in
			gotPartners = partners
			return family.Union{
				ID:          unionID,
				TreeID:      treeID,
				Kind:        in.Kind,
				Status:      in.Status,
				StartDateID: in.StartDateID,
				PlaceText:   in.PlaceText,
				Version:     1,
			}, nil
		},
	}

	body := `{"kind":"marriage","status":"current","startDateId":"` + dateID.String() +
		`","placeText":"Москва","partners":[{"personId":"` + personA.String() +
		`","role":"spouse","position":1},{"personId":"` + personB.String() + `"}]}`
	rec := doRequest(t, newHandler(fake), http.MethodPost,
		"/api/v1/trees/"+treeID.String()+"/family-unions", body, userID)

	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.Kind != "marriage" || gotInput.Status != "current" || gotInput.PlaceText != "Москва" {
		t.Errorf("вход союза: получили %+v", gotInput)
	}
	if gotInput.StartDateID == nil || *gotInput.StartDateID != dateID {
		t.Errorf("startDateId: получили %v, хотим %v", gotInput.StartDateID, dateID)
	}
	if len(gotPartners) != 2 || gotPartners[0].PersonID != personA || gotPartners[0].Role != "spouse" ||
		gotPartners[0].Position != 1 || gotPartners[1].PersonID != personB {
		t.Errorf("партнёры: получили %+v", gotPartners)
	}

	var resp struct {
		ID      uuid.UUID `json:"id"`
		TreeID  uuid.UUID `json:"treeId"`
		Kind    string    `json:"kind"`
		Status  string    `json:"status"`
		Version int64     `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if resp.ID != unionID || resp.TreeID != treeID || resp.Kind != "marriage" || resp.Status != "current" || resp.Version != 1 {
		t.Errorf("ответ: получили %+v", resp)
	}
}

func TestHandlerListUnions(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	t.Run("один союз", func(t *testing.T) {
		fake := &fakeService{
			listUnionsFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID) ([]family.Union, error) {
				if gotUserID != userID || gotTreeID != treeID {
					t.Errorf("получили user=%v tree=%v", gotUserID, gotTreeID)
				}
				return []family.Union{{
					ID: uuid.New(), TreeID: treeID, Kind: "marriage", Status: "current", Version: 1,
				}}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/family-unions", "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Unions []struct {
				ID   uuid.UUID `json:"id"`
				Kind string    `json:"kind"`
			} `json:"unions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if len(body.Unions) != 1 || body.Unions[0].Kind != "marriage" {
			t.Errorf("союзы: получили %+v", body.Unions)
		}
	})

	t.Run("пустой список — пустой массив", func(t *testing.T) {
		fake := &fakeService{
			listUnionsFn: func(context.Context, uuid.UUID, uuid.UUID) ([]family.Union, error) {
				return []family.Union{}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/family-unions", "", userID)
		var body struct {
			Unions []json.RawMessage `json:"unions"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if body.Unions == nil {
			t.Errorf("unions должен быть [], получили null: %s", rec.Body.String())
		}
	})
}

func TestHandlerGetUnion(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	unionID := uuid.New()
	personID := uuid.New()

	fake := &fakeService{
		getUnionFn: func(_ context.Context, gotUserID, gotUnionID uuid.UUID) (family.Union, []family.Partner, error) {
			if gotUserID != userID || gotUnionID != unionID {
				t.Errorf("получили user=%v union=%v", gotUserID, gotUnionID)
			}
			return family.Union{ID: unionID, TreeID: treeID, Kind: "marriage", Version: 3},
				[]family.Partner{{UnionID: unionID, PersonID: personID, Role: "spouse", Position: 1}}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/family-unions/"+unionID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		ID       uuid.UUID `json:"id"`
		Kind     string    `json:"kind"`
		Version  int64     `json:"version"`
		Partners []struct {
			PersonID uuid.UUID `json:"personId"`
			Role     string    `json:"role"`
			Position int       `json:"position"`
		} `json:"partners"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.ID != unionID || body.Kind != "marriage" || body.Version != 3 {
		t.Errorf("союз: получили %+v", body)
	}
	if len(body.Partners) != 1 || body.Partners[0].PersonID != personID ||
		body.Partners[0].Role != "spouse" || body.Partners[0].Position != 1 {
		t.Errorf("партнёры: получили %+v", body.Partners)
	}
}

func TestHandlerUpdateUnion(t *testing.T) {
	userID := uuid.New()
	unionID := uuid.New()
	var gotInput family.UnionInput

	fake := &fakeService{
		updateUnionFn: func(_ context.Context, actorID, gotUnionID uuid.UUID, in family.UnionInput) (family.Union, error) {
			if actorID != userID || gotUnionID != unionID {
				t.Errorf("получили actor=%v union=%v", actorID, gotUnionID)
			}
			gotInput = in
			return family.Union{ID: unionID, Kind: in.Kind, Status: in.Status, Version: in.Version + 1}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodPatch, "/api/v1/family-unions/"+unionID.String(),
		`{"kind":"partnership","status":"divorced","version":4}`, userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.Kind != "partnership" || gotInput.Status != "divorced" || gotInput.Version != 4 {
		t.Errorf("вход: получили %+v", gotInput)
	}

	var body struct {
		Version int64 `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.Version != 5 {
		t.Errorf("версия в ответе: получили %d, хотим 5", body.Version)
	}
}

func TestHandlerDeleteUnion(t *testing.T) {
	userID := uuid.New()
	unionID := uuid.New()
	called := false

	fake := &fakeService{
		deleteUnionFn: func(_ context.Context, actorID, gotUnionID uuid.UUID) error {
			if actorID != userID || gotUnionID != unionID {
				t.Errorf("получили actor=%v union=%v", actorID, gotUnionID)
			}
			called = true
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodDelete, "/api/v1/family-unions/"+unionID.String(), "", userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if !called {
		t.Error("сервис DeleteUnion не вызван")
	}
	if rec.Body.Len() != 0 {
		t.Errorf("у 204 не должно быть тела, получили %q", rec.Body.String())
	}
}

func TestHandlerAddPartner(t *testing.T) {
	userID := uuid.New()
	unionID := uuid.New()
	personID := uuid.New()
	called := false

	fake := &fakeService{
		addPartnerFn: func(_ context.Context, actorID, gotUnionID, gotPersonID uuid.UUID) error {
			if actorID != userID || gotUnionID != unionID || gotPersonID != personID {
				t.Errorf("получили actor=%v union=%v person=%v", actorID, gotUnionID, gotPersonID)
			}
			called = true
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodPost,
		"/api/v1/family-unions/"+unionID.String()+"/partners",
		`{"personId":"`+personID.String()+`"}`, userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if !called {
		t.Error("сервис AddPartner не вызван")
	}
}

func TestHandlerRemovePartner(t *testing.T) {
	userID := uuid.New()
	unionID := uuid.New()
	personID := uuid.New()
	called := false

	fake := &fakeService{
		removePartnerFn: func(_ context.Context, actorID, gotUnionID, gotPersonID uuid.UUID) error {
			if actorID != userID || gotUnionID != unionID || gotPersonID != personID {
				t.Errorf("получили actor=%v union=%v person=%v", actorID, gotUnionID, gotPersonID)
			}
			called = true
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodDelete,
		"/api/v1/family-unions/"+unionID.String()+"/partners/"+personID.String(), "", userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if !called {
		t.Error("сервис RemovePartner не вызван")
	}
}

func TestHandlerCreateLink(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	parentID := uuid.New()
	childID := uuid.New()
	linkID := uuid.New()
	var gotInput family.LinkInput

	fake := &fakeService{
		createLinkFn: func(_ context.Context, actorID, gotTreeID uuid.UUID, in family.LinkInput) (family.Link, error) {
			if actorID != userID || gotTreeID != treeID {
				t.Errorf("получили actor=%v tree=%v", actorID, gotTreeID)
			}
			gotInput = in
			return family.Link{
				ID: linkID, TreeID: treeID, ParentID: in.ParentID, ChildID: in.ChildID,
				Kind: in.Kind, Certainty: in.Certainty, Notes: in.Notes,
			}, nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodPost,
		"/api/v1/trees/"+treeID.String()+"/parent-child-links",
		`{"parentId":"`+parentID.String()+`","childId":"`+childID.String()+
			`","kind":"biological","certainty":"confirmed","notes":"метрика"}`, userID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
	if gotInput.ParentID != parentID || gotInput.ChildID != childID ||
		gotInput.Kind != "biological" || gotInput.Certainty != "confirmed" || gotInput.Notes != "метрика" {
		t.Errorf("вход связи: получили %+v", gotInput)
	}

	var body struct {
		ID        uuid.UUID `json:"id"`
		ParentID  uuid.UUID `json:"parentId"`
		ChildID   uuid.UUID `json:"childId"`
		Kind      string    `json:"kind"`
		Certainty string    `json:"certainty"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.ID != linkID || body.ParentID != parentID || body.ChildID != childID ||
		body.Kind != "biological" || body.Certainty != "confirmed" {
		t.Errorf("ответ: получили %+v", body)
	}
}

func TestHandlerListLinks(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	t.Run("пустой список — пустой массив", func(t *testing.T) {
		fake := &fakeService{
			listLinksFn: func(_ context.Context, gotUserID, gotTreeID uuid.UUID) ([]family.Link, error) {
				if gotUserID != userID || gotTreeID != treeID {
					t.Errorf("получили user=%v tree=%v", gotUserID, gotTreeID)
				}
				return []family.Link{}, nil
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodGet,
			"/api/v1/trees/"+treeID.String()+"/parent-child-links", "", userID)
		if rec.Code != http.StatusOK {
			t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
		}
		var body struct {
			Links []json.RawMessage `json:"links"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("ответ не JSON: %v", err)
		}
		if body.Links == nil {
			t.Errorf("links должен быть [], получили null: %s", rec.Body.String())
		}
	})
}

func TestHandlerDeleteLink(t *testing.T) {
	userID := uuid.New()
	linkID := uuid.New()
	called := false

	fake := &fakeService{
		deleteLinkFn: func(_ context.Context, actorID, gotLinkID uuid.UUID) error {
			if actorID != userID || gotLinkID != linkID {
				t.Errorf("получили actor=%v link=%v", actorID, gotLinkID)
			}
			called = true
			return nil
		},
	}
	rec := doRequest(t, newHandler(fake), http.MethodDelete,
		"/api/v1/parent-child-links/"+linkID.String(), "", userID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if !called {
		t.Error("сервис DeleteLink не вызван")
	}
}

func TestHandlerValidation(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.NewString()
	unionID := uuid.NewString()
	personID := uuid.NewString()

	tests := []struct {
		name   string
		method string
		path   string
		body   string
	}{
		{"создание союза: битый JSON", http.MethodPost,
			"/api/v1/trees/" + treeID + "/family-unions", `{"kind":`},
		{"создание союза: пустое тело", http.MethodPost,
			"/api/v1/trees/" + treeID + "/family-unions", ""},
		{"создание союза: два объекта", http.MethodPost,
			"/api/v1/trees/" + treeID + "/family-unions", `{"kind":"marriage"}{"kind":"unknown"}`},
		{"создание союза: дата не UUID", http.MethodPost,
			"/api/v1/trees/" + treeID + "/family-unions", `{"startDateId":"вчера"}`},
		{"создание союза: персона не UUID", http.MethodPost,
			"/api/v1/trees/" + treeID + "/family-unions", `{"partners":[{"personId":"я"}]}`},
		{"список союзов: не UUID дерева", http.MethodGet,
			"/api/v1/trees/not-a-uuid/family-unions", ""},
		{"чтение союза: не UUID", http.MethodGet, "/api/v1/family-unions/not-a-uuid", ""},
		{"правка союза: не UUID", http.MethodPatch, "/api/v1/family-unions/not-a-uuid", `{}`},
		{"добавление партнёра: битый JSON", http.MethodPost,
			"/api/v1/family-unions/" + unionID + "/partners", `{"personId":`},
		{"добавление партнёра: персона не UUID", http.MethodPost,
			"/api/v1/family-unions/" + unionID + "/partners", `{"personId":"я"}`},
		{"удаление партнёра: не UUID персоны", http.MethodDelete,
			"/api/v1/family-unions/" + unionID + "/partners/not-a-uuid", ""},
		{"создание связи: родитель не UUID", http.MethodPost,
			"/api/v1/trees/" + treeID + "/parent-child-links", `{"parentId":"папа"}`},
		{"список связей: не UUID дерева", http.MethodGet,
			"/api/v1/trees/not-a-uuid/parent-child-links", ""},
		{"удаление связи: не UUID", http.MethodDelete, "/api/v1/parent-child-links/not-a-uuid", ""},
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

	// Нулевой personId в теле — доменная ошибка валидации, её отдаёт сервис.
	t.Run("добавление партнёра: нулевой personId от сервиса", func(t *testing.T) {
		fake := &fakeService{
			addPartnerFn: func(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
				return family.ErrValidation
			},
		}
		rec := doRequest(t, newHandler(fake), http.MethodPost,
			"/api/v1/family-unions/"+unionID+"/partners", `{"personId":"`+personID+`"}`, userID)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("статус: получили %d, хотим 400; тело: %s", rec.Code, rec.Body.String())
		}
	})
}

func TestHandlerErrorMapping(t *testing.T) {
	userID := uuid.New()
	unionID := uuid.New()

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"валидация", family.ErrValidation, http.StatusBadRequest, "validation_error"},
		{"не найдено", family.ErrNotFound, http.StatusNotFound, "not_found"},
		{"запрещено", family.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"дубликат", family.ErrConflict, http.StatusConflict, "conflict"},
		{"конфликт версий", family.ErrVersionConflict, http.StatusConflict, "conflict"},
		{"внутренняя ошибка", errors.New("connection refused"), http.StatusInternalServerError, "internal_error"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeService{
				getUnionFn: func(context.Context, uuid.UUID, uuid.UUID) (family.Union, []family.Partner, error) {
					return family.Union{}, nil, tt.err
				},
			}
			rec := doRequest(t, newHandler(fake), http.MethodGet,
				"/api/v1/family-unions/"+unionID.String(), "", userID)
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
	unionID := uuid.New()

	fake := &fakeService{
		getUnionFn: func(_ context.Context, _ uuid.UUID, id uuid.UUID) (family.Union, []family.Partner, error) {
			return family.Union{ID: id}, nil, nil
		},
	}
	mux := http.NewServeMux()
	family.NewHandler(fake).Register(mux, "/api/v1/")

	rec := doRequest(t, mux, http.MethodGet, "/api/v1/family-unions/"+unionID.String(), "", userID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}

	// Метод вне маршрута получает 405 от ServeMux.
	rec = doRequest(t, mux, http.MethodPut, "/api/v1/family-unions/"+unionID.String(), "", userID)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("статус для PUT: получили %d, хотим 405", rec.Code)
	}

	// Маршрут другого дерева на месте: список союзов.
	fake.listUnionsFn = func(context.Context, uuid.UUID, uuid.UUID) ([]family.Union, error) {
		return nil, nil
	}
	rec = doRequest(t, mux, http.MethodGet, "/api/v1/trees/"+treeID.String()+"/family-unions", "", userID)
	if rec.Code != http.StatusOK {
		t.Errorf("статус списка: получили %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
}
