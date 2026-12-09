package place_test

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/place"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// Сервис обязан реализовывать интерфейс, который использует HTTP-слой.
var _ place.ServiceAPI = (*place.Service)(nil)

// Пакет trees — штатная реализация RoleLookup для сборки API. Проверка
// компилятором фиксирует контракт между модулями.
var _ place.RoleLookup = (*trees.Service)(nil)

// fakeRoles подменяет проверку роли без базы.
type fakeRoles struct {
	role authz.Role
	err  error
}

func (f fakeRoles) RoleOf(context.Context, uuid.UUID, uuid.UUID) (authz.Role, error) {
	return f.role, f.err
}

// validationService — сервис без базы: проверки входа обязаны срабатывать до
// первого запроса к PostgreSQL, поэтому nil-пул здесь безопасен.
func validationService() *place.Service {
	return place.NewService(nil, nil, nil)
}

func assertValidation(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, place.ErrValidation) {
		t.Fatalf("ошибка = %v, хотим ErrValidation", err)
	}
}

func assertError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("ошибка = %v, хотим %v", got, want)
	}
}

// assertPassedValidation проверяет, что вход прошёл проверки и дошёл до
// отсутствующей зависимости: ошибка внутренняя, а не отказ по данным.
func assertPassedValidation(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("ожидали ошибку о неподключённой зависимости")
	}
	switch {
	case errors.Is(err, place.ErrValidation):
		t.Fatalf("вход не прошёл валидацию: %v", err)
	case errors.Is(err, place.ErrNotFound), errors.Is(err, place.ErrForbidden),
		errors.Is(err, place.ErrConflict), errors.Is(err, place.ErrVersionConflict):
		t.Fatalf("вход отклонён доменной ошибкой %v, хотим внутреннюю", err)
	}
}

func floatPtr(value float64) *float64 { return &value }
func intPtr(value int) *int           { return &value }
func uuidPtr(id uuid.UUID) *uuid.UUID { return &id }

func TestValidSets(t *testing.T) {
	for _, kind := range []string{
		"country", "region", "district", "city", "town", "village",
		"church", "cemetery", "estate", "other",
	} {
		if !place.ValidKind(kind) {
			t.Errorf("ValidKind(%q) = false, хотим true", kind)
		}
	}
	for _, kind := range []string{"", "City", "village2", "unknown", " country "} {
		// " country " проходит после обрезки пробелов — это допустимо; всё
		// остальное обязано отклоняться.
		want := kind == " country "
		if got := place.ValidKind(kind); got != want {
			t.Errorf("ValidKind(%q) = %v, хотим %v", kind, got, want)
		}
	}
	for _, source := range []string{"manual", "wikidata", "osm", "other"} {
		if !place.ValidCoordSource(source) {
			t.Errorf("ValidCoordSource(%q) = false, хотим true", source)
		}
	}
	for _, source := range []string{"", "gps", "Manual", "google"} {
		if place.ValidCoordSource(source) {
			t.Errorf("ValidCoordSource(%q) = true, хотим false", source)
		}
	}
}

