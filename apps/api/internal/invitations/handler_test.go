package invitations_test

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

	"github.com/HORHI-Inc/linorian/apps/api/internal/invitations"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

var errUnexpectedCall = errors.New("fake: неожиданный вызов сервиса")

// fakeService реализует invitations.ServiceAPI; незаданный метод считается
// ошибкой теста.
type fakeService struct {
	createFn func(ctx context.Context, actorID, treeID uuid.UUID, email string, role authz.Role) (string, invitations.Invitation, error)
	listFn   func(ctx context.Context, actorID, treeID uuid.UUID) ([]invitations.Invitation, error)
	revokeFn func(ctx context.Context, actorID, invID uuid.UUID) error
	acceptFn func(ctx context.Context, userID uuid.UUID, token string) (trees.Tree, error)
}

func (f *fakeService) Create(ctx context.Context, actorID, treeID uuid.UUID, email string, role authz.Role) (string, invitations.Invitation, error) {
	if f.createFn != nil {
		return f.createFn(ctx, actorID, treeID, email, role)
	}
	return "", invitations.Invitation{}, errUnexpectedCall
}

func (f *fakeService) List(ctx context.Context, actorID, treeID uuid.UUID) ([]invitations.Invitation, error) {
	if f.listFn != nil {
		return f.listFn(ctx, actorID, treeID)
	}
	return nil, errUnexpectedCall
}

func (f *fakeService) Revoke(ctx context.Context, actorID, invID uuid.UUID) error {
	if f.revokeFn != nil {
		return f.revokeFn(ctx, actorID, invID)
	}
	return errUnexpectedCall
}

func (f *fakeService) Accept(ctx context.Context, userID uuid.UUID, token string) (trees.Tree, error) {
	if f.acceptFn != nil {
		return f.acceptFn(ctx, userID, token)
	}
	return trees.Tree{}, errUnexpectedCall
}

func newHandler(service invitations.ServiceAPI) http.Handler {
	mux := http.NewServeMux()
	invitations.NewHandler(service).Register(mux, "/api/v1")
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

// invitationResponse — разобранный ответ на создание приглашения.
type invitationResponse struct {
	Invitation struct {
		ID         uuid.UUID  `json:"id"`
		TreeID     uuid.UUID  `json:"treeId"`
		Email      string     `json:"email"`
		Role       authz.Role `json:"role"`
		CreatedAt  time.Time  `json:"createdAt"`
		ExpiresAt  time.Time  `json:"expiresAt"`
		AcceptedAt *time.Time `json:"acceptedAt"`
	} `json:"invitation"`
	Token string `json:"token"`
}

func TestHandlerRequiresAuth(t *testing.T) {
	id := uuid.New()
	handler := newHandler(&fakeService{})
	tests := []struct {
		name, method, path, body string
	}{
		{"создание", http.MethodPost, "/api/v1/trees/" + id.String() + "/invitations", `{"email":"bob@example.com","role":"viewer"}`},
		{"список", http.MethodGet, "/api/v1/trees/" + id.String() + "/invitations", ""},
		{"отзыв", http.MethodDelete, "/api/v1/invitations/" + id.String(), ""},
		{"принятие", http.MethodPost, "/api/v1/invitations/sometoken/accept", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, handler, tt.method, tt.path, tt.body, uuid.Nil)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("статус = %d, хотим 401", rec.Code)
			}
			if got := decodeError(t, rec).Error.Code; got != "unauthorized" {
				t.Fatalf("код ошибки = %q, хотим unauthorized", got)
			}
		})
	}
}

