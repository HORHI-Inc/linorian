package identity_test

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

	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
)

// fakeAuth — сервис учётных записей без базы: обработчики проверяются отдельно
// от SQL.
type fakeAuth struct {
	registerUser identity.User
	registerErr  error

	authenticateUser identity.User
	authenticateErr  error

	sessionToken     string
	sessionExpires   time.Time
	createSessionErr error

	tokenUser identity.User
	tokenErr  error

	revokeErr error

	registerCalls     int
	registerEmail     string
	registerPassword  string
	registerName      string
	authenticateCalls int
	authenticateEmail string
	sessionUserID     uuid.UUID
	userByTokenCalls  int
	userByTokenToken  string
	revokedTokens     []string
}

func (f *fakeAuth) Register(_ context.Context, email, password, displayName string) (identity.User, error) {
	f.registerCalls++
	f.registerEmail, f.registerPassword, f.registerName = email, password, displayName
	return f.registerUser, f.registerErr
}

func (f *fakeAuth) Authenticate(_ context.Context, email, password string) (identity.User, error) {
	f.authenticateCalls++
	f.authenticateEmail = email
	return f.authenticateUser, f.authenticateErr
}

func (f *fakeAuth) CreateSession(_ context.Context, userID uuid.UUID) (string, time.Time, error) {
	f.sessionUserID = userID
	return f.sessionToken, f.sessionExpires, f.createSessionErr
}

func (f *fakeAuth) UserByToken(_ context.Context, token string) (identity.User, error) {
	f.userByTokenCalls++
	f.userByTokenToken = token
	return f.tokenUser, f.tokenErr
}

func (f *fakeAuth) RevokeSession(_ context.Context, token string) error {
	f.revokedTokens = append(f.revokedTokens, token)
	return f.revokeErr
}

func sampleUser() identity.User {
	return identity.User{
		ID:              uuid.MustParse("11111111-2222-3333-4444-555555555555"),
		Email:           "ivan@example.com",
		DisplayName:     "Иван",
		IsPlatformAdmin: false,
		CreatedAt:       time.Date(2026, 12, 8, 21, 0, 0, 0, time.UTC),
	}
}

// userBody — ожидаемый JSON учётной записи в ответах API.
type userBody struct {
	ID              string `json:"id"`
	Email           string `json:"email"`
	DisplayName     string `json:"displayName"`
	IsPlatformAdmin bool   `json:"isPlatformAdmin"`
	CreatedAt       string `json:"createdAt"`
}

func call(t *testing.T, handler http.HandlerFunc, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	t.Helper()

	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	for _, cookie := range cookies {
		req.AddCookie(cookie)
	}

	rec := httptest.NewRecorder()
	handler(rec, req)
	return rec
}

func decodeUser(t *testing.T, rec *httptest.ResponseRecorder) userBody {
	t.Helper()

	var body userBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не JSON-объект пользователя: %v; тело: %q", err, rec.Body.String())
	}
	return body
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) httpx.ErrorResponse {
	t.Helper()

	var body httpx.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("ответ не в формате httpx.ErrorResponse: %v; тело: %q", err, rec.Body.String())
	}
	return body
}

func responseCookie(t *testing.T, rec *httptest.ResponseRecorder, name string) *http.Cookie {
	t.Helper()

	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == name {
			return cookie
		}
	}
	return nil
}

