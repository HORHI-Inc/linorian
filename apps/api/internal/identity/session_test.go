package identity_test

import (
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
)

func TestNewSessionToken(t *testing.T) {
	t.Parallel()

	seen := make(map[string]struct{}, 100)
	for i := 0; i < 100; i++ {
		token, err := identity.NewSessionToken()
		if err != nil {
			t.Fatalf("NewSessionToken: %v", err)
		}
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil {
			t.Fatalf("токен %q не base64url: %v", token, err)
		}
		if len(raw) != 32 {
			t.Fatalf("токен %q раскодировался в %d байт, хотим 32", token, len(raw))
		}
		if strings.ContainsAny(token, "+/=") {
			t.Fatalf("токен %q содержит символы обычного base64", token)
		}
		if _, ok := seen[token]; ok {
			t.Fatalf("токен %q повторился: генератор не случаен", token)
		}
		seen[token] = struct{}{}
	}
}

func TestHashSessionToken(t *testing.T) {
	t.Parallel()

	token := "token-для-проверки-хэша"
	got := identity.HashSessionToken(token)
	want := sha256.Sum256([]byte(token))
	if len(got) != 32 {
		t.Fatalf("длина хэша: получили %d, хотим 32", len(got))
	}
	if string(got) != string(want[:]) {
		t.Fatal("хэш токена не равен SHA-256")
	}
	if string(got) == token {
		t.Fatal("хэш совпал с токеном")
	}
	if string(identity.HashSessionToken("другой-токен")) == string(got) {
		t.Fatal("разные токены дали одинаковый хэш")
	}
}

func TestSetSessionCookie(t *testing.T) {
	t.Parallel()

	// Имя cookie зафиксировано контрактом API и OpenAPI.
	if identity.SessionCookieName != "linorian_session" {
		t.Fatalf("имя cookie: получили %q, хотим %q", identity.SessionCookieName, "linorian_session")
	}

	expires := time.Now().UTC().Add(identity.SessionTTL).Truncate(time.Second)

	for _, secure := range []bool{false, true} {
		rec := httptest.NewRecorder()
		identity.SetSessionCookie(rec, "token-abc", expires, secure)

		cookies := rec.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("secure=%v: ожидали одну cookie, получили %d", secure, len(cookies))
		}
		cookie := cookies[0]
		if cookie.Name != identity.SessionCookieName {
			t.Errorf("имя cookie: получили %q, хотим %q", cookie.Name, identity.SessionCookieName)
		}
		if cookie.Value != "token-abc" {
			t.Errorf("значение cookie: получили %q", cookie.Value)
		}
		if cookie.Path != "/" {
			t.Errorf("Path: получили %q, хотим /", cookie.Path)
		}
		if !cookie.HttpOnly {
			t.Error("cookie должна быть HttpOnly")
		}
		if cookie.Secure != secure {
			t.Errorf("Secure: получили %v, хотим %v", cookie.Secure, secure)
		}
		if cookie.SameSite != http.SameSiteLaxMode {
			t.Errorf("SameSite: получили %v, хотим Lax", cookie.SameSite)
		}
		if !cookie.Expires.Equal(expires) {
			t.Errorf("Expires: получили %s, хотим %s", cookie.Expires, expires)
		}
		if cookie.MaxAge != 0 {
			t.Errorf("MaxAge: получили %d, хотим 0", cookie.MaxAge)
		}
	}
}

func TestClearSessionCookie(t *testing.T) {
	t.Parallel()

	for _, secure := range []bool{false, true} {
		rec := httptest.NewRecorder()
		identity.ClearSessionCookie(rec, secure)

		cookies := rec.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("secure=%v: ожидали одну cookie, получили %d", secure, len(cookies))
		}
		cookie := cookies[0]
		if cookie.Name != identity.SessionCookieName {
			t.Errorf("имя cookie: получили %q", cookie.Name)
		}
		if cookie.Value != "" {
			t.Errorf("значение cookie должно быть пустым, получили %q", cookie.Value)
		}
		if cookie.Path != "/" {
			t.Errorf("Path: получили %q, хотим /", cookie.Path)
		}
		if !cookie.HttpOnly {
			t.Error("cookie должна быть HttpOnly")
		}
		if cookie.Secure != secure {
			t.Errorf("Secure: получили %v, хотим %v", cookie.Secure, secure)
		}
		if cookie.SameSite != http.SameSiteLaxMode {
			t.Errorf("SameSite: получили %v, хотим Lax", cookie.SameSite)
		}
		if cookie.MaxAge >= 0 {
			t.Errorf("MaxAge: получили %d, хотим отрицательный", cookie.MaxAge)
		}
		if !cookie.Expires.Before(time.Now()) {
			t.Errorf("Expires должен быть в прошлом, получили %s", cookie.Expires)
		}
	}
}

func TestSessionTokenFromRequest(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		cookies []*http.Cookie
		want    string
	}{
		{"нет cookie", nil, ""},
		{"другая cookie", []*http.Cookie{{Name: "other", Value: "x"}}, ""},
		{"пустое значение", []*http.Cookie{{Name: identity.SessionCookieName, Value: ""}}, ""},
		{"пробелы", []*http.Cookie{{Name: identity.SessionCookieName, Value: "  "}}, ""},
		{
			"наша cookie среди чужих",
			[]*http.Cookie{
				{Name: "theme", Value: "dark"},
				{Name: identity.SessionCookieName, Value: "token-abc"},
			},
			"token-abc",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/users/me", nil)
			for _, cookie := range tc.cookies {
				req.AddCookie(cookie)
			}
			if got := identity.SessionTokenFromRequest(req); got != tc.want {
				t.Fatalf("получили %q, хотим %q", got, tc.want)
			}
		})
	}
}