func TestCreateHandler(t *testing.T) {
	actorID := uuid.New()
	treeID := uuid.New()
	createdAt := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	expiresAt := createdAt.Add(invitations.InvitationTTL)
	invID := uuid.New()

	fake := &fakeService{}
	fake.createFn = func(_ context.Context, gotActor, gotTree uuid.UUID, email string, role authz.Role) (string, invitations.Invitation, error) {
		if gotActor != actorID || gotTree != treeID {
			t.Fatalf("Create: получили актора %v и дерево %v", gotActor, gotTree)
		}
		if email != "bob@example.com" {
			t.Fatalf("Create: email = %q, хотим bob@example.com", email)
		}
		if role != authz.RoleEditor {
			t.Fatalf("Create: роль = %q, хотим editor", role)
		}
		return "secret-token", invitations.Invitation{
			ID:        invID,
			TreeID:    treeID,
			Email:     email,
			Role:      role,
			CreatedAt: createdAt,
			ExpiresAt: expiresAt,
		}, nil
	}

	rec := doRequest(t, newHandler(fake), http.MethodPost,
		"/api/v1/trees/"+treeID.String()+"/invitations",
		`{"email":"bob@example.com","role":"editor"}`, actorID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("статус = %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, хотим no-store", got)
	}

	var body invitationResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.Token != "secret-token" {
		t.Errorf("токен = %q, хотим secret-token", body.Token)
	}
	if body.Invitation.ID != invID || body.Invitation.TreeID != treeID {
		t.Errorf("идентификаторы приглашения: получили %v и %v", body.Invitation.ID, body.Invitation.TreeID)
	}
	if body.Invitation.Role != authz.RoleEditor || body.Invitation.Email != "bob@example.com" {
		t.Errorf("поля приглашения: получили %+v", body.Invitation)
	}
	if body.Invitation.AcceptedAt != nil {
		t.Errorf("acceptedAt нового приглашения = %v, хотим null", body.Invitation.AcceptedAt)
	}
	if !body.Invitation.ExpiresAt.Equal(expiresAt) {
		t.Errorf("expiresAt = %v, хотим %v", body.Invitation.ExpiresAt, expiresAt)
	}
}

func TestCreateHandlerRejectsInvalidInput(t *testing.T) {
	treeID := uuid.New()
	fake := &fakeService{} // сервис не должен вызываться
	tests := []struct {
		name, path, body string
		wantStatus       int
	}{
		{"неизвестная роль", "/api/v1/trees/" + treeID.String() + "/invitations", `{"email":"bob@example.com","role":"owner"}`, http.StatusBadRequest},
		{"пустая роль", "/api/v1/trees/" + treeID.String() + "/invitations", `{"email":"bob@example.com"}`, http.StatusBadRequest},
		{"битый JSON", "/api/v1/trees/" + treeID.String() + "/invitations", `{"email":`, http.StatusBadRequest},
		{"лишние данные", "/api/v1/trees/" + treeID.String() + "/invitations", `{"email":"a@b.co","role":"viewer"}{}`, http.StatusBadRequest},
		{"некорректный идентификатор дерева", "/api/v1/trees/not-a-uuid/invitations", `{"email":"a@b.co","role":"viewer"}`, http.StatusBadRequest},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := doRequest(t, newHandler(fake), http.MethodPost, tt.path, tt.body, uuid.New())
			if rec.Code != tt.wantStatus {
				t.Fatalf("статус = %d, хотим %d; тело: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != "validation_error" {
				t.Fatalf("код ошибки = %q, хотим validation_error", got)
			}
		})
	}
}