func TestCreateValidation(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()
	parent := uuid.New()
	validInput := place.PlaceInput{
		Kind:        "city",
		Latitude:    floatPtr(59.94),
		Longitude:   floatPtr(30.31),
		CoordSource: "manual",
	}

	tests := []struct {
		name    string
		actorID uuid.UUID
		treeID  uuid.UUID
		input   place.PlaceInput
	}{
		{"пустой пользователь", uuid.Nil, treeID, validInput},
		{"пустое дерево", actor, uuid.Nil, validInput},
		{"неизвестный тип места", actor, treeID,
			place.PlaceInput{Kind: "metropolis"}},
		{"тип места в верхнем регистре", actor, treeID,
			place.PlaceInput{Kind: "City"}},
		{"только широта", actor, treeID,
			place.PlaceInput{Kind: "city", Latitude: floatPtr(59.94)}},
		{"только долгота", actor, treeID,
			place.PlaceInput{Kind: "city", Longitude: floatPtr(30.31)}},
		{"широта больше 90", actor, treeID,
			place.PlaceInput{Latitude: floatPtr(90.0001), Longitude: floatPtr(0)}},
		{"широта меньше −90", actor, treeID,
			place.PlaceInput{Latitude: floatPtr(-90.0001), Longitude: floatPtr(0)}},
		{"долгота больше 180", actor, treeID,
			place.PlaceInput{Latitude: floatPtr(0), Longitude: floatPtr(180.0001)}},
		{"долгота меньше −180", actor, treeID,
			place.PlaceInput{Latitude: floatPtr(0), Longitude: floatPtr(-180.0001)}},
		{"широта NaN", actor, treeID,
			place.PlaceInput{Latitude: floatPtr(math.NaN()), Longitude: floatPtr(0)}},
		{"долгота +Inf", actor, treeID,
			place.PlaceInput{Latitude: floatPtr(0), Longitude: floatPtr(math.Inf(1))}},
		{"широта −Inf", actor, treeID,
			place.PlaceInput{Latitude: floatPtr(math.Inf(-1)), Longitude: floatPtr(0)}},
		{"неизвестный источник координат", actor, treeID,
			place.PlaceInput{Latitude: floatPtr(0), Longitude: floatPtr(0), CoordSource: "gps"}},
		{"нулевой родитель", actor, treeID,
			place.PlaceInput{ParentID: uuidPtr(uuid.Nil)}},
		{"отрицательная версия", actor, treeID,
			place.PlaceInput{Kind: "city", Version: -1}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().Create(context.Background(), tt.actorID, tt.treeID, tt.input)
			assertValidation(t, err)
		})
	}

	t.Run("границы координат и ноль допустимы", func(t *testing.T) {
		service := place.NewService(nil, fakeRoles{err: errors.New("нет доступа")}, nil)
		for _, input := range []place.PlaceInput{
			{Kind: "city", Latitude: floatPtr(90), Longitude: floatPtr(180)},
			{Kind: "city", Latitude: floatPtr(-90), Longitude: floatPtr(-180)},
			{Kind: "city", Latitude: floatPtr(0), Longitude: floatPtr(0)},
		} {
			_, err := service.Create(context.Background(), actor, treeID, input)
			assertError(t, err, place.ErrNotFound)
		}
	})

	t.Run("пустые license и notes допустимы", func(t *testing.T) {
		service := place.NewService(nil, fakeRoles{err: errors.New("нет доступа")}, nil)
		_, err := service.Create(context.Background(), actor, treeID, place.PlaceInput{
			Kind: "city", ParentID: uuidPtr(parent),
		})
		assertError(t, err, place.ErrNotFound)
	})
}

func TestUpdateValidation(t *testing.T) {
	actor := uuid.New()
	placeID := uuid.New()
	validInput := place.PlaceInput{Kind: "village"}

	tests := []struct {
		name    string
		actorID uuid.UUID
		placeID uuid.UUID
		input   place.PlaceInput
	}{
		{"пустой пользователь", uuid.Nil, placeID, validInput},
		{"пустое место", actor, uuid.Nil, validInput},
		{"неизвестный тип", actor, placeID, place.PlaceInput{Kind: "hamlet"}},
		{"только широта", actor, placeID,
			place.PlaceInput{Latitude: floatPtr(10)}},
		{"широта вне диапазона", actor, placeID,
			place.PlaceInput{Latitude: floatPtr(-91), Longitude: floatPtr(0)}},
		{"неизвестный источник координат", actor, placeID,
			place.PlaceInput{Latitude: floatPtr(0), Longitude: floatPtr(0), CoordSource: "yandex"}},
		{"место — родитель само себе", actor, placeID,
			place.PlaceInput{ParentID: uuidPtr(placeID)}},
		{"нулевой родитель", actor, placeID,
			place.PlaceInput{ParentID: uuidPtr(uuid.Nil)}},
		{"отрицательная версия", actor, placeID,
			place.PlaceInput{Kind: "city", Version: -3}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().Update(context.Background(), tt.actorID, tt.placeID, tt.input)
			assertValidation(t, err)
		})
	}
}

