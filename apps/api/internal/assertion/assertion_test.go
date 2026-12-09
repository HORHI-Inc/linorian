package assertion_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/assertion"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// Сервис обязан реализовывать интерфейс, который использует HTTP-слой.
var _ assertion.ServiceAPI = (*assertion.Service)(nil)

// Пакет trees — штатная реализация RoleLookup для сборки API. Проверка
// компилятором фиксирует контракт между модулями.
var _ assertion.RoleLookup = (*trees.Service)(nil)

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
func validationService() *assertion.Service {
	return assertion.NewService(nil, nil, nil)
}

func validInput() assertion.Input {
	return assertion.Input{
		SubjectType: assertion.SubjectPerson,
		SubjectID:   uuid.New(),
		Predicate:   "birth",
		Value:       json.RawMessage(`{"date":"1900"}`),
	}
}

func assertValidation(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, assertion.ErrValidation) {
		t.Fatalf("ошибка = %v, хотим ErrValidation", err)
	}
}

func assertError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("ошибка = %v, хотим %v", got, want)
	}
}

func TestCreateValidation(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()

	tests := []struct {
		name    string
		actorID uuid.UUID
		treeID  uuid.UUID
		input   assertion.Input
	}{
		{"пустой пользователь", uuid.Nil, treeID, validInput()},
		{"пустое дерево", actor, uuid.Nil, validInput()},
		{"пустой тип субъекта", actor, treeID, func() assertion.Input {
			in := validInput()
			in.SubjectType = ""
			return in
		}()},
		{"неизвестный тип субъекта", actor, treeID, func() assertion.Input {
			in := validInput()
			in.SubjectType = "source"
			return in
		}()},
		{"пустой субъект", actor, treeID, func() assertion.Input {
			in := validInput()
			in.SubjectID = uuid.Nil
			return in
		}()},
		{"пустой предикат", actor, treeID, func() assertion.Input {
			in := validInput()
			in.Predicate = ""
			return in
		}()},
		{"неизвестный предикат", actor, treeID, func() assertion.Input {
			in := validInput()
			in.Predicate = "adoption"
			return in
		}()},
		{"неизвестный статус", actor, treeID, func() assertion.Input {
			in := validInput()
			in.Status = "verified"
			return in
		}()},
		{"пустое значение", actor, treeID, func() assertion.Input {
			in := validInput()
			in.Value = nil
			return in
		}()},
		{"невалидный JSON", actor, treeID, func() assertion.Input {
			in := validInput()
			in.Value = json.RawMessage(`{"date":`)
			return in
		}()},
		{"массив вместо объекта", actor, treeID, func() assertion.Input {
			in := validInput()
			in.Value = json.RawMessage(`[1,2]`)
			return in
		}()},
		{"строка вместо объекта", actor, treeID, func() assertion.Input {
			in := validInput()
			in.Value = json.RawMessage(`"1900"`)
			return in
		}()},
		{"null вместо объекта", actor, treeID, func() assertion.Input {
			in := validInput()
			in.Value = json.RawMessage(`null`)
			return in
		}()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().Create(context.Background(), tt.actorID, tt.treeID, tt.input)
			assertValidation(t, err)
		})
	}
}

func TestCreateStatusGuardBeforeDatabase(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()

	for _, status := range []string{
		assertion.StatusConfirmed,
		assertion.StatusDisputed,
		assertion.StatusRefuted,
	} {
		t.Run("researcher и статус "+status, func(t *testing.T) {
			service := assertion.NewService(nil, fakeRoles{role: authz.RoleResearcher}, nil)
			in := validInput()
			in.Status = status
			_, err := service.Create(context.Background(), actor, treeID, in)
			assertError(t, err, assertion.ErrForbidden)
		})
	}

	t.Run("viewer не создаёт утверждение", func(t *testing.T) {
		service := assertion.NewService(nil, fakeRoles{role: authz.RoleViewer}, nil)
		_, err := service.Create(context.Background(), actor, treeID, validInput())
		assertError(t, err, assertion.ErrForbidden)
	})

	t.Run("нет роли в дереве — ErrNotFound", func(t *testing.T) {
		service := assertion.NewService(nil, fakeRoles{err: errors.New("нет доступа")}, nil)
		_, err := service.Create(context.Background(), actor, treeID, validInput())
		assertError(t, err, assertion.ErrNotFound)
	})

	t.Run("проверка прав не подключена — внутренняя ошибка", func(t *testing.T) {
		_, err := validationService().Create(context.Background(), actor, treeID, validInput())
		if err == nil {
			t.Fatal("ожидали ошибку о неподключённой проверке прав")
		}
		if errors.Is(err, assertion.ErrValidation) || errors.Is(err, assertion.ErrNotFound) ||
			errors.Is(err, assertion.ErrForbidden) {
			t.Errorf("ошибка = %v, хотим внутреннюю ошибку сборки", err)
		}
	})
}

