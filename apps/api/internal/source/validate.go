package source

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Значения справочников по умолчанию. Схема 00010 объявляет DEFAULT 'other'
// для repository.kind и source.kind; API ведёт себя так же.
const (
	defaultRepositoryKind = "other"
	defaultSourceKind     = "other"
)

// Наборы допустимых значений совпадают с CHECK-ограничениями схемы. Регистр
// значим: в базе и API хранится только нижнее написание.
var (
	repositoryKinds = map[string]bool{
		"archive":  true,
		"fond":     true,
		"opis":     true,
		"delo":     true,
		"library":  true,
		"registry": true,
		"museum":   true,
		"website":  true,
		"other":    true,
	}
	sourceKinds = map[string]bool{
		"document":   true,
		"book":       true,
		"article":    true,
		"website":    true,
		"interview":  true,
		"record":     true,
		"photograph": true,
		"other":      true,
	}
)

// validateRepositoryInput проверяет справочники и обязательное название,
// обрезая пробелы в текстовых полях. Пустой kind заменяется на «other»;
// nil в ParentID и PlaceID означают «не задано».
func validateRepositoryInput(in RepositoryInput) (RepositoryInput, error) {
	kind, err := validateEnum("вид единицы хранения", in.Kind, repositoryKinds, defaultRepositoryKind)
	if err != nil {
		return RepositoryInput{}, err
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return RepositoryInput{}, fmt.Errorf("%w: название единицы хранения обязательно", ErrValidation)
	}
	parentID, err := normalizeOptionalID("родительской единицы хранения", in.ParentID)
	if err != nil {
		return RepositoryInput{}, err
	}
	placeID, err := normalizeOptionalID("места хранения", in.PlaceID)
	if err != nil {
		return RepositoryInput{}, err
	}
	return RepositoryInput{
		ParentID:      parentID,
		Kind:          kind,
		Name:          name,
		ReferenceCode: strings.TrimSpace(in.ReferenceCode),
		PlaceID:       placeID,
		Notes:         strings.TrimSpace(in.Notes),
	}, nil
}

// validateSourceInput проверяет справочники и обязательное название,
// обрезая пробелы в текстовых полях. Пустой kind заменяется на «other»;
// год копируется, чтобы вызывающий не мог изменить его после проверки.
func validateSourceInput(in SourceInput) (SourceInput, error) {
	kind, err := validateEnum("вид источника", in.Kind, sourceKinds, defaultSourceKind)
	if err != nil {
		return SourceInput{}, err
	}
	title := strings.TrimSpace(in.Title)
	if title == "" {
		return SourceInput{}, fmt.Errorf("%w: название источника обязательно", ErrValidation)
	}
	repositoryID, err := normalizeOptionalID("единицы хранения источника", in.RepositoryID)
	if err != nil {
		return SourceInput{}, err
	}
	var year *int
	if in.Year != nil {
		value := *in.Year
		year = &value
	}
	return SourceInput{
		RepositoryID:     repositoryID,
		Kind:             kind,
		Title:            title,
		Author:           strings.TrimSpace(in.Author),
		Publication:      strings.TrimSpace(in.Publication),
		Year:             year,
		URL:              strings.TrimSpace(in.URL),
		ArchiveReference: strings.TrimSpace(in.ArchiveReference),
		License:          strings.TrimSpace(in.License),
		AccessTerms:      strings.TrimSpace(in.AccessTerms),
		Notes:            strings.TrimSpace(in.Notes),
	}, nil
}

// validateCitationInput обрезает пробелы и нормализует fragment: nil, пустые
// байты и литерал null означают «фрагмент не выделен», остальное обязано быть
// валидным JSON.
func validateCitationInput(in CitationInput) (CitationInput, error) {
	fragment, err := normalizeFragment(in.Fragment)
	if err != nil {
		return CitationInput{}, err
	}
	return CitationInput{
		Page:           strings.TrimSpace(in.Page),
		Sheet:          strings.TrimSpace(in.Sheet),
		Quote:          strings.TrimSpace(in.Quote),
		Interpretation: strings.TrimSpace(in.Interpretation),
		Fragment:       fragment,
	}, nil
}

// validateParent проверяет необязательного родителя по срезу неудалённых
// единиц хранения одного дерева: родитель существует, не совпадает с самой
// единицей и не образует цикл. Функция не ходит в базу, поэтому иерархию
// можно проверить юнит-тестом; сервис передаёт ей все единицы дерева,
// прочитанные в транзакции.
func validateParent(id uuid.UUID, parentID *uuid.UUID, byID map[uuid.UUID]Repository) error {
	if parentID == nil {
		return nil
	}
	if *parentID == id {
		return fmt.Errorf("%w: единица хранения не может быть родителем самой себе", ErrValidation)
	}
	parent, ok := byID[*parentID]
	if !ok {
		return fmt.Errorf("%w: родительская единица хранения %s не найдена в дереве",
			ErrValidation, *parentID)
	}

	seen := map[uuid.UUID]bool{id: true}
	for current := parent; ; {
		if seen[current.ID] {
			return fmt.Errorf("%w: иерархия единиц хранения образует цикл", ErrValidation)
		}
		seen[current.ID] = true
		if current.ParentID == nil {
			return nil
		}
		next, ok := byID[*current.ParentID]
		if !ok {
			// Верх цепочки мог быть мягко удалён: цикл по доступной части уже
			// проверен, а отсутствующего предка не восстанавливаем.
			return nil
		}
		current = next
	}
}

// normalizeFragment приводит fragment к виду, пригодному для jsonb: nil —
// NULL, валидный JSON сохраняется как есть, битый JSON — ErrValidation.
func normalizeFragment(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return nil, nil
	}
	if !json.Valid(trimmed) {
		return nil, fmt.Errorf("%w: fragment должен быть валидным JSON или null", ErrValidation)
	}
	result := make(json.RawMessage, len(trimmed))
	copy(result, trimmed)
	return result, nil
}

// validateEnum обрезает пробелы и проверяет значение по набору. Пустая строка
// заменяется значением по умолчанию.
func validateEnum(what, raw string, allowed map[string]bool, fallback string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback, nil
	}
	if !allowed[raw] {
		return "", fmt.Errorf("%w: неизвестный %s %q", ErrValidation, what, raw)
	}
	return raw, nil
}

// normalizeOptionalID проверяет необязательный идентификатор: nil — ссылки
// нет, нулевой UUID — ошибка ввода.
func normalizeOptionalID(what string, id *uuid.UUID) (*uuid.UUID, error) {
	if id == nil {
		return nil, nil
	}
	if *id == uuid.Nil {
		return nil, fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	value := *id
	return &value, nil
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}