func TestNameValidation(t *testing.T) {
	ctx := context.Background()
	service := validationService()
	actor := uuid.New()
	placeID := uuid.New()
	nameID := uuid.New()
	start := 1924
	end := 1991

	t.Run("AddName", func(t *testing.T) {
		tests := []struct {
			name    string
			actorID uuid.UUID
			placeID uuid.UUID
			input   place.NameInput
		}{
			{"пустой пользователь", uuid.Nil, placeID, place.NameInput{Name: "Петроград"}},
			{"пустое место", actor, uuid.Nil, place.NameInput{Name: "Петроград"}},
			{"пустое название", actor, placeID, place.NameInput{}},
			{"название из пробелов", actor, placeID, place.NameInput{Name: "   "}},
			{"начало периода позже конца", actor, placeID,
				place.NameInput{Name: "Петроград", PeriodStart: intPtr(end), PeriodEnd: intPtr(start)}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, err := service.AddName(ctx, tt.actorID, tt.placeID, tt.input)
				assertValidation(t, err)
			})
		}

		// Одинаковые границы периода и односторонний период допустимы.
		for _, input := range []place.NameInput{
			{Name: "Санкт-Петербург", PeriodStart: intPtr(start), PeriodEnd: intPtr(start)},
			{Name: "Санкт-Петербург", PeriodStart: intPtr(start)},
			{Name: "Санкт-Петербург", PeriodEnd: intPtr(start)},
		} {
			_, err := service.AddName(ctx, actor, placeID, input)
			assertPassedValidation(t, err)
		}
	})

	t.Run("UpdateName", func(t *testing.T) {
		tests := []struct {
			name    string
			actorID uuid.UUID
			nameID  uuid.UUID
			input   place.NameInput
		}{
			{"пустой пользователь", uuid.Nil, nameID, place.NameInput{Name: "Петроград"}},
			{"пустое название", actor, uuid.Nil, place.NameInput{Name: "Петроград"}},
			{"пустое название", actor, nameID, place.NameInput{}},
			{"перевёрнутый период", actor, nameID,
				place.NameInput{Name: "Петроград", PeriodStart: intPtr(end), PeriodEnd: intPtr(start)}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				_, err := service.UpdateName(ctx, tt.actorID, tt.nameID, tt.input)
				assertValidation(t, err)
			})
		}
	})

	t.Run("DeleteName", func(t *testing.T) {
		assertValidation(t, service.DeleteName(ctx, uuid.Nil, nameID))
		assertValidation(t, service.DeleteName(ctx, actor, uuid.Nil))
	})
}

func TestReadAndDeleteValidation(t *testing.T) {
	ctx := context.Background()
	service := validationService()
	userID := uuid.New()
	treeID := uuid.New()
	placeID := uuid.New()

	_, err := service.Get(ctx, uuid.Nil, placeID)
	assertValidation(t, err)
	_, err = service.Get(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.Names(ctx, uuid.Nil, placeID)
	assertValidation(t, err)
	_, err = service.Names(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.List(ctx, uuid.Nil, treeID, "")
	assertValidation(t, err)
	_, err = service.List(ctx, userID, uuid.Nil, "")
	assertValidation(t, err)

	_, err = service.MapPoints(ctx, uuid.Nil, treeID)
	assertValidation(t, err)
	_, err = service.MapPoints(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	assertValidation(t, service.Delete(ctx, uuid.Nil, placeID))
	assertValidation(t, service.Delete(ctx, userID, uuid.Nil))
}

func TestAccessBeforeDatabase(t *testing.T) {
	ctx := context.Background()
	actor := uuid.New()
	treeID := uuid.New()
	input := place.PlaceInput{Kind: "city"}

	t.Run("viewer не создаёт место — ErrForbidden", func(t *testing.T) {
		service := place.NewService(nil, fakeRoles{role: authz.RoleViewer}, nil)
		_, err := service.Create(ctx, actor, treeID, input)
		assertError(t, err, place.ErrForbidden)
	})

	t.Run("нет доступа — ErrNotFound", func(t *testing.T) {
		service := place.NewService(nil, fakeRoles{err: errors.New("нет доступа")}, nil)
		_, err := service.Create(ctx, actor, treeID, input)
		assertError(t, err, place.ErrNotFound)
	})

	t.Run("researcher проходит проверку прав, но падает на отсутствии базы", func(t *testing.T) {
		service := place.NewService(nil, fakeRoles{role: authz.RoleResearcher}, nil)
		_, err := service.Create(ctx, actor, treeID, input)
		assertPassedValidation(t, err)
	})

	t.Run("без проверки прав — понятная ошибка, а не паника", func(t *testing.T) {
		_, err := validationService().Create(ctx, actor, treeID, input)
		if err == nil {
			t.Fatal("ожидали ошибку о неподключённой проверке прав")
		}
		if errors.Is(err, place.ErrValidation) || errors.Is(err, place.ErrNotFound) ||
			errors.Is(err, place.ErrForbidden) {
			t.Errorf("ошибка = %v, хотим внутреннюю ошибку сборки", err)
		}
	})

	t.Run("Get без базы — внутренняя ошибка", func(t *testing.T) {
		_, err := validationService().Get(ctx, actor, uuid.New())
		assertPassedValidation(t, err)
	})
}

func TestEntityTypes(t *testing.T) {
	if place.EntityTypePlace != "place" {
		t.Errorf("EntityTypePlace = %q, хотим place", place.EntityTypePlace)
	}
	if place.EntityTypePlaceName != "place_name" {
		t.Errorf("EntityTypePlaceName = %q, хотим place_name", place.EntityTypePlaceName)
	}
	if place.DefaultKind != "other" {
		t.Errorf("DefaultKind = %q, хотим other", place.DefaultKind)
	}
}
