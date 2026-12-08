package event_test

import (
	"context"
	"errors"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/event"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/dateexpr"
	"github.com/google/uuid"
)

// Сервис обязан реализовывать интерфейс, который использует HTTP-слой.
var _ event.ServiceAPI = (*event.Service)(nil)

// fakeRoles подменяет проверку участия в дереве: тесты без базы не должны
// ходить в trees.Service.
type fakeRoles struct {
	role authz.Role
	err  error
}

func (f *fakeRoles) RoleOf(context.Context, uuid.UUID, uuid.UUID) (authz.Role, error) {
	return f.role, f.err
}

// serviceWithoutDB создаёт сервис с подменённой проверкой ролей и без базы:
// проверки входа обязаны срабатывать до первого запроса к PostgreSQL.
func serviceWithoutDB(role authz.Role) *event.Service {
	return event.NewService(nil, &fakeRoles{role: role}, nil)
}

func assertValidation(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, event.ErrValidation) {
		t.Fatalf("ошибка = %v, хотим ErrValidation", err)
	}
}

// validInput — минимальное корректное событие: тип birth и дата «1900».
func validInput() event.EventInput {
	return event.EventInput{
		Kind: event.KindBirth,
		Date: &dateexpr.Input{Raw: "1900"},
	}
}

// validParticipants — минимальный набор: один субъект.
func validParticipants() []event.ParticipantInput {
	return []event.ParticipantInput{{
		PersonID: uuid.New(),
		Role:     event.RoleSubject,
		Position: 0,
	}}
}

func TestCreateValidation(t *testing.T) {
	personID := uuid.New()
	tests := []struct {
		name         string
		actorID      uuid.UUID
		treeID       uuid.UUID
		input        event.EventInput
		participants []event.ParticipantInput
	}{
		{"пустой пользователь", uuid.Nil, uuid.New(), validInput(), validParticipants()},
		{"пустое дерево", uuid.New(), uuid.Nil, validInput(), validParticipants()},
		{"пустой тип", uuid.New(), uuid.New(), event.EventInput{}, validParticipants()},
		{"неизвестный тип", uuid.New(), uuid.New(), event.EventInput{Kind: "baptism"}, validParticipants()},
		{"custom без customKind", uuid.New(), uuid.New(), event.EventInput{Kind: event.KindCustom}, validParticipants()},
		{"без участников", uuid.New(), uuid.New(), validInput(), nil},
		{"без субъекта", uuid.New(), uuid.New(), validInput(), []event.ParticipantInput{{PersonID: personID, Role: event.RoleWitness}}},
		{"пустая персона", uuid.New(), uuid.New(), validInput(), []event.ParticipantInput{{PersonID: uuid.Nil, Role: event.RoleSubject}}},
		{"неизвестная роль", uuid.New(), uuid.New(), validInput(), []event.ParticipantInput{{PersonID: personID, Role: "godparent"}}},
		{"отрицательная позиция", uuid.New(), uuid.New(), validInput(), []event.ParticipantInput{{PersonID: personID, Role: event.RoleSubject, Position: -1}}},
		{"повтор участника", uuid.New(), uuid.New(), validInput(), []event.ParticipantInput{
			{PersonID: personID, Role: event.RoleSubject},
			{PersonID: personID, Role: event.RoleSubject},
		}},
		{"неверная дата", uuid.New(), uuid.New(), event.EventInput{Kind: event.KindBirth, Date: &dateexpr.Input{Raw: "32 мая 1904"}}, validParticipants()},
		{"неверный календарь даты", uuid.New(), uuid.New(), event.EventInput{Kind: event.KindBirth, Date: &dateexpr.Input{Raw: "1900", Calendar: "old_style"}}, validParticipants()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := serviceWithoutDB(authz.RoleEditor)
			_, err := service.Create(context.Background(), tt.actorID, tt.treeID, tt.input, tt.participants)
			assertValidation(t, err)
		})
	}
}

func TestCreatePermissions(t *testing.T) {
	ctx := context.Background()
	actorID := uuid.New()
	treeID := uuid.New()

	tests := []struct {
		name string
		role authz.Role
	}{
		{"viewer", authz.RoleViewer},
		{"researcher", authz.RoleResearcher},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := serviceWithoutDB(tt.role)
			_, err := service.Create(ctx, actorID, treeID, validInput(), validParticipants())
			if !errors.Is(err, event.ErrForbidden) {
				t.Fatalf("ошибка = %v, хотим ErrForbidden", err)
			}
		})
	}

	t.Run("editor без базы", func(t *testing.T) {
		service := serviceWithoutDB(authz.RoleEditor)
		_, err := service.Create(ctx, actorID, treeID, validInput(), validParticipants())
		if err == nil {
			t.Fatal("Create без базы вернул успех")
		}
		if errors.Is(err, event.ErrForbidden) || errors.Is(err, event.ErrValidation) {
			t.Fatalf("ошибка = %v, хотим ошибку настройки сервиса", err)
		}
	})

	t.Run("чужое дерево неотличимо от несуществующего", func(t *testing.T) {
		service := event.NewService(nil, &fakeRoles{err: errors.New("trees: не найдено")}, nil)
		_, err := service.Create(ctx, actorID, treeID, validInput(), validParticipants())
		if !errors.Is(err, event.ErrNotFound) {
			t.Fatalf("ошибка = %v, хотим ErrNotFound", err)
		}
	})
}