func TestUpdateValidation(t *testing.T) {
	actor := uuid.New()
	assertionID := uuid.New()
	valid := assertion.UpdateInput{
		Predicate: "birth",
		Value:     json.RawMessage(`{"date":"1900"}`),
	}

	tests := []struct {
		name        string
		actorID     uuid.UUID
		assertionID uuid.UUID
		input       assertion.UpdateInput
	}{
		{"пустой пользователь", uuid.Nil, assertionID, valid},
		{"пустое утверждение", actor, uuid.Nil, valid},
		{"пустой предикат", actor, assertionID, assertion.UpdateInput{
			Value: valid.Value,
		}},
		{"неизвестный предикат", actor, assertionID, assertion.UpdateInput{
			Predicate: "adoption", Value: valid.Value,
		}},
		{"пустое значение", actor, assertionID, assertion.UpdateInput{Predicate: "birth"}},
		{"массив вместо объекта", actor, assertionID, assertion.UpdateInput{
			Predicate: "birth", Value: json.RawMessage(`[]`),
		}},
		{"неизвестный статус", actor, assertionID, assertion.UpdateInput{
			Predicate: "birth", Value: valid.Value, Status: "verified",
		}},
		{"отрицательная версия", actor, assertionID, assertion.UpdateInput{
			Predicate: "birth", Value: valid.Value, Version: -1,
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().Update(context.Background(), tt.actorID, tt.assertionID, tt.input)
			assertValidation(t, err)
		})
	}
}

func TestReadAndDeleteValidation(t *testing.T) {
	ctx := context.Background()
	service := validationService()
	userID := uuid.New()
	treeID := uuid.New()
	assertionID := uuid.New()

	_, err := service.Get(ctx, uuid.Nil, assertionID)
	assertValidation(t, err)
	_, err = service.Get(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.List(ctx, uuid.Nil, treeID, "", uuid.Nil)
	assertValidation(t, err)
	_, err = service.List(ctx, userID, uuid.Nil, "", uuid.Nil)
	assertValidation(t, err)

	_, err = service.Evidence(ctx, uuid.Nil, assertionID)
	assertValidation(t, err)
	_, err = service.Evidence(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	assertValidation(t, service.Delete(ctx, uuid.Nil, assertionID))
	assertValidation(t, service.Delete(ctx, userID, uuid.Nil))
}

func TestListFilterValidation(t *testing.T) {
	ctx := context.Background()
	service := validationService()
	userID := uuid.New()
	treeID := uuid.New()
	subjectID := uuid.New()

	tests := []struct {
		name        string
		subjectType string
		subjectID   uuid.UUID
	}{
		{"тип без идентификатора", "person", uuid.Nil},
		{"идентификатор без типа", "", subjectID},
		{"неизвестный тип", "source", subjectID},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := service.List(ctx, userID, treeID, tt.subjectType, tt.subjectID)
			assertValidation(t, err)
		})
	}
}

func TestEvidenceValidation(t *testing.T) {
	ctx := context.Background()
	service := validationService()
	actor := uuid.New()
	assertionID := uuid.New()
	citationID := uuid.New()

	t.Run("добавление", func(t *testing.T) {
		_, err := service.AddEvidence(ctx, uuid.Nil, assertionID, citationID, "supports", "")
		assertValidation(t, err)
		_, err = service.AddEvidence(ctx, actor, uuid.Nil, citationID, "supports", "")
		assertValidation(t, err)
		_, err = service.AddEvidence(ctx, actor, assertionID, uuid.Nil, "supports", "")
		assertValidation(t, err)
		_, err = service.AddEvidence(ctx, actor, assertionID, citationID, "", "")
		assertValidation(t, err)
		_, err = service.AddEvidence(ctx, actor, assertionID, citationID, "support", "")
		assertValidation(t, err)
	})

	t.Run("удаление", func(t *testing.T) {
		assertValidation(t, service.RemoveEvidence(ctx, uuid.Nil, assertionID, citationID, "supports"))
		assertValidation(t, service.RemoveEvidence(ctx, actor, uuid.Nil, citationID, "supports"))
		assertValidation(t, service.RemoveEvidence(ctx, actor, assertionID, uuid.Nil, "supports"))
		assertValidation(t, service.RemoveEvidence(ctx, actor, assertionID, citationID, ""))
		assertValidation(t, service.RemoveEvidence(ctx, actor, assertionID, citationID, "opposes"))
	})
}

func TestDomainConstants(t *testing.T) {
	if assertion.EntityTypeAssertion != "assertion" {
		t.Errorf("EntityTypeAssertion = %q, хотим assertion", assertion.EntityTypeAssertion)
	}
	if assertion.SubjectPerson != "person" || assertion.SubjectEvent != "event" ||
		assertion.SubjectUnion != "union" || assertion.SubjectPlace != "place" {
		t.Error("типы субъектов разошлись со схемой: person|event|union|place")
	}
	if assertion.DirectionSupports != "supports" || assertion.DirectionRefutes != "refutes" {
		t.Error("направления доказательств разошлись со схемой: supports|refutes")
	}
}
