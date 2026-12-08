package family

import (
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Значения по умолчанию для необязательных справочников. «Неизвестно» —
// честное значение: связь или союз можно зафиксировать, не утверждая вид.
const (
	defaultUnionKind     = "unknown"
	defaultUnionStatus   = "unknown"
	defaultPartnerRole   = "partner"
	defaultLinkKind      = "unknown"
	defaultLinkCertainty = "unknown"
)

// Наборы допустимых значений совпадают с CHECK-ограничениями схемы. Регистр
// значим: в базе и API хранится только нижнее написание.
var (
	unionKinds = map[string]bool{
		"marriage":     true,
		"partnership":  true,
		"cohabitation": true,
		"unknown":      true,
	}
	unionStatuses = map[string]bool{
		"current":  true,
		"divorced": true,
		"widowed":  true,
		"ended":    true,
		"unknown":  true,
	}
	partnerRoles = map[string]bool{
		"partner": true,
		"spouse":  true,
		"unknown": true,
	}
	linkKinds = map[string]bool{
		"biological": true,
		"adoptive":   true,
		"step":       true,
		"foster":     true,
		"guardian":   true,
		"donor":      true,
		"social":     true,
		"unknown":    true,
	}
	linkCertainties = map[string]bool{
		"confirmed": true,
		"probable":  true,
		"disputed":  true,
		"unknown":   true,
	}
)

// validateUnionInput проверяет справочники, даты и версию, обрезая пробелы в
// текстовых полях. Пустые kind и status заменяются на «unknown».
func validateUnionInput(in UnionInput) (UnionInput, error) {
	kind, err := validateEnum("тип союза", in.Kind, unionKinds, defaultUnionKind)
	if err != nil {
		return UnionInput{}, err
	}
	status, err := validateEnum("статус союза", in.Status, unionStatuses, defaultUnionStatus)
	if err != nil {
		return UnionInput{}, err
	}
	start, err := normalizeDateID("даты начала", in.StartDateID)
	if err != nil {
		return UnionInput{}, err
	}
	end, err := normalizeDateID("даты окончания", in.EndDateID)
	if err != nil {
		return UnionInput{}, err
	}
	if in.Version < 0 {
		return UnionInput{}, fmt.Errorf("%w: версия союза не может быть отрицательной", ErrValidation)
	}

	return UnionInput{
		Kind:        kind,
		Status:      status,
		StartDateID: start,
		EndDateID:   end,
		PlaceText:   strings.TrimSpace(in.PlaceText),
		Notes:       strings.TrimSpace(in.Notes),
		Version:     in.Version,
	}, nil
}

// validatePartners проверяет состав партнёров при создании союза: минимум
// два, без пустых и повторяющихся персон, с допустимыми ролями и позициями.
// Если позиция не задана, она берётся из порядка в срезе (1, 2, …).
func validatePartners(partners []PartnerInput) ([]PartnerInput, error) {
	if len(partners) < MinUnionPartners {
		return nil, fmt.Errorf("%w: у союза должно быть не меньше %d партнёров",
			ErrValidation, MinUnionPartners)
	}

	result := make([]PartnerInput, 0, len(partners))
	seen := make(map[uuid.UUID]bool, len(partners))
	for i, partner := range partners {
		if partner.PersonID == uuid.Nil {
			return nil, fmt.Errorf("%w: пустой идентификатор персоны в партнёрах", ErrValidation)
		}
		if seen[partner.PersonID] {
			return nil, fmt.Errorf("%w: персона %s указана в партнёрах дважды",
				ErrValidation, partner.PersonID)
		}
		seen[partner.PersonID] = true

		role, err := validateEnum("роль партнёра", partner.Role, partnerRoles, defaultPartnerRole)
		if err != nil {
			return nil, err
		}
		position := partner.Position
		switch {
		case position < 0:
			return nil, fmt.Errorf("%w: позиция партнёра не может быть отрицательной", ErrValidation)
		case position == 0:
			position = i + 1
		}
		result = append(result, PartnerInput{
			PersonID: partner.PersonID,
			Role:     role,
			Position: position,
		})
	}
	return result, nil
}

// validateLinkInput проверяет связь родитель–ребёнок: идентификаторы не
// пустые, родитель и ребёнок — разные персоны, справочники допустимы.
func validateLinkInput(in LinkInput) (LinkInput, error) {
	if in.ParentID == uuid.Nil {
		return LinkInput{}, fmt.Errorf("%w: пустой идентификатор родителя", ErrValidation)
	}
	if in.ChildID == uuid.Nil {
		return LinkInput{}, fmt.Errorf("%w: пустой идентификатор ребёнка", ErrValidation)
	}
	if in.ParentID == in.ChildID {
		return LinkInput{}, fmt.Errorf("%w: персона не может быть родителем сама себе", ErrValidation)
	}

	kind, err := validateEnum("вид связи", in.Kind, linkKinds, defaultLinkKind)
	if err != nil {
		return LinkInput{}, err
	}
	certainty, err := validateEnum("достоверность связи", in.Certainty, linkCertainties, defaultLinkCertainty)
	if err != nil {
		return LinkInput{}, err
	}
	return LinkInput{
		ParentID:  in.ParentID,
		ChildID:   in.ChildID,
		Kind:      kind,
		Certainty: certainty,
		Notes:     strings.TrimSpace(in.Notes),
	}, nil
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

// normalizeDateID проверяет необязательный идентификатор даты: nil — даты
// нет, нулевой UUID — ошибка ввода.
func normalizeDateID(what string, id *uuid.UUID) (*uuid.UUID, error) {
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
