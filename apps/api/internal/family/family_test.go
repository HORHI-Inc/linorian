package family_test

import (
	"context"
	"errors"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/family"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// Сервис обязан реализовывать интерфейс, который использует HTTP-слой.
var _ family.ServiceAPI = (*family.Service)(nil)

// Пакет trees — штатная реализация RoleLookup для сборки API. Проверка
// компилятором фиксирует контракт между модулями.
var _ family.RoleLookup = (*trees.Service)(nil)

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
func validationService() *family.Service {
	return family.NewService(nil, nil, nil)
}

func assertValidation(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, family.ErrValidation) {
		t.Fatalf("ошибка = %v, хотим ErrValidation", err)
	}
}

func assertError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("ошибка = %v, хотим %v", got, want)
	}
}

// validPartners — минимальный корректный состав союза: две разные персоны.
func validPartners() []family.PartnerInput {
	return []family.PartnerInput{
		{PersonID: uuid.New(), Role: "spouse", Position: 1},
		{PersonID: uuid.New(), Role: "spouse", Position: 2},
	}
}

func TestCreateUnionValidation(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()
	first := uuid.New()
	second := uuid.New()
	partners := []family.PartnerInput{{PersonID: first}, {PersonID: second}}
	validInput := family.UnionInput{Kind: "marriage", Status: "current"}

	tests := []struct {
		name     string
		actorID  uuid.UUID
		treeID   uuid.UUID
		input    family.UnionInput
		partners []family.PartnerInput
	}{
		{"пустой пользователь", uuid.Nil, treeID, validInput, partners},
		{"пустое дерево", actor, uuid.Nil, validInput, partners},
		{"неизвестный тип союза", actor, treeID, family.UnionInput{Kind: "married"}, partners},
		{"неизвестный статус союза", actor, treeID, family.UnionInput{Status: "active"}, partners},
		{"нулевая дата начала", actor, treeID, family.UnionInput{StartDateID: &uuid.Nil}, partners},
		{"нулевая дата окончания", actor, treeID, family.UnionInput{EndDateID: &uuid.Nil}, partners},
		{"отрицательная версия", actor, treeID, family.UnionInput{Version: -1}, partners},
		{"нет партнёров", actor, treeID, validInput, nil},
		{"один партнёр", actor, treeID, validInput, partners[:1]},
		{"пустая персона", actor, treeID, validInput,
			[]family.PartnerInput{{PersonID: uuid.Nil}, {PersonID: second}}},
		{"дубликат персоны", actor, treeID, validInput,
			[]family.PartnerInput{{PersonID: first}, {PersonID: first}}},
		{"неизвестная роль партнёра", actor, treeID, validInput,
			[]family.PartnerInput{{PersonID: first, Role: "wife"}, {PersonID: second}}},
		{"отрицательная позиция", actor, treeID, validInput,
			[]family.PartnerInput{{PersonID: first, Position: -1}, {PersonID: second}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().CreateUnion(context.Background(), tt.actorID, tt.treeID, tt.input, tt.partners)
			assertValidation(t, err)
		})
	}
}

func TestCreateUnionAccessBeforeDatabase(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()

	t.Run("нет доступа — ErrNotFound", func(t *testing.T) {
		service := family.NewService(nil, fakeRoles{err: errors.New("нет доступа")}, nil)
		_, err := service.CreateUnion(context.Background(), actor, treeID,
			family.UnionInput{Kind: "marriage"}, validPartners())
		assertError(t, err, family.ErrNotFound)
	})

	t.Run("viewer не создаёт союз — ErrForbidden", func(t *testing.T) {
		service := family.NewService(nil, fakeRoles{role: authz.RoleViewer}, nil)
		_, err := service.CreateUnion(context.Background(), actor, treeID,
			family.UnionInput{Kind: "marriage"}, validPartners())
		assertError(t, err, family.ErrForbidden)
	})

	t.Run("без проверки прав — понятная ошибка, а не паника", func(t *testing.T) {
		_, err := validationService().CreateUnion(context.Background(), actor, treeID,
			family.UnionInput{Kind: "marriage"}, validPartners())
		if err == nil {
			t.Fatal("ожидали ошибку о неподключённой проверке прав")
		}
		if errors.Is(err, family.ErrValidation) || errors.Is(err, family.ErrNotFound) ||
			errors.Is(err, family.ErrForbidden) {
			t.Errorf("ошибка = %v, хотим внутреннюю ошибку сборки", err)
		}
	})
}

func TestGetUnionValidation(t *testing.T) {
	userID := uuid.New()
	unionID := uuid.New()

	_, _, err := validationService().GetUnion(context.Background(), uuid.Nil, unionID)
	assertValidation(t, err)
	_, _, err = validationService().GetUnion(context.Background(), userID, uuid.Nil)
	assertValidation(t, err)
}