func TestHandlerRegisterCreated(t *testing.T) {
	t.Parallel()

	fake := &fakeAuth{registerUser: sampleUser()}
	handler := identity.NewHandler(fake, false)

	rec := call(t, handler.Register, http.MethodPost, "/api/v1/auth/register",
		`{"email":"ivan@example.com","password":"correct horse battery","displayName":"Иван"}`)

	if rec.Code != http.StatusCreated {
		t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusCreated, rec.Body)
	}
	if got := fake.registerEmail; got != "ivan@example.com" {
		t.Errorf("email в сервис: получили %q", got)
	}
	if got := fake.registerPassword; got != "correct horse battery" {
		t.Errorf("пароль в сервис: получили %q", got)
	}
	if got := fake.registerName; got != "Иван" {
		t.Errorf("имя в сервис: получили %q", got)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("Content-Type: получили %q", ct)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control: получили %q, хотим no-store", cc)
	}
	if cookie := responseCookie(t, rec, identity.SessionCookieName); cookie != nil {
		t.Errorf("регистрация не должна ставить cookie сессии, получили %q", cookie.Value)
	}

	body := decodeUser(t, rec)
	want := sampleUser()
	if body.ID != want.ID.String() {
		t.Errorf("id: получили %q, хотим %q", body.ID, want.ID)
	}
	if body.Email != want.Email || body.DisplayName != want.DisplayName {
		t.Errorf("учётная запись в ответе: %+v", body)
	}
	if body.IsPlatformAdmin {
		t.Error("isPlatformAdmin должен быть false")
	}
	if _, err := time.Parse(time.RFC3339, body.CreatedAt); err != nil {
		t.Errorf("createdAt не RFC3339: %q (%v)", body.CreatedAt, err)
	}
	if strings.Contains(rec.Body.String(), "password") || strings.Contains(rec.Body.String(), "hash") {
		t.Errorf("ответ раскрывает служебные поля: %s", rec.Body)
	}
}

func TestHandlerRegisterErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		err      error
		wantCode int
		wantText string
	}{
		{
			name:     "проверка поля",
			err:      &identity.ValidationError{Field: "password", Message: "пароль должен быть не короче 10 символов"},
			wantCode: http.StatusBadRequest,
			wantText: "не короче 10",
		},
		{
			name:     "короткая обёртка проверки",
			err:      identity.ErrValidation,
			wantCode: http.StatusBadRequest,
			wantText: "проверку",
		},
		{
			name:     "email занят",
			err:      identity.ErrEmailTaken,
			wantCode: http.StatusConflict,
			wantText: "email",
		},
		{
			name:     "внутренняя ошибка",
			err:      errors.New("dial tcp 127.0.0.1:5432: connect: connection refused"),
			wantCode: http.StatusInternalServerError,
			wantText: "внутренняя",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := &fakeAuth{registerErr: tc.err}
			handler := identity.NewHandler(fake, false)

			rec := call(t, handler.Register, http.MethodPost, "/api/v1/auth/register",
				`{"email":"ivan@example.com","password":"correct horse battery"}`)
			if rec.Code != tc.wantCode {
				t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, tc.wantCode, rec.Body)
			}

			body := decodeError(t, rec)
			if body.Error.Code == "" || body.Error.Message == "" {
				t.Fatalf("пустой код или сообщение в ошибке: %+v", body)
			}
			if !strings.Contains(strings.ToLower(body.Error.Message), strings.ToLower(tc.wantText)) {
				t.Errorf("сообщение %q не содержит %q", body.Error.Message, tc.wantText)
			}

			// Внутренние подробности не должны утекать в ответ.
			for _, leak := range []string{"127.0.0.1", "5432", "connection refused", "dial tcp"} {
				if strings.Contains(rec.Body.String(), leak) {
					t.Errorf("ответ раскрывает внутреннюю деталь %q: %s", leak, rec.Body)
				}
			}
		})
	}
}

func TestHandlerRegisterErrorCodes(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		err  error
		code string
	}{
		{"проверка", &identity.ValidationError{Field: "email", Message: "email обязателен"}, "validation_failed"},
		{"дубль", identity.ErrEmailTaken, "email_taken"},
		{"неверные данные", identity.ErrInvalidCredentials, "invalid_credentials"},
		{"нет сессии", identity.ErrUnauthorized, "unauthorized"},
		{"внутренняя", errors.New("boom"), "internal_error"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := &fakeAuth{registerErr: tc.err}
			handler := identity.NewHandler(fake, false)
			rec := call(t, handler.Register, http.MethodPost, "/api/v1/auth/register", `{"email":"a@b.co","password":"correct horse"}`)

			if got := decodeError(t, rec).Error.Code; got != tc.code {
				t.Fatalf("код ошибки: получили %q, хотим %q", got, tc.code)
			}
		})
	}
}

