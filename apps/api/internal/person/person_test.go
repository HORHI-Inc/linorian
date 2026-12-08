package person

import (
	"errors"
	"strings"
	"testing"
)

// TestNameFullText проверяет поисковую строку: нижний регистр, нормализацию
// пробелов, ё → е и поддержку кириллицы и латиницы.
func TestNameFullText(t *testing.T) {
	tests := []struct {
		name string
		in   NameInput
		want string
	}{
		{
			name: "кириллица",
			in:   NameInput{Given: "Иван", Surname: "Петров", Patronymic: "Иванович"},
			want: "иван петров иванович",
		},
		{
			name: "ё приводится к е",
			in:   NameInput{Given: "Пётр", Surname: "Смирнов", Patronymic: "Ильич"},
			want: "петр смирнов ильич",
		},
		{
			name: "заглавные Ё и латиница",
			in:   NameInput{Given: "JOHN", Surname: "SMITH", Patronymic: "Jr"},
			want: "john smith jr",
		},
		{
			name: "лишние пробелы и табуляция",
			in:   NameInput{Given: "  Анна \t Мария  ", Surname: " де  Круа ", Patronymic: " "},
			want: "анна мария де круа",
		},
		{
			name: "без отчества",
			in:   NameInput{Given: "Лев", Surname: "Толстой"},
			want: "лев толстой",
		},
		{
			name: "только фамилия",
			in:   NameInput{Surname: "Романова"},
			want: "романова",
		},
		{
			name: "пусто",
			in:   NameInput{},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := nameFullText(tt.in); got != tt.want {
				t.Errorf("nameFullText(%+v) = %q, хотим %q", tt.in, got, tt.want)
			}
		})
	}
}

// TestFullTextUnicodeLower проверяет, что нижний регистр работает для
// кириллицы и что в поисковой строке нет заглавных букв.
func TestFullTextUnicodeLower(t *testing.T) {
	got := nameFullText(NameInput{Given: "ЁЛКА", Surname: "ЩУКИНА", Patronymic: "ЯКОВЛЕВНА"})
	if got != "елка щукина яковлевна" {
		t.Fatalf("получили %q", got)
	}
	if got != strings.ToLower(got) {
		t.Error("в full_text остались заглавные буквы")
	}
}

// TestNormalizeNameInput проверяет умолчания типа имени, обрезку полей и
// требование хотя бы имени или фамилии.
func TestNormalizeNameInput(t *testing.T) {
	t.Run("первое имя по умолчанию birth", func(t *testing.T) {
		got, err := normalizeNameInput(NameInput{Given: "  Иван  "}, "birth")
		if err != nil {
			t.Fatalf("неожиданная ошибка: %v", err)
		}
		if got.Kind != "birth" || got.Given != "Иван" {
			t.Errorf("получили %+v", got)
		}
	})

	t.Run("вариант имени по умолчанию other", func(t *testing.T) {
		got, err := normalizeNameInput(NameInput{Surname: "Романова"}, "other")
		if err != nil {
			t.Fatalf("неожиданная ошибка: %v", err)
		}
		if got.Kind != "other" || got.Surname != "Романова" {
			t.Errorf("получили %+v", got)
		}
	})

	t.Run("тип в верхнем регистре приводится к нижнему", func(t *testing.T) {
		got, err := normalizeNameInput(NameInput{Kind: " MARRIED ", Surname: "Иванова"}, "birth")
		if err != nil {
			t.Fatalf("неожиданная ошибка: %v", err)
		}
		if got.Kind != "married" {
			t.Errorf("kind = %q", got.Kind)
		}
	})

	t.Run("неизвестный тип отклоняется", func(t *testing.T) {
		_, err := normalizeNameInput(NameInput{Kind: "baptism", Surname: "Иванова"}, "birth")
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("ошибка = %v, хотим ErrValidation", err)
		}
	})

	t.Run("только отчество не считается именем", func(t *testing.T) {
		_, err := normalizeNameInput(NameInput{Patronymic: "Иванович"}, "birth")
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("ошибка = %v, хотим ErrValidation", err)
		}
	})

	t.Run("пустые имя и фамилия отклоняются", func(t *testing.T) {
		_, err := normalizeNameInput(NameInput{Given: "   ", Surname: "\t"}, "birth")
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("ошибка = %v, хотим ErrValidation", err)
		}
	})
}

