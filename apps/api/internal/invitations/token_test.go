package invitations

import (
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
)

func TestInvitationTTL(t *testing.T) {
	if InvitationTTL != 7*24*time.Hour {
		t.Fatalf("InvitationTTL = %v, хотим 7 дней", InvitationTTL)
	}
}

func TestNewInvitationToken(t *testing.T) {
	seen := make(map[string]bool, 64)
	for i := 0; i < 64; i++ {
		token, err := NewInvitationToken()
		if err != nil {
			t.Fatalf("NewInvitationToken: %v", err)
		}
		if len(token) != 43 {
			t.Fatalf("длина токена = %d, хотим 43: %q", len(token), token)
		}
		raw, err := base64.RawURLEncoding.DecodeString(token)
		if err != nil {
			t.Fatalf("токен не base64url: %v", err)
		}
		if len(raw) != 32 {
			t.Fatalf("случайных байт = %d, хотим 32", len(raw))
		}
		if seen[token] {
			t.Fatalf("токен повторился: %q", token)
		}
		seen[token] = true
	}
}

func TestHashInvitationToken(t *testing.T) {
	// Контрольный вектор SHA-256 для "abc".
	const wantHex = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	if got := hex.EncodeToString(HashInvitationToken("abc")); got != wantHex {
		t.Fatalf("SHA-256(\"abc\") = %q, хотим %q", got, wantHex)
	}

	first := HashInvitationToken("token-a")
	if len(first) != 32 {
		t.Fatalf("длина хэша = %d, хотим 32", len(first))
	}
	if string(first) == string(HashInvitationToken("token-b")) {
		t.Fatal("разные токены дали одинаковый хэш")
	}
	if string(first) != string(HashInvitationToken("token-a")) {
		t.Fatal("хэш токена не детерминирован")
	}
	if strings.Contains(string(first), "token-a") {
		t.Fatal("хэш содержит токен открытым текстом")
	}
}

func TestValidateEmail(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"", ""},
		{"   ", ""},
		{"bob@example.com", "bob@example.com"},
		{"  bob@example.com  ", "bob@example.com"},
		{"bob.smith+tag@sub.example.org", "bob.smith+tag@sub.example.org"},
	}
	for _, tt := range valid {
		got, err := validateEmail(tt.in)
		if err != nil {
			t.Errorf("validateEmail(%q): неожиданная ошибка %v", tt.in, err)
			continue
		}
		if got != tt.want {
			t.Errorf("validateEmail(%q) = %q, хотим %q", tt.in, got, tt.want)
		}
	}

	invalid := []string{
		"bob",
		"@example.com",
		"bob@",
		"bob@@example.com",
		"bob@example",
		"bob@.com",
		"bob@example..com",
		"bo b@example.com",
		strings.Repeat("a", 310) + "@example.com",
	}
	for _, in := range invalid {
		if _, err := validateEmail(in); !errors.Is(err, ErrValidation) {
			t.Errorf("validateEmail(%q): ошибка = %v, хотим ErrValidation", in, err)
		}
	}
}

func TestValidateRole(t *testing.T) {
	for _, role := range []authz.Role{authz.RoleTreeAdmin, authz.RoleEditor, authz.RoleResearcher, authz.RoleViewer} {
		if err := validateRole(role); err != nil {
			t.Errorf("validateRole(%q): неожиданная ошибка %v", role, err)
		}
	}
	for _, role := range []authz.Role{"", "owner", "admin", "ADMIN", "tree_admin "} {
		if err := validateRole(role); !errors.Is(err, ErrValidation) {
			t.Errorf("validateRole(%q): ошибка = %v, хотим ErrValidation", role, err)
		}
	}
}

func TestExpired(t *testing.T) {
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name      string
		expiresAt time.Time
		want      bool
	}{
		{"срок впереди", now.Add(time.Hour), false},
		{"срок ровно сейчас", now, true},
		{"срок прошёл", now.Add(-time.Second), true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := expired(now, tt.expiresAt); got != tt.want {
				t.Fatalf("expired(%v) = %v, хотим %v", tt.expiresAt, got, tt.want)
			}
		})
	}
}