func TestListHandler(t *testing.T) {
	actorID := uuid.New()
	treeID := uuid.New()
	createdAt := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	acceptedAt := createdAt.Add(time.Hour)

	fake := &fakeService{}
	fake.listFn = func(_ context.Context, gotActor, gotTree uuid.UUID) ([]invitations.Invitation, error) {
		if gotActor != actorID || gotTree != treeID {
			t.Fatalf("List: получили актора %v и дерево %v", gotActor, gotTree)
		}
		return []invitations.Invitation{
			{ID: uuid.New(), TreeID: treeID, Email: "bob@example.com", Role: authz.RoleEditor, CreatedAt: createdAt, ExpiresAt: createdAt.Add(invitations.InvitationTTL)},
			{ID: uuid.New(), TreeID: treeID, Email: "", Role: authz.RoleViewer, CreatedAt: createdAt.Add(-time.Hour), ExpiresAt: createdAt.Add(time.Hour), AcceptedAt: &acceptedAt},
		}, nil
	}

	rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/trees/"+treeID.String()+"/invitations", "", actorID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Invitations []struct {
			ID         uuid.UUID  `json:"id"`
			Email      string     `json:"email"`
			Role       authz.Role `json:"role"`
			AcceptedAt *time.Time `json:"acceptedAt"`
		} `json:"invitations"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if len(body.Invitations) != 2 {
		t.Fatalf("приглашений = %d, хотим 2", len(body.Invitations))
	}
	if body.Invitations[0].Role != authz.RoleEditor || body.Invitations[0].AcceptedAt != nil {
		t.Errorf("первое приглашение: получили %+v", body.Invitations[0])
	}
	if body.Invitations[1].AcceptedAt == nil || !body.Invitations[1].AcceptedAt.Equal(acceptedAt) {
		t.Errorf("acceptedAt второго приглашения: получили %v, хотим %v", body.Invitations[1].AcceptedAt, acceptedAt)
	}
}

func TestListHandlerEmpty(t *testing.T) {
	treeID := uuid.New()
	fake := &fakeService{listFn: func(context.Context, uuid.UUID, uuid.UUID) ([]invitations.Invitation, error) {
		return nil, nil
	}}

	rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/trees/"+treeID.String()+"/invitations", "", uuid.New())
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200", rec.Code)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"invitations":[]}` {
		t.Fatalf("тело = %q, хотим пустой массив приглашений", got)
	}
}

func TestRevokeHandler(t *testing.T) {
	actorID := uuid.New()
	invID := uuid.New()
	fake := &fakeService{}
	fake.revokeFn = func(_ context.Context, gotActor, gotInv uuid.UUID) error {
		if gotActor != actorID || gotInv != invID {
			t.Fatalf("Revoke: получили актора %v и приглашение %v", gotActor, gotInv)
		}
		return nil
	}

	rec := doRequest(t, newHandler(fake), http.MethodDelete, "/api/v1/invitations/"+invID.String(), "", actorID)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус = %d, хотим 204; тело: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.Len() != 0 {
		t.Errorf("тело 204 не пустое: %q", rec.Body.String())
	}
}

func TestRevokeHandlerInvalidID(t *testing.T) {
	rec := doRequest(t, newHandler(&fakeService{}), http.MethodDelete, "/api/v1/invitations/not-a-uuid", "", uuid.New())
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("статус = %d, хотим 400", rec.Code)
	}
	if got := decodeError(t, rec).Error.Code; got != "validation_error" {
		t.Fatalf("код ошибки = %q, хотим validation_error", got)
	}
}