func TestUpdateUnionValidation(t *testing.T) {
	actor := uuid.New()
	unionID := uuid.New()

	tests := []struct {
		name    string
		actorID uuid.UUID
		unionID uuid.UUID
		input   family.UnionInput
	}{
		{"пустой пользователь", uuid.Nil, unionID, family.UnionInput{}},
		{"пустой союз", actor, uuid.Nil, family.UnionInput{}},
		{"неизвестный тип союза", actor, unionID, family.UnionInput{Kind: "married"}},
		{"неизвестный статус", actor, unionID, family.UnionInput{Status: "active"}},
		{"нулевая дата начала", actor, unionID, family.UnionInput{StartDateID: &uuid.Nil}},
		{"отрицательная версия", actor, unionID, family.UnionInput{Version: -5}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().UpdateUnion(context.Background(), tt.actorID, tt.unionID, tt.input)
			assertValidation(t, err)
		})
	}
}

func TestDeleteAndListUnionValidation(t *testing.T) {
	ctx := context.Background()
	service := validationService()
	userID := uuid.New()
	treeID := uuid.New()
	unionID := uuid.New()

	assertValidation(t, service.DeleteUnion(ctx, uuid.Nil, unionID))
	assertValidation(t, service.DeleteUnion(ctx, userID, uuid.Nil))

	_, err := service.ListUnions(ctx, uuid.Nil, treeID)
	assertValidation(t, err)
	_, err = service.ListUnions(ctx, userID, uuid.Nil)
	assertValidation(t, err)
}

func TestPartnerValidation(t *testing.T) {
	ctx := context.Background()
	service := validationService()
	actor := uuid.New()
	unionID := uuid.New()
	personID := uuid.New()

	assertValidation(t, service.AddPartner(ctx, uuid.Nil, unionID, personID))
	assertValidation(t, service.AddPartner(ctx, actor, uuid.Nil, personID))
	assertValidation(t, service.AddPartner(ctx, actor, unionID, uuid.Nil))

	assertValidation(t, service.RemovePartner(ctx, uuid.Nil, unionID, personID))
	assertValidation(t, service.RemovePartner(ctx, actor, uuid.Nil, personID))
	assertValidation(t, service.RemovePartner(ctx, actor, unionID, uuid.Nil))
}

func TestCreateLinkValidation(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()
	parent := uuid.New()
	child := uuid.New()

	tests := []struct {
		name    string
		actorID uuid.UUID
		treeID  uuid.UUID
		input   family.LinkInput
	}{
		{"пустой пользователь", uuid.Nil, treeID, family.LinkInput{ParentID: parent, ChildID: child}},
		{"пустое дерево", actor, uuid.Nil, family.LinkInput{ParentID: parent, ChildID: child}},
		{"пустой родитель", actor, treeID, family.LinkInput{ChildID: child}},
		{"пустой ребёнок", actor, treeID, family.LinkInput{ParentID: parent}},
		{"родитель равен ребёнку", actor, treeID, family.LinkInput{ParentID: parent, ChildID: parent}},
		{"неизвестный вид связи", actor, treeID,
			family.LinkInput{ParentID: parent, ChildID: child, Kind: "genetic"}},
		{"неизвестная достоверность", actor, treeID,
			family.LinkInput{ParentID: parent, ChildID: child, Certainty: "maybe"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().CreateLink(context.Background(), tt.actorID, tt.treeID, tt.input)
			assertValidation(t, err)
		})
	}
}

func TestCreateLinkAccessBeforeDatabase(t *testing.T) {
	actor := uuid.New()
	treeID := uuid.New()
	input := family.LinkInput{ParentID: uuid.New(), ChildID: uuid.New()}

	service := family.NewService(nil, fakeRoles{role: authz.RoleViewer}, nil)
	_, err := service.CreateLink(context.Background(), actor, treeID, input)
	assertError(t, err, family.ErrForbidden)

	service = family.NewService(nil, fakeRoles{err: errors.New("нет доступа")}, nil)
	_, err = service.CreateLink(context.Background(), actor, treeID, input)
	assertError(t, err, family.ErrNotFound)
}

func TestListAndDeleteLinkValidation(t *testing.T) {
	ctx := context.Background()
	service := validationService()
	userID := uuid.New()
	treeID := uuid.New()
	linkID := uuid.New()

	_, err := service.ListLinks(ctx, uuid.Nil, treeID)
	assertValidation(t, err)
	_, err = service.ListLinks(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	assertValidation(t, service.DeleteLink(ctx, uuid.Nil, linkID))
	assertValidation(t, service.DeleteLink(ctx, userID, uuid.Nil))
}

func TestMinUnionPartners(t *testing.T) {
	if family.MinUnionPartners != 2 {
		t.Errorf("MinUnionPartners = %d, хотим 2: союз — это минимум двое", family.MinUnionPartners)
	}
}