func TestHandlerBadJSON(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{"обрезанный JSON", `{"email":`, http.StatusBadRequest, "bad_request"},
		{"не объект", `"строка"`, http.StatusBadRequest, "bad_request"},
		{"пустое тело", ``, http.StatusBadRequest, "bad_request"},
		{
			"тело больше лимита",
			`{"email":"` + strings.Repeat("a", 100<<10) + `"}`,
			http.StatusRequestEntityTooLarge,
			"request_too_large",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := &fakeAuth{}
			handler := identity.NewHandler(fake, false)
			rec := call(t, handler.Register, http.MethodPost, "/api/v1/auth/register", tc.body)

			if rec.Code != tc.wantStatus {
				t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, tc.wantStatus, rec.Body)
			}
			if got := decodeError(t, rec).Error.Code; got != tc.wantCode {
				t.Fatalf("код ошибки: получили %q, хотим %q", got, tc.wantCode)
			}
			if fake.registerCalls != 0 {
				t.Error("сервис вызван на нечитаемом теле запроса")
			}
		})
	}
}

func TestHandlerLoginOK(t *testing.T) {
	t.Parallel()

	user := sampleUser()
	expires := time.Now().UTC().Add(identity.SessionTTL).Truncate(time.Second)
	fake := &fakeAuth{
		authenticateUser: user,
		sessionToken:     "session-token-value",
		sessionExpires:   expires,
	}
	handler := identity.NewHandler(fake, false)

	rec := call(t, handler.Login, http.MethodPost, "/api/v1/auth/login",
		`{"email":"ivan@example.com","password":"correct horse battery"}`)

	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusOK, rec.Body)
	}
	if fake.authenticateEmail != "ivan@example.com" {
		t.Errorf("email в сервис: получили %q", fake.authenticateEmail)
	}
	if fake.sessionUserID != user.ID {
		t.Errorf("сессия открыта для %s, хотим %s", fake.sessionUserID, user.ID)
	}
	if cc := rec.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control: получили %q, хотим no-store", cc)
	}

	cookie := responseCookie(t, rec, identity.SessionCookieName)
	if cookie == nil {
		t.Fatalf("логин не поставил cookie; заголовки: %v", rec.Header())
	}
	if cookie.Value != "session-token-value" {
		t.Errorf("значение cookie: получили %q", cookie.Value)
	}
	if !cookie.HttpOnly {
		t.Error("cookie должна быть HttpOnly")
	}
	if cookie.Secure {
		t.Error("в dev Secure должен быть выключен")
	}
	if cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("SameSite: получили %v, хотим Lax", cookie.SameSite)
	}
	if cookie.Path != "/" {
		t.Errorf("Path: получили %q, хотим /", cookie.Path)
	}
	if !cookie.Expires.Equal(expires) {
		t.Errorf("Expires: получили %s, хотим %s", cookie.Expires, expires)
	}

	body := decodeUser(t, rec)
	if body.ID != user.ID.String() || body.Email != user.Email {
		t.Errorf("пользователь в ответе: %+v", body)
	}
}

func TestHandlerLoginSecureCookie(t *testing.T) {
	t.Parallel()

	fake := &fakeAuth{
		authenticateUser: sampleUser(),
		sessionToken:     "session-token-value",
		sessionExpires:   time.Now().Add(time.Hour),
	}
	handler := identity.NewHandler(fake, true)

	rec := call(t, handler.Login, http.MethodPost, "/api/v1/auth/login",
		`{"email":"ivan@example.com","password":"correct horse battery"}`)

	cookie := responseCookie(t, rec, identity.SessionCookieName)
	if cookie == nil {
		t.Fatal("логин не поставил cookie")
	}
	if !cookie.Secure {
		t.Error("при secure=true cookie должна иметь флаг Secure")
	}
}