func TestAcceptHandler(t *testing.T) {
	actorID := uuid.New()
	treeID := uuid.New()
	ownerID := uuid.New()
	fake := &fakeService{}
	fake.acceptFn = func(_ context.Context, gotUser uuid.UUID, token string) (trees.Tree, error) {
		if gotUser != actorID {
			t.Fatalf("Accept: пользователь = %v, хотим %v", gotUser, actorID)
		}
		if token != "secret-token" {
			t.Fatalf("Accept: токен = %q, хотим secret-token", token)
		}
		return trees.Tree{ID: treeID, Name: "Романовы", OwnerUserID: ownerID, Visibility: "private"}, nil
	}

	rec := doRequest(t, newHandler(fake), http.MethodPost, "/api/v1/invitations/secret-token/accept", "", actorID)
	if rec.Code != http.StatusOK {
		t.Fatalf("статус = %d, хотим 200; тело: %s", rec.Code, rec.Body.String())
	}
	var body struct {
		ID          uuid.UUID `json:"id"`
		Name        string    `json:"name"`
		OwnerUserID uuid.UUID `json:"ownerUserId"`
		Visibility  string    `json:"visibility"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.ID != treeID || body.Name != "Романовы" || body.OwnerUserID != ownerID || body.Visibility != "private" {
		t.Errorf("дерево в ответе: получили %+v", body)
	}
}

func TestAcceptHandlerTooManyAdmins(t *testing.T) {
	fake := &fakeService{acceptFn: func(context.Context, uuid.UUID, string) (trees.Tree, error) {
		return trees.Tree{}, trees.ErrTooManyAdmins
	}}
	rec := doRequest(t, newHandler(fake), http.MethodPost, "/api/v1/invitations/token/accept", "", uuid.New())
	if rec.Code != http.StatusConflict {
		t.Fatalf("статус = %d, хотим 409; тело: %s", rec.Code, rec.Body.String())
	}
	if got := decodeError(t, rec).Error.Code; got != "too_many_admins" {
		t.Fatalf("код ошибки = %q, хотим too_many_admins", got)
	}
}

func TestHandlerErrorMapping(t *testing.T) {
	treeID := uuid.New()
	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{"запрещено", invitations.ErrForbidden, http.StatusForbidden, "forbidden"},
		{"не найдено", invitations.ErrNotFound, http.StatusNotFound, "not_found"},
		{"валидация", invitations.ErrValidation, http.StatusBadRequest, "validation_error"},
		{"недействительно", invitations.ErrInvitationInvalid, http.StatusBadRequest, "invitation_invalid"},
		{"истекло", invitations.ErrInvitationExpired, http.StatusGone, "invitation_expired"},
		{"лимит админов", trees.ErrTooManyAdmins, http.StatusConflict, "too_many_admins"},
		{"внутренняя ошибка", errors.New("boom"), http.StatusInternalServerError, "internal_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fake := &fakeService{listFn: func(context.Context, uuid.UUID, uuid.UUID) ([]invitations.Invitation, error) {
				return nil, tt.err
			}}
			rec := doRequest(t, newHandler(fake), http.MethodGet, "/api/v1/trees/"+treeID.String()+"/invitations", "", uuid.New())
			if rec.Code != tt.wantStatus {
				t.Fatalf("статус = %d, хотим %d; тело: %s", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if got := decodeError(t, rec).Error.Code; got != tt.wantCode {
				t.Fatalf("код ошибки = %q, хотим %q", got, tt.wantCode)
			}
		})
	}
}

func TestRegisterEmptyPrefix(t *testing.T) {
	actorID := uuid.New()
	treeID := uuid.New()
	fake := &fakeService{}
	fake.createFn = func(context.Context, uuid.UUID, uuid.UUID, string, authz.Role) (string, invitations.Invitation, error) {
		return "token", invitations.Invitation{ID: uuid.New(), TreeID: treeID, Role: authz.RoleViewer, CreatedAt: time.Now(), ExpiresAt: time.Now().Add(invitations.InvitationTTL)}, nil
	}
	mux := http.NewServeMux()
	invitations.NewHandler(fake).Register(mux, "")
	rec := doRequest(t, mux, http.MethodPost, "/trees/"+treeID.String()+"/invitations",
		`{"email":"","role":"viewer"}`, actorID)
	if rec.Code != http.StatusCreated {
		t.Fatalf("статус = %d, хотим 201; тело: %s", rec.Code, rec.Body.String())
	}
}

// TestRegisterAlongsideTrees проверяет, что маршруты приглашений не конфликтуют
// с маршрутами деревьев на одном ServeMux: wiring вешает оба пакета на один
// mux, а регистрация пересекающихся шаблонов паникует.
func TestRegisterAlongsideTrees(t *testing.T) {
	mux := http.NewServeMux()
	trees.NewHandler(nil).Register(mux, "/api/v1")
	invitations.NewHandler(&fakeService{}).Register(mux, "/api/v1")

	treeID := uuid.New()
	for _, path := range []string{
		"/api/v1/trees",
		"/api/v1/trees/" + treeID.String() + "/members",
		"/api/v1/trees/" + treeID.String() + "/invitations",
	} {
		rec := doRequest(t, mux, http.MethodGet, path, "", uuid.Nil)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("GET %s: статус = %d, хотим 401", path, rec.Code)
		}
	}
}
