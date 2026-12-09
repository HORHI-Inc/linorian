package place

import (
	"fmt"
	"math"
	"strings"

	"github.com/google/uuid"
)

// Наборы допустимых значений совпадают с CHECK-ограничениями схемы 00012.
// Регистр значим: в базе и API хранится только нижнее написание.
var (
	placeKinds = map[string]bool{
		"country":  true,
		"region":   true,
		"district": true,
		"city":     true,
		"town":     true,
		"village":  true,
		"church":   true,
		"cemetery": true,
		"estate":   true,
		"other":    true,
	}
	coordSources = map[string]bool{
		"manual":   true,
		"wikidata": true,
		"osm":      true,
		"other":    true,
	}
)

// ValidKind сообщает, входит ли тип места в набор схемы. Пробелы по краям не
// значимы.
func ValidKind(kind string) bool {
	return placeKinds[strings.TrimSpace(kind)]
}

// ValidCoordSource сообщает, входит ли источник координат в набор схемы.
// Пробелы по краям не значимы.
func ValidCoordSource(source string) bool {
	return coordSources[strings.TrimSpace(source)]
}

// validatePlaceInput проверяет и нормализует поля места: тип и источник
// координат из наборов, координаты — вместе и в допустимых диапазонах,
// родитель — не сам себя. placeID == uuid.Nil при создании: тогда проверка
// родителя на самого себя невозможна, цикл проверяется запросом к базе.
func validatePlaceInput(placeID uuid.UUID, in PlaceInput) (PlaceInput, error) {
	kind := strings.TrimSpace(in.Kind)
	if kind == "" {
		kind = DefaultKind
	}
	if !ValidKind(kind) {
		return PlaceInput{}, fmt.Errorf("%w: неизвестный тип места %q", ErrValidation, kind)
	}

	source := strings.TrimSpace(in.CoordSource)
	if source != "" && !ValidCoordSource(source) {
		return PlaceInput{}, fmt.Errorf("%w: неизвестный источник координат %q", ErrValidation, source)
	}

	latitude, longitude := in.Latitude, in.Longitude
	if (latitude == nil) != (longitude == nil) {
		return PlaceInput{}, fmt.Errorf("%w: широта и долгота задаются вместе", ErrValidation)
	}
	if latitude != nil {
		if err := checkCoordinate("широта", *latitude, 90); err != nil {
			return PlaceInput{}, err
		}
		if err := checkCoordinate("долгота", *longitude, 180); err != nil {
			return PlaceInput{}, err
		}
	}

	if in.ParentID != nil {
		if *in.ParentID == uuid.Nil {
			return PlaceInput{}, fmt.Errorf("%w: пустой идентификатор родительского места", ErrValidation)
		}
		if placeID != uuid.Nil && *in.ParentID == placeID {
			return PlaceInput{}, fmt.Errorf("%w: место не может быть родителем само себе", ErrValidation)
		}
	}
	if in.Version < 0 {
		return PlaceInput{}, fmt.Errorf("%w: версия места не может быть отрицательной", ErrValidation)
	}

	return PlaceInput{
		ParentID:    in.ParentID,
		Kind:        kind,
		Latitude:    in.Latitude,
		Longitude:   in.Longitude,
		CoordSource: source,
		License:     strings.TrimSpace(in.License),
		Notes:       strings.TrimSpace(in.Notes),
		Version:     in.Version,
	}, nil
}

// checkCoordinate проверяет одну координату: конечное число в диапазоне
// −limit…limit. NaN и бесконечность отсекаются отдельно: они не проходят CHECK
// схемы и не должны доходить до базы.
func checkCoordinate(what string, value float64, limit float64) error {
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("%w: %s должна быть конечным числом", ErrValidation, what)
	}
	if value < -limit || value > limit {
		return fmt.Errorf("%w: %s должна быть в диапазоне −%g…%g", ErrValidation, what, limit, limit)
	}
	return nil
}

// validateNameInput проверяет и нормализует название места: название непустое,
// период не перевёрнут. Пустые language и transliteration допустимы; время
// применимости может быть известно только с одной стороны.
func validateNameInput(in NameInput) (NameInput, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return NameInput{}, fmt.Errorf("%w: название места не может быть пустым", ErrValidation)
	}
	if in.PeriodStart != nil && in.PeriodEnd != nil && *in.PeriodStart > *in.PeriodEnd {
		return NameInput{}, fmt.Errorf("%w: начало периода названия позже конца", ErrValidation)
	}
	return NameInput{
		Name:            name,
		Language:        strings.TrimSpace(in.Language),
		Transliteration: strings.TrimSpace(in.Transliteration),
		PeriodStart:     in.PeriodStart,
		PeriodEnd:       in.PeriodEnd,
		Preferred:       in.Preferred,
	}, nil
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}

// nullableText превращает пустую строку в NULL: в схеме coord_source
// необязателен, и пустое значение означает «источник не указан», а не пустую
// строку в базе.
func nullableText(value string) any {
	if value == "" {
		return nil
	}
	return value
}

// trimSpace обрезает пробелы по краям строки; вынесено отдельной функцией,
// чтобы не тянуть strings в каждый файл пакета.
func trimSpace(value string) string {
	return strings.TrimSpace(value)
}
