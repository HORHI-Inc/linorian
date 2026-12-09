package place

import (
	"testing"

	"github.com/google/uuid"
)

func TestValidatePlaceInputNormalization(t *testing.T) {
	source := "  osm  "
	input := PlaceInput{
		Kind:        "  city  ",
		CoordSource: source,
		License:     "  ODbL  ",
		Notes:       "  историческое место  ",
		Latitude:    float64Ptr(59.94),
		Longitude:   float64Ptr(30.31),
	}
	got, err := validatePlaceInput(uuid.Nil, input)
	if err != nil {
		t.Fatalf("validatePlaceInput: %v", err)
	}
	if got.Kind != "city" {
		t.Errorf("kind = %q, хотим city", got.Kind)
	}
	if got.CoordSource != "osm" {
		t.Errorf("coord_source = %q, хотим osm", got.CoordSource)
	}
	if got.License != "ODbL" || got.Notes != "историческое место" {
		t.Errorf("текст не обрезан: license %q, notes %q", got.License, got.Notes)
	}
	if got.Latitude == nil || *got.Latitude != 59.94 || got.Longitude == nil || *got.Longitude != 30.31 {
		t.Errorf("координаты потерялись: %+v", got)
	}
}

func TestValidatePlaceInputDefaults(t *testing.T) {
	got, err := validatePlaceInput(uuid.Nil, PlaceInput{})
	if err != nil {
		t.Fatalf("validatePlaceInput с пустым входом: %v", err)
	}
	if got.Kind != DefaultKind {
		t.Errorf("kind по умолчанию = %q, хотим %q", got.Kind, DefaultKind)
	}
	if got.CoordSource != "" || got.Latitude != nil || got.Longitude != nil {
		t.Errorf("необязательные поля не пусты: %+v", got)
	}
}

func TestValidateNameInputNormalization(t *testing.T) {
	start, end := 1703, 1914
	got, err := validateNameInput(NameInput{
		Name:            "  Санкт-Петербург  ",
		Language:        "  ru  ",
		Transliteration: "  Sankt-Peterburg  ",
		PeriodStart:     &start,
		PeriodEnd:       &end,
		Preferred:       true,
	})
	if err != nil {
		t.Fatalf("validateNameInput: %v", err)
	}
	if got.Name != "Санкт-Петербург" || got.Language != "ru" || got.Transliteration != "Sankt-Peterburg" {
		t.Errorf("поля не нормализованы: %+v", got)
	}
	if got.PeriodStart == nil || *got.PeriodStart != start || got.PeriodEnd == nil || *got.PeriodEnd != end {
		t.Errorf("период потерялся: %+v", got)
	}
	if !got.Preferred {
		t.Error("признак предпочтительного потерялся")
	}
}

func TestCycleDetected(t *testing.T) {
	a, b, c := uuid.New(), uuid.New(), uuid.New()

	tests := []struct {
		name      string
		placeID   uuid.UUID
		parentID  uuid.UUID
		ancestors []uuid.UUID
		want      bool
	}{
		{"родитель — само место", a, a, nil, true},
		{"родитель уже потомок", a, b, []uuid.UUID{b, c, a}, true},
		{"прямой потомок", a, b, []uuid.UUID{b, a}, true},
		{"посторонняя ветка", a, b, []uuid.UUID{b, c}, false},
		{"пустая цепочка", a, b, nil, false},
		{"повтор в цепочке без места", a, b, []uuid.UUID{b, c, b}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := cycleDetected(tt.placeID, tt.parentID, tt.ancestors); got != tt.want {
				t.Errorf("cycleDetected = %v, хотим %v", got, tt.want)
			}
		})
	}
}

func TestCheckCoordinate(t *testing.T) {
	tests := []struct {
		name    string
		value   float64
		limit   float64
		wantErr bool
	}{
		{"ноль", 0, 90, false},
		{"граница", 90, 90, false},
		{"отрицательная граница", -90, 90, false},
		{"чуть больше", 90.0001, 90, true},
		{"чуть меньше", -90.0001, 90, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkCoordinate("широта", tt.value, tt.limit)
			if (err != nil) != tt.wantErr {
				t.Errorf("checkCoordinate(%v) = %v, хотим ошибку %v", tt.value, err, tt.wantErr)
			}
		})
	}
}

func float64Ptr(value float64) *float64 { return &value }
