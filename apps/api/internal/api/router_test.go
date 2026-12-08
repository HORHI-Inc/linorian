package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
	"github.com/HORHI-Inc/linorian/apps/api/internal/invitations"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/config"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

var errFakeUnexpected = errors.New("фейк: неожиданный вызов сервиса")

// fakeAuth реализует identity.AuthService; не заданный метод считается ошибкой.
type fakeAuth struct {
	userByTokenFn   func(ctx context.Context, token string) (identity.User, error)
	authenticateFn  func(ctx context.Context, email, password string) (identity.User, error)
	createSessionFn func(ctx context.Context, userID uuid.UUID) (string, time.Time, error)
}

func (f *fakeAuth) Register(context.Context, string, string, string) (identity.User, error) {
	return identity.User{}, errFakeUnexpected
}

func (f *fakeAuth) Authenticate(ctx context.Context, email, password string) (identity.User, error) {
	if f.authenticateFn != nil {
		return f.authenticateFn(ctx, email, password)
	}
	return identity.User{}, errFakeUnexpected
}

func (f *fakeAuth) CreateSession(ctx context.Context, userID uuid.UUID) (string, time.Time, error) {
	if f.createSessionFn != nil {
		return f.createSessionFn(ctx, userID)
	}
	return "", time.Time{}, errFakeUnexpected
}

func (f *fakeAuth) UserByToken(ctx context.Context, token string) (identity.User, error) {
	if f.userByTokenFn != nil {
		return f.userByTokenFn(ctx, token)
	}
	return identity.User{}, errFakeUnexpected
}

func (f *fakeAuth) RevokeSession(context.Context, string) error {
	return errFakeUnexpected
}

// fakeTrees реализует trees.ServiceAPI; для маршрутизации достаточно ListForUser.
type fakeTrees struct {
	listFn func(ctx context.Context, userID uuid.UUID) ([]trees.Tree, error)
}

func (f *fakeTrees) Create(context.Context, uuid.UUID, string) (trees.Tree, error) {
	return trees.Tree{}, errFakeUnexpected
}

func (f *fakeTrees) ListForUser(ctx context.Context, userID uuid.UUID) ([]trees.Tree, error) {
	if f.listFn != nil {
		return f.listFn(ctx, userID)
	}
	return nil, errFakeUnexpected
}

func (f *fakeTrees) Get(context.Context, uuid.UUID, uuid.UUID) (trees.Tree, authz.Role, error) {
	return trees.Tree{}, "", errFakeUnexpected
}

func (f *fakeTrees) Rename(context.Context, uuid.UUID, uuid.UUID, string) (trees.Tree, error) {
	return trees.Tree{}, errFakeUnexpected
}

func (f *fakeTrees) Delete(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeTrees) Members(context.Context, uuid.UUID, uuid.UUID) ([]trees.Member, error) {
	return nil, errFakeUnexpected
}

func (f *fakeTrees) SetRole(context.Context, uuid.UUID, uuid.UUID, uuid.UUID, authz.Role) error {
	return errFakeUnexpected
}

func (f *fakeTrees) RemoveMember(context.Context, uuid.UUID, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

// fakeInvitations реализует invitations.ServiceAPI; для маршрутизации
// достаточно того, что методы существуют.
type fakeInvitations struct{}

func (f *fakeInvitations) Create(context.Context, uuid.UUID, uuid.UUID, string, authz.Role) (string, invitations.Invitation, error) {
	return "", invitations.Invitation{}, errFakeUnexpected
}

func (f *fakeInvitations) List(context.Context, uuid.UUID, uuid.UUID) ([]invitations.Invitation, error) {
	return nil, errFakeUnexpected
}

func (f *fakeInvitations) Revoke(context.Context, uuid.UUID, uuid.UUID) error {
	return errFakeUnexpected
}

func (f *fakeInvitations) Accept(context.Context, uuid.UUID, string) (trees.Tree, error) {
	return trees.Tree{}, errFakeUnexpected
}

// pingerFunc подменяет проверку зависимости в healthz.
type pingerFunc func(ctx context.Context) error

func (f pingerFunc) Ping(ctx context.Context) error { return f(ctx) }

func quietLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}

func testConfig() *config.Config {
	return &config.Config{Env: "test", Port: 8080}
}