// TestNormalizePersonFields проверяет умолчания и допустимые наборы пола,
// статуса живого и видимости.
func TestNormalizePersonFields(t *testing.T) {
	if got, err := defaultSex("  "); err != nil || got != "unknown" {
		t.Errorf("defaultSex(пусто) = %q, %v", got, err)
	}
	if got, err := defaultLivingStatus(""); err != nil || got != "unknown" {
		t.Errorf("defaultLivingStatus(пусто) = %q, %v", got, err)
	}
	if got, err := defaultVisibility(""); err != nil || got != "tree" {
		t.Errorf("defaultVisibility(пусто) = %q, %v", got, err)
	}

	valid := []struct {
		check func(string) (string, error)
		in    string
	}{
		{validSex, "male"},
		{validSex, "female"},
		{validSex, "unknown"},
		{validLivingStatus, "living"},
		{validLivingStatus, "deceased"},
		{validLivingStatus, "unknown"},
		{validVisibility, "tree"},
		{validVisibility, "private"},
	}
	for _, tt := range valid {
		if _, err := tt.check(tt.in); err != nil {
			t.Errorf("значение %q отклонено: %v", tt.in, err)
		}
	}

	invalid := []struct {
		check func(string) (string, error)
		in    string
	}{
		{validSex, "M"},
		{validSex, "man"},
		{validLivingStatus, "dead"},
		{validVisibility, "public"},
		{validVisibility, "hidden"},
	}
	for _, tt := range invalid {
		if _, err := tt.check(tt.in); !errors.Is(err, ErrValidation) {
			t.Errorf("значение %q: ошибка = %v, хотим ErrValidation", tt.in, err)
		}
	}
}

// TestNormalizeUpdatePatch проверяет пустой патч, version и допустимые поля.
func TestNormalizeUpdatePatch(t *testing.T) {
	if _, err := normalizeUpdatePatch(UpdatePatch{}); !errors.Is(err, ErrValidation) {
		t.Errorf("пустой патч: ошибка = %v, хотим ErrValidation", err)
	}

	badVersion := int64(0)
	sexForVersion := "male"
	if _, err := normalizeUpdatePatch(UpdatePatch{Sex: &sexForVersion, Version: &badVersion}); !errors.Is(err, ErrValidation) {
		t.Errorf("version=0: ошибка = %v, хотим ErrValidation", err)
	}

	sex := "male"
	notes := "  заметка  "
	values, err := normalizeUpdatePatch(UpdatePatch{Sex: &sex, Notes: &notes})
	if err != nil {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
	if values.sex == nil || *values.sex != "male" {
		t.Errorf("sex = %v", values.sex)
	}
	if values.notes == nil || *values.notes != "заметка" {
		t.Errorf("notes = %v", values.notes)
	}

	bad := "M"
	if _, err := normalizeUpdatePatch(UpdatePatch{Sex: &bad}); !errors.Is(err, ErrValidation) {
		t.Errorf("неизвестный пол: ошибка = %v, хотим ErrValidation", err)
	}
}

// TestNormalizeLimit проверяет границы страницы.
func TestNormalizeLimit(t *testing.T) {
	cases := map[int]int{
		-1:  defaultListLimit,
		0:   defaultListLimit,
		1:   1,
		100: 100,
		200: 200,
		500: maxListLimit,
	}
	for in, want := range cases {
		if got := normalizeLimit(in); got != want {
			t.Errorf("normalizeLimit(%d) = %d, хотим %d", in, got, want)
		}
	}
}
