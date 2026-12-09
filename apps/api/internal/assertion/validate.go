package assertion

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// predicates — допустимые предикаты утверждения. Совпадают с CHECK
// assertion_predicate_valid: набор зафиксирован миграцией, потому что по
// предикату строятся срезы и карточки, а свободный текст сломал бы поиск.
var predicates = map[string]bool{
	"name":       true,
	"birth":      true,
	"death":      true,
	"sex":        true,
	"parent":     true,
	"partner":    true,
	"event":      true,
	"residence":  true,
	"occupation": true,
	"religion":   true,
	"education":  true,
	"military":   true,
	"property":   true,
	"burial":     true,
	"other":      true,
}

// statuses — допустимые статусы достоверности. Совпадают с CHECK
// assertion_status_valid.
var statuses = map[string]bool{
	StatusUnverified: true,
	StatusHypothesis: true,
	StatusProbable:   true,
	StatusConfirmed:  true,
	StatusDisputed:   true,
	StatusRefuted:    true,
}

// directions — направления доказательства. Совпадают с CHECK
// assertion_evidence_direction_valid.
var directions = map[string]bool{
	DirectionSupports: true,
	DirectionRefutes:  true,
}

// validateInput проверяет и нормализует данные нового утверждения: тип
// субъекта и предикат из справочников, непустой субъект, status из набора
// (пустой — unverified), value — JSON-объект. Пустой display_text выводится
// из value, чтобы утверждение всегда имело строку для показа.
func validateInput(in Input) (Input, error) {
	subjectType, err := validateSubjectType(in.SubjectType)
	if err != nil {
		return Input{}, err
	}
	if in.SubjectID == uuid.Nil {
		return Input{}, fmt.Errorf("%w: пустой идентификатор субъекта", ErrValidation)
	}
	predicate, err := validatePredicate(in.Predicate)
	if err != nil {
		return Input{}, err
	}
	value, err := validateValue(in.Value)
	if err != nil {
		return Input{}, err
	}
	status, err := validateStatus(in.Status)
	if err != nil {
		return Input{}, err
	}
	return Input{
		SubjectType: subjectType,
		SubjectID:   in.SubjectID,
		Predicate:   predicate,
		Value:       value,
		DisplayText: resolveDisplayText(in.DisplayText, value),
		Status:      status,
	}, nil
}

// validateUpdateInput проверяет и нормализует изменяемые поля утверждения.
func validateUpdateInput(in UpdateInput) (UpdateInput, error) {
	predicate, err := validatePredicate(in.Predicate)
	if err != nil {
		return UpdateInput{}, err
	}
	value, err := validateValue(in.Value)
	if err != nil {
		return UpdateInput{}, err
	}
	status, err := validateStatus(in.Status)
	if err != nil {
		return UpdateInput{}, err
	}
	if in.Version < 0 {
		return UpdateInput{}, fmt.Errorf("%w: версия утверждения не может быть отрицательной", ErrValidation)
	}
	return UpdateInput{
		Predicate:   predicate,
		Value:       value,
		DisplayText: resolveDisplayText(in.DisplayText, value),
		Status:      status,
		Version:     in.Version,
	}, nil
}

// validateSubjectType обрезает пробелы и проверяет тип субъекта по набору
// миграции.
func validateSubjectType(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: пустой тип субъекта", ErrValidation)
	}
	if _, ok := subjectTables[raw]; !ok {
		return "", fmt.Errorf("%w: неизвестный тип субъекта %q", ErrValidation, raw)
	}
	return raw, nil
}

// normalizeSubjectFilter проверяет необязательный фильтр списка: оба поля
// заданы, оба пусты или ошибка.
func normalizeSubjectFilter(subjectType string, subjectID uuid.UUID) (string, uuid.UUID, error) {
	subjectType = strings.TrimSpace(subjectType)
	switch {
	case subjectType == "" && subjectID == uuid.Nil:
		return "", uuid.Nil, nil
	case subjectType == "":
		return "", uuid.Nil, fmt.Errorf("%w: subjectId задан без subjectType", ErrValidation)
	case subjectID == uuid.Nil:
		return "", uuid.Nil, fmt.Errorf("%w: пустой идентификатор субъекта", ErrValidation)
	}
	validated, err := validateSubjectType(subjectType)
	if err != nil {
		return "", uuid.Nil, err
	}
	return validated, subjectID, nil
}

// validatePredicate обрезает пробелы и проверяет предикат по набору миграции.
func validatePredicate(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: пустой предикат утверждения", ErrValidation)
	}
	if !predicates[raw] {
		return "", fmt.Errorf("%w: неизвестный предикат %q", ErrValidation, raw)
	}
	return raw, nil
}

// validateStatus проверяет статус достоверности; пустой означает unverified.
func validateStatus(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultStatus, nil
	}
	if !statuses[raw] {
		return "", fmt.Errorf("%w: неизвестный статус %q", ErrValidation, raw)
	}
	return raw, nil
}

// validateDirection проверяет направление доказательства; значение
// обязательно и не имеет умолчания: поддержка и опровержение — разные факты.
func validateDirection(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("%w: пустое направление доказательства", ErrValidation)
	}
	if !directions[raw] {
		return "", fmt.Errorf("%w: неизвестное направление доказательства %q", ErrValidation, raw)
	}
	return raw, nil
}

// validateValue проверяет, что value — валидный JSON-объект. Массивы, строки
// и null отклоняются: структура значения зависит от предиката, но верхний
// уровень всегда объект, чтобы добавление полей не ломало чтение.
func validateValue(raw json.RawMessage) (json.RawMessage, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("%w: пустое значение утверждения", ErrValidation)
	}
	if !json.Valid(trimmed) {
		return nil, fmt.Errorf("%w: значение утверждения не JSON", ErrValidation)
	}
	if trimmed[0] != '{' {
		return nil, fmt.Errorf("%w: значение утверждения должно быть JSON-объектом", ErrValidation)
	}
	return trimmed, nil
}

// resolveDisplayText берёт явный display_text, а при пустом — выводит строку
// из value. Схемы value нет, поэтому вывод — компактный JSON: он не теряет
// данных и не пытается угадать, какое поле считать главным.
func resolveDisplayText(raw string, value json.RawMessage) string {
	if display := strings.TrimSpace(raw); display != "" {
		return display
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, value); err != nil {
		return string(value)
	}
	return buf.String()
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}
