package identity_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
)

// TestRegisterValidation проверяет проверку ввода до обращения к базе: сервис
// собран с nil-пулом, и любой запрос в базу уронил бы тест паникой. Так видно,
// что неверные данные отсекаются до SQL, а не после.
func TestRegisterValidation(t *testing.T) {
	t.Parallel()

	const goodPassword = "correct horse battery"

	cases := []struct {
		name        string
		email       string
		password    string
		displayName string
		wantField   string
	}{
		{"пустой email", "", goodPassword, "", "email"},
		{"email из пробелов", "   ", goodPassword, "", "email"},
		{"email без домена", "ivan", goodPassword, "", "email"},
		{"email без локальной части", "@example.com", goodPassword, "", "email"},
		{"email без точки в домене", "ivan@example", goodPassword, "", "email"},
		{"домен начинается с точки", "ivan@.example.com", goodPassword, "", "email"},
		{"домен кончается точкой", "ivan@example.com.", goodPassword, "", "email"},
		{"две точки подряд", "ivan@exa..mple.com", goodPassword, "", "email"},
		{"две собаки", "ivan@example@com", goodPassword, "", "email"},
		{"пробел внутри", "iv an@example.com", goodPassword, "", "email"},
		{
			"email длиннее 254 символов",
			strings.Repeat("a", 250) + "@example.com", goodPassword, "", "email",
		},
		{"пароль из 9 символов", "ivan@example.com", "123456789", "", "password"},
		{"пустой пароль", "ivan@example.com", "", "", "password"},
		{"пароль из 1025 символов", "ivan@example.com", strings.Repeat("a", 1025), "", "password"},
		{
			"имя длиннее 100 символов",
			"ivan@example.com", goodPassword, strings.Repeat("И", 101), "displayName",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			service := identity.NewService(nil)
			_, err := service.Register(context.Background(), tc.email, tc.password, tc.displayName)
			if err == nil {
				t.Fatal("ожидали ошибку проверки, получили nil")
			}
			if !errors.Is(err, identity.ErrValidation) {
				t.Fatalf("ожидали ErrValidation, получили %v", err)
			}

			var validation *identity.ValidationError
			if !errors.As(err, &validation) {
				t.Fatalf("ожидали *ValidationError, получили %T", err)
			}
			if validation.Field != tc.wantField {
				t.Errorf("поле: получили %q, хотим %q", validation.Field, tc.wantField)
			}
			if validation.Message == "" {
				t.Error("сообщение проверки пустое: пользователю нечего показать")
			}
		})
	}
}

func TestValidationErrorUnwrap(t *testing.T) {
	t.Parallel()

	err := error(&identity.ValidationError{Field: "email", Message: "email обязателен"})
	if !errors.Is(err, identity.ErrValidation) {
		t.Fatal("ValidationError должен оборачивать ErrValidation")
	}
	if !strings.Contains(err.Error(), "email") {
		t.Errorf("текст ошибки не называет поле: %q", err.Error())
	}
}

// TestShortPasswordCountsRunes фиксирует, что минимум пароля считается в
// символах, а не в байтах: 9 русских букв — 18 байт, и пароль обязан быть
// отвергнут, хотя по байтам он «длиннее» десяти. Проверка идёт с nil-пулом:
// сервис, считающий байты, дошёл бы до базы и упал паникой.
func TestShortPasswordCountsRunes(t *testing.T) {
	t.Parallel()

	service := identity.NewService(nil)
	_, err := service.Register(context.Background(), "ivan@example.com", "девятьбук", "")
	if !errors.Is(err, identity.ErrValidation) {
		t.Fatalf("пароль из 9 символов должен быть отвергнут, получили %v", err)
	}
}