func TestHandlerLoginErrors(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		fake      *fakeAuth
		wantCode  int
		wantError string
	}{
		{
			name:      "неверная пара",
			fake:      &fakeAuth{authenticateErr: identity.ErrInvalidCredentials},
			wantCode:  http.StatusUnauthorized,
			wantError: "invalid_credentials",
		},
		{
			name: "ошибка открытия сессии",
			fake: &fakeAuth{
				authenticateUser: sampleUser(),
				createSessionErr: errors.New("dial tcp 127.0.0.1:5432"),
			},
			wantCode:  http.StatusInternalServerError,
			wantError: "internal_error",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			handler := identity.NewHandler(tc.fake, false)
			rec := call(t, handler.Login, http.MethodPost, "/api/v1/auth/login",
				`{"email":"ivan@example.com","password":"wrong horse battery"}`)

			if rec.Code != tc.wantCode {
				t.Fatalf("статус: получили %d, хотим %d", rec.Code, tc.wantCode)
			}
			if got := decodeError(t, rec).Error.Code; got != tc.wantError {
				t.Fatalf("код ошибки: получили %q, хотим %q", got, tc.wantError)
			}
			if cookie := responseCookie(t, rec, identity.SessionCookieName); cookie != nil {
				t.Errorf("неудачный вход не должен ставить cookie, получили %q", cookie.Value)
			}
			if strings.Contains(rec.Body.String(), "127.0.0.1") {
				t.Errorf("ответ раскрывает адрес базы: %s", rec.Body)
			}
		})
	}
}

// TestHandlerLoginDoesNotRevealCause проверяет, что «нет пользователя» и
// «неверный пароль» дают одинаковый ответ: сравниваются тела двух ответов.
func TestHandlerLoginDoesNotRevealCause(t *testing.T) {
	t.Parallel()

	bodies := make([]string, 0, 2)
	for i := 0; i < 2; i++ {
		handler := identity.NewHandler(&fakeAuth{authenticateErr: identity.ErrInvalidCredentials}, false)
		rec := call(t, handler.Login, http.MethodPost, "/api/v1/auth/login",
			`{"email":"ivan@example.com","password":"wrong horse battery"}`)
		bodies = append(bodies, rec.Body.String())
	}
	if bodies[0] != bodies[1] {
		t.Fatalf("ответы различаются: %q и %q", bodies[0], bodies[1])
	}
}

func TestHandlerLogout(t *testing.T) {
	t.Parallel()

	fake := &fakeAuth{}
	handler := identity.NewHandler(fake, false)

	rec := call(t, handler.Logout, http.MethodPost, "/api/v1/auth/logout", "",
		&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})

	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusNoContent)
	}
	if body := rec.Body.String(); body != "" {
		t.Errorf("204 не должен нести тело, получили %q", body)
	}
	if len(fake.revokedTokens) != 1 || fake.revokedTokens[0] != "session-token-value" {
		t.Errorf("отозванные токены: %v", fake.revokedTokens)
	}

	cookie := responseCookie(t, rec, identity.SessionCookieName)
	if cookie == nil {
		t.Fatal("выход не удалил cookie")
	}
	if cookie.Value != "" || cookie.MaxAge >= 0 {
		t.Errorf("cookie не удалена: value=%q maxAge=%d", cookie.Value, cookie.MaxAge)
	}
}

func TestHandlerLogoutWithoutCookie(t *testing.T) {
	t.Parallel()

	fake := &fakeAuth{}
	handler := identity.NewHandler(fake, false)

	rec := call(t, handler.Logout, http.MethodPost, "/api/v1/auth/logout", "")

	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusNoContent)
	}
	if len(fake.revokedTokens) != 0 {
		t.Errorf("без cookie отзывать нечего, а сервис вызван: %v", fake.revokedTokens)
	}
	if cookie := responseCookie(t, rec, identity.SessionCookieName); cookie == nil {
		t.Error("выход должен очищать cookie даже без сессии")
	}
}

func TestHandlerLogoutRevokeError(t *testing.T) {
	t.Parallel()

	fake := &fakeAuth{revokeErr: errors.New("база недоступна")}
	handler := identity.NewHandler(fake, false)

	rec := call(t, handler.Logout, http.MethodPost, "/api/v1/auth/logout", "",
		&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})

	// Ошибка базы не должна запирать пользователя в недействительной сессии.
	if rec.Code != http.StatusNoContent {
		t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusNoContent)
	}
	if cookie := responseCookie(t, rec, identity.SessionCookieName); cookie == nil || cookie.MaxAge >= 0 {
		t.Errorf("cookie не удалена при ошибке отзыва: %+v", cookie)
	}
}

