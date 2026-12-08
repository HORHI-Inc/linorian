package identity_test

import (
	"bytes"
	"encoding/base64"
	"regexp"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
	"golang.org/x/crypto/argon2"
)

// storedHashFormat — формат хранения из спеки EP-004 §3.3: соль 16 байт (22
// символа base64 без padding) и хэш 32 байта (43 символа).
var storedHashFormat = regexp.MustCompile(`^argon2id\$v=19\$m=65536,t=3,p=2\$[A-Za-z0-9+/]{22}\$[A-Za-z0-9+/]{43}$`)

func TestHashPasswordFormat(t *testing.T) {
	t.Parallel()

	hash, err := identity.HashPassword("correct horse battery")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if !storedHashFormat.MatchString(hash) {
		t.Fatalf("формат хэша не совпал со спекой: %q", hash)
	}
	if strings.Contains(hash, "correct horse battery") {
		t.Fatal("хэш содержит пароль открытым текстом")
	}

	parts := strings.Split(hash, "$")
	if len(parts) != 5 {
		t.Fatalf("ожидали 5 частей через $, получили %d: %q", len(parts), hash)
	}
	if parts[1] != "v=19" {
		t.Errorf("версия: получили %q, хотим v=19", parts[1])
	}
	if parts[2] != "m=65536,t=3,p=2" {
		t.Errorf("параметры: получили %q, хотим m=65536,t=3,p=2", parts[2])
	}
}

func TestHashPasswordUniqueSalt(t *testing.T) {
	t.Parallel()

	first, err := identity.HashPassword("same-password-123")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	second, err := identity.HashPassword("same-password-123")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}
	if first == second {
		t.Fatal("у одинаковых паролей одинаковый хэш: соль не случайна")
	}
	for _, hash := range []string{first, second} {
		ok, err := identity.VerifyPassword("same-password-123", hash)
		if err != nil || !ok {
			t.Errorf("пароль не подтвердился своим хэшем: ok=%v err=%v", ok, err)
		}
	}
}

func TestVerifyPassword(t *testing.T) {
	t.Parallel()

	hash, err := identity.HashPassword("правильный пароль")
	if err != nil {
		t.Fatalf("HashPassword: %v", err)
	}

	ok, err := identity.VerifyPassword("правильный пароль", hash)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if !ok {
		t.Fatal("верный пароль не подтвердился")
	}

	ok, err = identity.VerifyPassword("неправильный пароль", hash)
	if err != nil {
		t.Fatalf("неверный пароль не должен давать ошибку разбора: %v", err)
	}
	if ok {
		t.Fatal("неверный пароль подтвердился")
	}
}

func TestVerifyPasswordMalformed(t *testing.T) {
	t.Parallel()

	salt := base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 16))
	key := base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 32))
	const prefix = "argon2id$v=19$m=65536,t=3,p=2$"

	cases := map[string]string{
		"пустая строка":         "",
		"не хэш":                "correct horse battery",
		"другой алгоритм":       "argon2i$v=19$m=65536,t=3,p=2$" + salt + "$" + key,
		"другая версия":         "argon2id$v=16$m=65536,t=3,p=2$" + salt + "$" + key,
		"нет части параметров":  "argon2id$v=19$" + salt + "$" + key,
		"лишняя часть":          prefix + salt + "$" + key + "$tail",
		"порядок параметров":    "argon2id$v=19$t=3,m=65536,p=2$" + salt + "$" + key,
		"память не число":       "argon2id$v=19$m=abc,t=3,p=2$" + salt + "$" + key,
		"память слишком велика": "argon2id$v=19$m=1048576,t=3,p=2$" + salt + "$" + key,
		"память слишком мала":   "argon2id$v=19$m=1024,t=3,p=2$" + salt + "$" + key,
		"итераций ноль":         "argon2id$v=19$m=65536,t=0,p=2$" + salt + "$" + key,
		"потоков ноль":          "argon2id$v=19$m=65536,t=3,p=0$" + salt + "$" + key,
		"дробные параметры":     "argon2id$v=19$m=65536.5,t=3,p=2$" + salt + "$" + key,
		"битая соль":            prefix + "спасибо!!" + "$" + key,
		"короткая соль":         prefix + base64.RawStdEncoding.EncodeToString([]byte{1, 2, 3, 4}) + "$" + key,
		"короткий хэш":          prefix + salt + "$" + base64.RawStdEncoding.EncodeToString(bytes.Repeat([]byte{9}, 8)),
		"пробелы вокруг":        " " + prefix + salt + "$" + key,
	}

	for name, encoded := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ok, err := identity.VerifyPassword("любой пароль", encoded)
			if err == nil {
				t.Fatal("ожидали ошибку разбора хэша")
			}
			if ok {
				t.Fatal("испорченный хэш не должен подтверждать пароль")
			}
		})
	}
}

// TestVerifyPasswordUsesParamsFromHash доказывает, что проверка читает m/t/p из
// строки хранения: при смене параметров старые хэши продолжают работать.
func TestVerifyPasswordUsesParamsFromHash(t *testing.T) {
	t.Parallel()

	const password = "совместимость-параметров"
	salt := bytes.Repeat([]byte{3}, 16)
	key := argon2.IDKey([]byte(password), salt, 1, 8*1024, 1, 32)
	encoded := "argon2id$v=19$m=8192,t=1,p=1$" +
		base64.RawStdEncoding.EncodeToString(salt) + "$" +
		base64.RawStdEncoding.EncodeToString(key)

	ok, err := identity.VerifyPassword(password, encoded)
	if err != nil {
		t.Fatalf("VerifyPassword: %v", err)
	}
	if !ok {
		t.Fatal("пароль не подтвердился хэшем с другими параметрами")
	}
}