func newTestRouter(auth identity.AuthService, treeService trees.ServiceAPI) http.Handler {
	return newRouter(testConfig(), quietLogger(), "test-version", nil, auth, treeService, &fakeInvitations{})
}

func perform(handler http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func decodeErrorBody(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorResponse {
	t.Helper()
	var body httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v; тело: %q", err, rec.Body.String())
	}
	return body
}

func TestNewRouterRequiresConfig(t *testing.T) {
	t.Parallel()

	if _, err := NewRouter(Deps{}); err == nil {
		t.Fatal("NewRouter без конфигурации вернул nil-ошибку")
	}
}

func TestHealthzPublic(t *testing.T) {
	t.Parallel()

	handler, err := NewRouter(Deps{
		Cfg:     testConfig(),
		Version: "test-version",
		Logger:  quietLogger(),
	})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	rec := perform(handler, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("статус /healthz без пула: получили %d, хотим %d", rec.Code, http.StatusOK)
	}
	var body struct {
		Status  string `json:"status"`
		Version string `json:"version"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ /healthz не JSON: %v", err)
	}
	if body.Status != "ok" || body.Version != "test-version" {
		t.Errorf("ответ /healthz: %+v", body)
	}
	if got := rec.Header().Get("Cache-Control"); got == "" {
		t.Error("healthz должен запрещать кэширование")
	}
}

func TestHealthzDegraded(t *testing.T) {
	t.Parallel()

	handler := newRouter(
		testConfig(), quietLogger(), "test-version",
		pingerFunc(func(context.Context) error { return errors.New("нет соединения") }),
		&fakeAuth{}, &fakeTrees{}, &fakeInvitations{},
	)

	rec := perform(handler, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("статус /healthz с недоступной базой: получили %d, хотим %d", rec.Code, http.StatusServiceUnavailable)
	}
	var body struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ /healthz не JSON: %v", err)
	}
	if body.Status != "unavailable" || body.Reason != "database" {
		t.Errorf("ответ /healthz: %+v", body)
	}
	if strings.Contains(rec.Body.String(), "нет соединения") {
		t.Errorf("healthz раскрывает причину сбоя базы: %s", rec.Body)
	}
}

func TestProtectedRoutesRequireSession(t *testing.T) {
	t.Parallel()

	handler, err := NewRouter(Deps{Cfg: testConfig(), Logger: quietLogger()})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	treeID := uuid.New()
	tests := []struct {
		method string
		path   string
	}{
		{http.MethodGet, "/api/v1/trees"},
		{http.MethodPost, "/api/v1/trees"},
		{http.MethodGet, "/api/v1/trees/" + treeID.String()},
		{http.MethodPatch, "/api/v1/trees/" + treeID.String()},
		{http.MethodDelete, "/api/v1/trees/" + treeID.String()},
		{http.MethodGet, "/api/v1/trees/" + treeID.String() + "/members"},
		{http.MethodGet, "/api/v1/users/me"},
		{http.MethodGet, "/api/v1/unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			t.Parallel()

			rec := perform(handler, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusUnauthorized, rec.Body)
			}
			if got := decodeErrorBody(t, rec).Error.Code; got != codeUnauthorized {
				t.Errorf("код ошибки: получили %q, хотим %q", got, codeUnauthorized)
			}
			if ct := rec.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
				t.Errorf("Content-Type: получили %q, хотим JSON", ct)
			}
		})
	}
}

func TestPublicAuthRoutes(t *testing.T) {
	t.Parallel()

	handler, err := NewRouter(Deps{Cfg: testConfig(), Logger: quietLogger()})
	if err != nil {
		t.Fatalf("NewRouter: %v", err)
	}

	// Публичный маршрут не должен требовать сессии: нечитаемое тело — 400 от
	// обработчика, а не 401 от middleware.
	for _, path := range []string{"/api/v1/auth/register", "/api/v1/auth/login"} {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{"))
		rec := perform(handler, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: статус %d, хотим %d; тело: %s", path, rec.Code, http.StatusBadRequest, rec.Body)
		}
		if got := decodeErrorBody(t, rec).Error.Code; got != "bad_request" {
			t.Errorf("%s: код ошибки %q, хотим bad_request", path, got)
		}
	}

	// Выход терпит отсутствие сессии: 204 и удаление cookie.
	rec := perform(handler, httptest.NewRequest(http.MethodPost, "/api/v1/auth/logout", nil))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("logout без сессии: статус %d, хотим %d", rec.Code, http.StatusNoContent)
	}
	cookies := rec.Result().Cookies()
	found := false
	for _, cookie := range cookies {
		if cookie.Name == identity.SessionCookieName {
			found = true
			if cookie.Value != "" || cookie.MaxAge >= 0 {
				t.Errorf("cookie сессии не удалена: value=%q maxAge=%d", cookie.Value, cookie.MaxAge)
			}
		}
	}
	if !found {
		t.Error("logout не выставил удаление cookie сессии")
	}
}

func TestAuthMiddleware(t *testing.T) {
	t.Parallel()

	const token = "session-token-value"

	t.Run("пропускает пользователя", func(t *testing.T) {
		t.Parallel()

		userID := uuid.New()
		var gotToken string
		getUser := func(_ context.Context, got string) (identity.User, error) {
			gotToken = got
			return identity.User{ID: userID}, nil
		}

		called := false
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			called = true
			got, ok := authz.UserIDFrom(r.Context())
			if !ok || got != userID {
				t.Errorf("пользователь в контексте: получили %v, ok=%v; хотим %v", got, ok, userID)
			}
			w.WriteHeader(http.StatusNoContent)
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
		rec := perform(authMiddleware(next, getUser), req)

		if rec.Code != http.StatusNoContent {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusNoContent)
		}
		if !called {
			t.Error("middleware не пропустил запрос к обработчику")
		}
		if gotToken != token {
			t.Errorf("токен в getUser: получили %q, хотим %q", gotToken, token)
		}
	})

	t.Run("нет cookie", func(t *testing.T) {
		t.Parallel()

		called := false
		getUser := func(context.Context, string) (identity.User, error) {
			called = true
			return identity.User{}, nil
		}
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("обработчик не должен вызываться без сессии")
		})

		rec := perform(authMiddleware(next, getUser), httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil))
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusUnauthorized)
		}
		if called {
			t.Error("без cookie проверять токен нечего")
		}
		if got := decodeErrorBody(t, rec).Error.Code; got != codeUnauthorized {
			t.Errorf("код ошибки: получили %q, хотим %q", got, codeUnauthorized)
		}
	})

	t.Run("сессия недействительна", func(t *testing.T) {
		t.Parallel()

		getUser := func(context.Context, string) (identity.User, error) {
			return identity.User{}, identity.ErrUnauthorized
		}
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("обработчик не должен вызываться с недействительной сессией")
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
		rec := perform(authMiddleware(next, getUser), req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusUnauthorized)
		}
		if got := decodeErrorBody(t, rec).Error.Code; got != codeUnauthorized {
			t.Errorf("код ошибки: получили %q, хотим %q", got, codeUnauthorized)
		}
	})

	t.Run("ошибка проверки сессии", func(t *testing.T) {
		t.Parallel()

		getUser := func(context.Context, string) (identity.User, error) {
			return identity.User{}, errors.New("dial tcp 127.0.0.1:5432: connect: connection refused")
		}
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("обработчик не должен вызываться при сбое проверки сессии")
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
		rec := perform(authMiddleware(next, getUser), req)
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusInternalServerError)
		}
		if got := decodeErrorBody(t, rec).Error.Code; got != codeInternal {
			t.Errorf("код ошибки: получили %q, хотим %q", got, codeInternal)
		}
		if strings.Contains(rec.Body.String(), "127.0.0.1") {
			t.Errorf("ответ раскрывает адрес базы: %s", rec.Body)
		}
	})

	t.Run("пользователь без идентификатора", func(t *testing.T) {
		t.Parallel()

		getUser := func(context.Context, string) (identity.User, error) {
			return identity.User{}, nil
		}
		next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("обработчик не должен вызываться без идентификатора пользователя")
		})

		req := httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil)
		req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: token})
		rec := perform(authMiddleware(next, getUser), req)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusUnauthorized)
		}
	})
}

func TestAuthenticatedTreesRoute(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	treeID := uuid.New()

	var gotUserID uuid.UUID
	treeService := &fakeTrees{listFn: func(_ context.Context, id uuid.UUID) ([]trees.Tree, error) {
		gotUserID = id
		return []trees.Tree{{
			ID:          treeID,
			Name:        "Романовы",
			OwnerUserID: userID,
			Visibility:  "private",
		}}, nil
	}}
	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return identity.User{ID: userID, Email: "ivan@example.com"}, nil
	}}

	handler := newTestRouter(auth, treeService)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/trees", nil)
	req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
	rec := perform(handler, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusOK, rec.Body)
	}
	if gotUserID != userID {
		t.Errorf("пользователь в сервисе: получили %v, хотим %v", gotUserID, userID)
	}
	var body struct {
		Trees []struct {
			ID   uuid.UUID `json:"id"`
			Name string    `json:"name"`
		} `json:"trees"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if len(body.Trees) != 1 || body.Trees[0].ID != treeID || body.Trees[0].Name != "Романовы" {
		t.Errorf("деревья в ответе: %+v", body.Trees)
	}
}

// TestLoginCookieFlags проверяет, что флаг Secure у cookie сессии включается
// только при APP_ENV=prod: это решение о конфигурации принимает роутер.
func TestLoginCookieFlags(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	newAuth := func() *fakeAuth {
		return &fakeAuth{
			authenticateFn: func(context.Context, string, string) (identity.User, error) {
				return identity.User{ID: userID, Email: "ivan@example.com"}, nil
			},
			createSessionFn: func(context.Context, uuid.UUID) (string, time.Time, error) {
				return "session-token-value", time.Now().Add(time.Hour), nil
			},
		}
	}

	tests := []struct {
		env        string
		wantSecure bool
	}{
		{"prod", true},
		{"test", false},
		{"dev", false},
	}
	for _, tt := range tests {
		t.Run(tt.env, func(t *testing.T) {
			t.Parallel()

			handler := newRouter(&config.Config{Env: tt.env}, quietLogger(), "test-version", nil, newAuth(), &fakeTrees{}, &fakeInvitations{})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login",
				strings.NewReader(`{"email":"ivan@example.com","password":"correct horse battery staple"}`))
			req.Header.Set("Content-Type", "application/json")
			rec := perform(handler, req)

			if rec.Code != http.StatusOK {
				t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusOK, rec.Body)
			}
			var sessionCookie *http.Cookie
			for _, cookie := range rec.Result().Cookies() {
				if cookie.Name == identity.SessionCookieName {
					sessionCookie = cookie
				}
			}
			if sessionCookie == nil {
				t.Fatal("успешный вход не поставил cookie сессии")
			}
			if sessionCookie.Secure != tt.wantSecure {
				t.Errorf("Secure: получили %v, хотим %v", sessionCookie.Secure, tt.wantSecure)
			}
			if !sessionCookie.HttpOnly {
				t.Error("cookie сессии должен быть HttpOnly")
			}
			if sessionCookie.SameSite != http.SameSiteLaxMode {
				t.Errorf("SameSite: получили %v, хотим Lax", sessionCookie.SameSite)
			}
			if sessionCookie.Path != "/" {
				t.Errorf("Path: получили %q, хотим /", sessionCookie.Path)
			}
		})
	}
}

