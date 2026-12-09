package source

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/google/uuid"
)

// hierarchyFixture — небольшое дерево архив → фонд → опись → дело для
// проверки иерархии без базы.
func hierarchyFixture() (archive, fond, opis, delo Repository, byID map[uuid.UUID]Repository) {
	treeID := uuid.New()
	archive = Repository{ID: uuid.New(), TreeID: treeID, Kind: "archive", Name: "Архив"}
	fond = Repository{ID: uuid.New(), TreeID: treeID, ParentID: &archive.ID, Kind: "fond", Name: "Фонд"}
	opis = Repository{ID: uuid.New(), TreeID: treeID, ParentID: &fond.ID, Kind: "opis", Name: "Опись"}
	delo = Repository{ID: uuid.New(), TreeID: treeID, ParentID: &opis.ID, Kind: "delo", Name: "Дело"}
	byID = map[uuid.UUID]Repository{
		archive.ID: archive,
		fond.ID:    fond,
		opis.ID:    opis,
		delo.ID:    delo,
	}
	return archive, fond, opis, delo, byID
}

func TestValidateParent(t *testing.T) {
	archive, fond, opis, delo, byID := hierarchyFixture()

	t.Run("без родителя", func(t *testing.T) {
		if err := validateParent(delo.ID, nil, byID); err != nil {
			t.Fatalf("родитель не задан: %v", err)
		}
	})

	t.Run("родитель выше по иерархии", func(t *testing.T) {
		if err := validateParent(delo.ID, &opis.ID, byID); err != nil {
			t.Fatalf("корректный родитель отклонён: %v", err)
		}
		if err := validateParent(fond.ID, &archive.ID, byID); err != nil {
			t.Fatalf("фонд в архиве отклонён: %v", err)
		}
	})

	t.Run("родитель — сама единица", func(t *testing.T) {
		err := validateParent(archive.ID, &archive.ID, byID)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("ошибка = %v, хотим ErrValidation", err)
		}
	})

	t.Run("цикл через потомка", func(t *testing.T) {
		// Архив пытаются вложить в собственное дело: цепочка родителей от
		// дела поднимается обратно к архиву.
		err := validateParent(archive.ID, &delo.ID, byID)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("ошибка = %v, хотим ErrValidation", err)
		}
	})

	t.Run("родителя нет в дереве", func(t *testing.T) {
		missing := uuid.New()
		err := validateParent(delo.ID, &missing, byID)
		if !errors.Is(err, ErrValidation) {
			t.Fatalf("ошибка = %v, хотим ErrValidation", err)
		}
	})

	t.Run("верх цепочки отсутствует", func(t *testing.T) {
		// Верхний архив мягко удалён и не попал в срез: цикл по доступной
		// части проверен, отсутствующий предок не мешает переносу.
		orphan := Repository{ID: uuid.New(), TreeID: archive.TreeID, ParentID: &archive.ID}
		partial := map[uuid.UUID]Repository{orphan.ID: orphan, fond.ID: fond}
		if err := validateParent(delo.ID, &orphan.ID, partial); err != nil {
			t.Fatalf("частичная цепочка отклонена: %v", err)
		}
	})
}

func TestNormalizeFragment(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{"nil", "", "", false},
		{"null", "null", "", false},
		{"пробелы и null", "  null  ", "", false},
		{"объект", `{"x": 0.25, "y": 0.5}`, `{"x": 0.25, "y": 0.5}`, false},
		{"массив", `[0.1, 0.2]`, `[0.1, 0.2]`, false},
		{"число", `42`, `42`, false},
		{"битый JSON", `{"x":`, "", true},
		{"не JSON", `координаты`, "", true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := normalizeFragment(json.RawMessage(tt.raw))
			if tt.wantErr {
				if !errors.Is(err, ErrValidation) {
					t.Fatalf("ошибка = %v, хотим ErrValidation", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("normalizeFragment: %v", err)
			}
			if string(got) != tt.want {
				t.Errorf("fragment = %q, хотим %q", got, tt.want)
			}
		})
	}
}

func TestValidateRepositoryInputDefaults(t *testing.T) {
	input, err := validateRepositoryInput(RepositoryInput{
		Name:          "  ЦГИА СПб  ",
		ReferenceCode: "  ф. 19  ",
		Notes:         "  архив  ",
	})
	if err != nil {
		t.Fatalf("validateRepositoryInput: %v", err)
	}
	if input.Kind != defaultRepositoryKind {
		t.Errorf("kind = %q, хотим %q", input.Kind, defaultRepositoryKind)
	}
	if input.Name != "ЦГИА СПб" || input.ReferenceCode != "ф. 19" || input.Notes != "архив" {
		t.Errorf("поля не обрезаны: %+v", input)
	}
	if input.ParentID != nil || input.PlaceID != nil {
		t.Errorf("пустые ссылки: получили %+v", input)
	}

	if _, err := validateRepositoryInput(RepositoryInput{Name: "   "}); !errors.Is(err, ErrValidation) {
		t.Errorf("пустое название: ошибка = %v, хотим ErrValidation", err)
	}
	if _, err := validateRepositoryInput(RepositoryInput{Name: "x", Kind: "Archive"}); !errors.Is(err, ErrValidation) {
		t.Errorf("регистр kind: ошибка = %v, хотим ErrValidation", err)
	}
	if _, err := validateRepositoryInput(RepositoryInput{Name: "x", ParentID: &uuid.Nil}); !errors.Is(err, ErrValidation) {
		t.Errorf("нулевой родитель: ошибка = %v, хотим ErrValidation", err)
	}
}

func TestValidateSourceInputDefaults(t *testing.T) {
	year := 1900
	input, err := validateSourceInput(SourceInput{
		Title: "  Метрика  ",
		Year:  &year,
		URL:   "  https://example.org  ",
	})
	if err != nil {
		t.Fatalf("validateSourceInput: %v", err)
	}
	if input.Kind != defaultSourceKind {
		t.Errorf("kind = %q, хотим %q", input.Kind, defaultSourceKind)
	}
	if input.Title != "Метрика" || input.URL != "https://example.org" {
		t.Errorf("поля не обрезаны: %+v", input)
	}
	if input.Year == nil || *input.Year != 1900 {
		t.Fatalf("год: получили %v", input.Year)
	}
	// Год копируется: изменение исходной переменной не меняет вход.
	year = 1901
	if *input.Year != 1900 {
		t.Errorf("год не скопирован: получили %d", *input.Year)
	}

	if _, err := validateSourceInput(SourceInput{Title: "  "}); !errors.Is(err, ErrValidation) {
		t.Errorf("пустое название: ошибка = %v, хотим ErrValidation", err)
	}
	if _, err := validateSourceInput(SourceInput{Title: "x", Kind: "letter"}); !errors.Is(err, ErrValidation) {
		t.Errorf("неизвестный вид: ошибка = %v, хотим ErrValidation", err)
	}
	if _, err := validateSourceInput(SourceInput{Title: "x", RepositoryID: &uuid.Nil}); !errors.Is(err, ErrValidation) {
		t.Errorf("нулевой архив: ошибка = %v, хотим ErrValidation", err)
	}
}