func TestReadValidation(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	eventID := uuid.New()
	service := event.NewService(nil, &fakeRoles{role: authz.RoleViewer}, nil)

	_, _, err := service.Get(ctx, uuid.Nil, eventID)
	assertValidation(t, err)
	_, _, err = service.Get(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.List(ctx, uuid.Nil, uuid.New(), "", 0, 0)
	assertValidation(t, err)
	_, err = service.List(ctx, userID, uuid.Nil, "", 0, 0)
	assertValidation(t, err)
	_, err = service.List(ctx, userID, uuid.New(), "baptism", 0, 0)
	assertValidation(t, err)
}

func TestUpdateValidation(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	eventID := uuid.New()
	service := serviceWithoutDB(authz.RoleEditor)

	_, err := service.Update(ctx, uuid.Nil, eventID, validInput())
	assertValidation(t, err)
	_, err = service.Update(ctx, userID, uuid.Nil, validInput())
	assertValidation(t, err)
	_, err = service.Update(ctx, userID, eventID, event.EventInput{Kind: "baptism"})
	assertValidation(t, err)
	_, err = service.Update(ctx, userID, eventID, event.EventInput{Kind: event.KindCustom})
	assertValidation(t, err)
	_, err = service.Update(ctx, userID, eventID, event.EventInput{
		Kind: event.KindBirth,
		Date: &dateexpr.Input{Raw: "31.02.1900"},
	})
	assertValidation(t, err)
}

func TestDeleteValidation(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	eventID := uuid.New()
	service := serviceWithoutDB(authz.RoleEditor)

	err := service.Delete(ctx, uuid.Nil, eventID)
	assertValidation(t, err)
	err = service.Delete(ctx, userID, uuid.Nil)
	assertValidation(t, err)
}

func TestParticipantValidation(t *testing.T) {
	ctx := context.Background()
	userID := uuid.New()
	eventID := uuid.New()
	personID := uuid.New()
	service := serviceWithoutDB(authz.RoleEditor)

	tests := []struct {
		name string
		call func() error
	}{
		{"добавление: пустой пользователь", func() error {
			_, err := service.AddParticipant(ctx, uuid.Nil, eventID, event.ParticipantInput{PersonID: personID, Role: event.RoleWitness})
			return err
		}},
		{"добавление: пустое событие", func() error {
			_, err := service.AddParticipant(ctx, userID, uuid.Nil, event.ParticipantInput{PersonID: personID, Role: event.RoleWitness})
			return err
		}},
		{"добавление: пустая персона", func() error {
			_, err := service.AddParticipant(ctx, userID, eventID, event.ParticipantInput{Role: event.RoleWitness})
			return err
		}},
		{"добавление: неизвестная роль", func() error {
			_, err := service.AddParticipant(ctx, userID, eventID, event.ParticipantInput{PersonID: personID, Role: "godparent"})
			return err
		}},
		{"добавление: отрицательная позиция", func() error {
			_, err := service.AddParticipant(ctx, userID, eventID, event.ParticipantInput{PersonID: personID, Role: event.RoleWitness, Position: -1})
			return err
		}},
		{"удаление: пустой пользователь", func() error {
			return service.RemoveParticipant(ctx, uuid.Nil, eventID, personID, event.RoleWitness)
		}},
		{"удаление: пустое событие", func() error {
			return service.RemoveParticipant(ctx, userID, uuid.Nil, personID, event.RoleWitness)
		}},
		{"удаление: пустая персона", func() error {
			return service.RemoveParticipant(ctx, userID, eventID, uuid.Nil, event.RoleWitness)
		}},
		{"удаление: неизвестная роль", func() error {
			return service.RemoveParticipant(ctx, userID, eventID, personID, "godparent")
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertValidation(t, tt.call())
		})
	}
}

func TestKindAndRoleSets(t *testing.T) {
	for _, kind := range []string{
		event.KindBirth, event.KindDeath, event.KindMarriage, event.KindDivorce,
		event.KindResidence, event.KindEducation, event.KindOccupation,
		event.KindMilitary, event.KindMigration, event.KindAward, event.KindCustom,
	} {
		if !event.ValidKind(kind) {
			t.Errorf("ValidKind(%q) = false", kind)
		}
	}
	for _, kind := range []string{"", "baptism", "BIRTH", " custom "} {
		if event.ValidKind(kind) {
			t.Errorf("ValidKind(%q) = true", kind)
		}
	}

	for _, role := range []string{
		event.RoleSubject, event.RoleSpouse, event.RoleChild, event.RoleParent,
		event.RoleWitness, event.RoleOfficiant, event.RoleOther,
	} {
		if !event.ValidRole(role) {
			t.Errorf("ValidRole(%q) = false", role)
		}
	}
	for _, role := range []string{"", "godparent", "Subject"} {
		if event.ValidRole(role) {
			t.Errorf("ValidRole(%q) = true", role)
		}
	}
}

func TestEntityType(t *testing.T) {
	if event.EntityType != "genealogy_event" {
		t.Errorf("EntityType = %q, хотим genealogy_event", event.EntityType)
	}
}