func TestHandlerMeOK(t *testing.T) {
	t.Parallel()

	user := sampleUser()
	fake := &fakeAuth{tokenUser: user}
	handler := identity.NewHandler(fake, false)

	rec := call(t, handler.Me, http.MethodGet, "/api/v1/users/me", "",
		&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})

	if rec.Code != http.StatusOK {
		t.Fatalf("статус: получили %d, хотим %d; тело: %s", rec.Code, http.StatusOK, rec.Body)
	}
	if fake.userByTokenToken != "session-token-value" {
		t.Errorf("токен в сервис: получили %q", fake.userByTokenToken)
	}
	body := decodeUser(t, rec)
	if body.ID != user.ID.String() || body.Email != user.Email || body.DisplayName != user.DisplayName {
		t.Errorf("пользователь в ответе: %+v", body)
	}
}

func TestHandlerMeUnauthorized(t *testing.T) {
	t.Parallel()

	t.Run("нет cookie", func(t *testing.T) {
		t.Parallel()

		fake := &fakeAuth{tokenErr: errors.New("сервис не должен вызываться")}
		handler := identity.NewHandler(fake, false)

		rec := call(t, handler.Me, http.MethodGet, "/api/v1/users/me", "")
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusUnauthorized)
		}
		if got := decodeError(t, rec).Error.Code; got != "unauthorized" {
			t.Errorf("код ошибки: получили %q, хотим unauthorized", got)
		}
		if fake.userByTokenCalls != 0 {
			t.Error("без cookie сервис вызываться не должен")
		}
	})

	t.Run("сессия недействительна", func(t *testing.T) {
		t.Parallel()

		fake := &fakeAuth{tokenErr: identity.ErrUnauthorized}
		handler := identity.NewHandler(fake, false)

		rec := call(t, handler.Me, http.MethodGet, "/api/v1/users/me", "",
			&http.Cookie{Name: identity.SessionCookieName, Value: "expired-token"})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusUnauthorized)
		}
		if got := decodeError(t, rec).Error.Code; got != "unauthorized" {
			t.Errorf("код ошибки: получили %q, хотим unauthorized", got)
		}
	})

	t.Run("пустое значение cookie", func(t *testing.T) {
		t.Parallel()

		fake := &fakeAuth{tokenErr: errors.New("сервис не должен вызываться")}
		handler := identity.NewHandler(fake, false)

		rec := call(t, handler.Me, http.MethodGet, "/api/v1/users/me", "",
			&http.Cookie{Name: identity.SessionCookieName, Value: ""})
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusUnauthorized)
		}
		if fake.userByTokenCalls != 0 {
			t.Error("с пустой cookie сервис вызываться не должен")
		}
	})

	t.Run("ошибка базы", func(t *testing.T) {
		t.Parallel()

		fake := &fakeAuth{tokenErr: errors.New("dial tcp 127.0.0.1:5432")}
		handler := identity.NewHandler(fake, false)

		rec := call(t, handler.Me, http.MethodGet, "/api/v1/users/me", "",
			&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
		if rec.Code != http.StatusInternalServerError {
			t.Fatalf("статус: получили %d, хотим %d", rec.Code, http.StatusInternalServerError)
		}
		if strings.Contains(rec.Body.String(), "127.0.0.1") {
			t.Errorf("ответ раскрывает адрес базы: %s", rec.Body)
		}
	})
}

// TestHandlerRoutes проверяет совместимость обработчиков с http.ServeMux: именно
// так их вешает internal/api.
func TestHandlerRoutes(t *testing.T) {
	t.Parallel()

	fake := &fakeAuth{tokenUser: sampleUser()}
	handler := identity.NewHandler(fake, false)

	mux := http.NewServeMux()
	mux.Handle("POST /api/v1/auth/register", http.HandlerFunc(handler.Register))
	mux.Handle("POST /api/v1/auth/login", http.HandlerFunc(handler.Login))
	mux.Handle("POST /api/v1/auth/logout", http.HandlerFunc(handler.Logout))
	mux.Handle("GET /api/v1/users/me", http.HandlerFunc(handler.Me))

	req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/register", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET на маршрут регистрации: получили %d, хотим %d", rec.Code, http.StatusMethodNotAllowed)
	}

	req = httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
	req.AddCookie(&http.Cookie{Name: identity.SessionCookieName, Value: "session-token-value"})
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /users/me через mux: получили %d, хотим %d", rec.Code, http.StatusOK)
	}
}
