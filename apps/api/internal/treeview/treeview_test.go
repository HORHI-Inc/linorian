package treeview

import (
	"context"
	"errors"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/google/uuid"
)

// Общие идентификаторы тестов; конкретные значения не важны, важна
// воспроизводимость.
var (
	zeroUUID   = uuid.Nil
	testTree   = uuid.MustParse("22222222-2222-2222-2222-222222222222")
	testCenter = uuid.MustParse("33333333-3333-3333-3333-333333333333")
)

// TestNormalizeSearchQuery проверяет обрезку, регистр, ё и пробелы без базы.
func TestNormalizeSearchQuery(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  string
	}{
		{"обрезка", "  Иван  ", "иван"},
		{"внутренние пробелы", "Иван \t  Романов", "иван романов"},
		{"нижний регистр", "РОМАНОВ", "романов"},
		{"ё приводится к е", "Семёнов", "семенов"},
		{"кириллица и латиница", "Ivan Пётр", "ivan петр"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeSearchQuery(tt.input)
			if err != nil {
				t.Fatalf("normalizeSearchQuery(%q): %v", tt.input, err)
			}
			if got != tt.want {
				t.Fatalf("normalizeSearchQuery(%q) = %q, хотим %q", tt.input, got, tt.want)
			}
		})
	}
}

// TestNormalizeSearchQueryEmpty проверяет, что пустой и пробельный запрос
// отклоняются как ошибка валидации.
func TestNormalizeSearchQueryEmpty(t *testing.T) {
	for _, input := range []string{"", "   ", "\t\n", " \u00a0 "} {
		if _, err := normalizeSearchQuery(input); !errors.Is(err, ErrValidation) {
			t.Fatalf("normalizeSearchQuery(%q) = %v, хотим ErrValidation", input, err)
		}
	}
}

// TestNormalizeSearchLimit проверяет границы 1..50 и значение по умолчанию.
func TestNormalizeSearchLimit(t *testing.T) {
	tests := map[int]int{
		-100: DefaultSearchLimit,
		-1:   DefaultSearchLimit,
		0:    DefaultSearchLimit,
		1:    1,
		20:   20,
		50:   MaxSearchLimit,
		51:   MaxSearchLimit,
		1000: MaxSearchLimit,
	}
	for input, want := range tests {
		if got := normalizeSearchLimit(input); got != want {
			t.Fatalf("normalizeSearchLimit(%d) = %d, хотим %d", input, got, want)
		}
	}
}

// TestNormalizeDepth проверяет диапазон 0..5, где 0 — допустимая глубина.
func TestNormalizeDepth(t *testing.T) {
	tests := map[int]int{
		-100: DefaultDepth,
		-1:   DefaultDepth,
		0:    0,
		1:    1,
		2:    2,
		5:    MaxDepth,
		6:    MaxDepth,
		100:  MaxDepth,
	}
	for input, want := range tests {
		if got := normalizeDepth(input); got != want {
			t.Fatalf("normalizeDepth(%d) = %d, хотим %d", input, got, want)
		}
	}
}

// TestFormatDisplay проверяет склейку имени и фамилии без пустых частей.
func TestFormatDisplay(t *testing.T) {
	tests := []struct {
		given, surname, want string
	}{
		{"Иван", "Романов", "Иван Романов"},
		{" Иван ", " Романов ", "Иван Романов"},
		{"", "Романов", "Романов"},
		{"Иван", "", "Иван"},
		{"Иван   Петрович", "", "Иван Петрович"},
		{"", "", ""},
	}
	for _, tt := range tests {
		if got := formatDisplay(tt.given, tt.surname); got != tt.want {
			t.Fatalf("formatDisplay(%q, %q) = %q, хотим %q", tt.given, tt.surname, got, tt.want)
		}
	}
}

// TestLikePattern проверяет экранирование спецсимволов LIKE, чтобы поиск по
// «100%» не превращался в шаблон «100» + любой хвост.
func TestLikePattern(t *testing.T) {
	tests := map[string]string{
		"иван":  "%иван%",
		"100%":  `%100\%%`,
		"_x":    `%\_x%`,
		`a\b`:   `%a\\b%`,
		"a%b_c": `%a\%b\_c%`,
	}
	for input, want := range tests {
		if got := likePattern(input); got != want {
			t.Fatalf("likePattern(%q) = %q, хотим %q", input, got, want)
		}
	}
}

// TestValidateID проверяет отказ от нулевых идентификаторов.
func TestValidateID(t *testing.T) {
	if err := validateID("дерева", zeroUUID); !errors.Is(err, ErrValidation) {
		t.Fatalf("validateID(nil) = %v, хотим ErrValidation", err)
	}
	if err := validateID("дерева", testTree); err != nil {
		t.Fatalf("validateID(валидный) = %v", err)
	}
}

// fakeRoles подменяет RoleLookup в тестах прав без базы.
type fakeRoles struct {
	role authz.Role
	err  error
}

func (f fakeRoles) RoleOf(context.Context, uuid.UUID, uuid.UUID) (authz.Role, error) {
	return f.role, f.err
}

// TestAuthorize проверяет действия поиска и графа и правило «ошибка роли —
// это ErrNotFound».
func TestAuthorize(t *testing.T) {
	t.Run("участник читает", func(t *testing.T) {
		service := NewService(nil, fakeRoles{role: authz.RoleViewer})
		for _, action := range []authz.Action{authz.ActionTreeSearch, authz.ActionTreeGraph} {
			if err := service.authorize(context.Background(), testUser, testTree, action); err != nil {
				t.Fatalf("authorize(%s) = %v, хотим nil", action, err)
			}
		}
	})

	t.Run("неизвестная роль запрещена", func(t *testing.T) {
		service := NewService(nil, fakeRoles{role: authz.Role("")})
		err := service.authorize(context.Background(), testUser, testTree, authz.ActionTreeSearch)
		if !errors.Is(err, ErrForbidden) {
			t.Fatalf("authorize = %v, хотим ErrForbidden", err)
		}
	})

	t.Run("ошибка роли — не найдено", func(t *testing.T) {
		service := NewService(nil, fakeRoles{err: errors.New("нет участия")})
		err := service.authorize(context.Background(), testUser, testTree, authz.ActionTreeGraph)
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("authorize = %v, хотим ErrNotFound", err)
		}
	})

	t.Run("RoleLookup не подключён", func(t *testing.T) {
		service := NewService(nil, nil)
		err := service.authorize(context.Background(), testUser, testTree, authz.ActionTreeSearch)
		if err == nil || errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) {
			t.Fatalf("authorize = %v, хотим ошибку конфигурации", err)
		}
	})
}