func TestAuthenticatedMeRoute(t *testing.T) {
	t.Parallel()

	user := identity.User{
		ID:          uuid.New(),
		Email:       "ivan@example.com",
		DisplayName: "Иван",
		CreatedAt:   time.Now().UTC(),
	}
	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return user, nil
	}}

	handler := newTestRouter(auth, &fakeTrees{})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
	req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
	rec := perform(handler, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusOK, rec.Body)
	}
	var body struct {
		ID    uuid.UUID `json:"id"`
		Email string    `json:"email"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON: %v", err)
	}
	if body.ID != user.ID || body.Email != user.Email {
		t.Errorf("пользователь в ответе: %+v", body)
	}
}

func TestInvitationsRoutesMounted(t *testing.T) {
	t.Parallel()

	userID := uuid.New()
	auth := &fakeAuth{userByTokenFn: func(context.Context, string) (identity.User, error) {
		return identity.User{ID: userID}, nil
	}}
	handler := newTestRouter(auth, &fakeTrees{})

	treeID := uuid.New()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/trees/"+treeID.String()+"/invitations", http.NoBody)
	req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
	rec := perform(handler, req)

	// Пустое тело отсекает сам обработчик приглашений: 400, а не 404 —
	// значит маршрут смонтирован под защищённым префиксом.
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("статус: получили %d, хотим %d (тело: %s)", rec.Code, http.StatusBadRequest, rec.Body.String())
	}
}
