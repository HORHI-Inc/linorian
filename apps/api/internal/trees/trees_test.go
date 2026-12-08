package trees_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// Сервис обязан реализовывать интерфейс, который использует HTTP-слой.
var _ trees.ServiceAPI = (*trees.Service)(nil)

// validationService — сервис без базы: проверки входа должны срабатывать до
// первого запроса к PostgreSQL, поэтому nil-пул здесь безопасен.
func validationService() *trees.Service {
	return trees.NewService(nil)
}

func assertValidation(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, trees.ErrValidation) {
		t.Fatalf("ошибка = %v, хотим ErrValidation", err)
	}
}

func TestCreateValidation(t *testing.T) {
	userID := uuid.New()
	tests := []struct {
		name   string
		userID uuid.UUID
		tree   string
	}{
		{"пустое имя", userID, ""},
		{"имя из пробелов", userID, "   \t\n "},
		{"имя длиннее 160 символов", userID, strings.Repeat("я", 161)},
		{"пустой пользователь", uuid.Nil, "Романовы"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().Create(context.Background(), tt.userID, tt.tree)
			assertValidation(t, err)
		})
	}
}

func TestRenameValidation(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	tests := []struct {
		name   string
		userID uuid.UUID
		treeID uuid.UUID
		tree   string
	}{
		{"пустое имя", userID, treeID, ""},
		{"имя из пробелов", userID, treeID, "  "},
		{"имя длиннее 160 символов", userID, treeID, strings.Repeat("я", 161)},
		{"пустой пользователь", uuid.Nil, treeID, "Романовы"},
		{"пустое дерево", userID, uuid.Nil, "Романовы"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := validationService().Rename(context.Background(), tt.userID, tt.treeID, tt.tree)
			assertValidation(t, err)
		})
	}
}

func TestSetRoleValidation(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	targetID := uuid.New()

	tests := []struct {
		name     string
		actorID  uuid.UUID
		treeID   uuid.UUID
		targetID uuid.UUID
		role     authz.Role
	}{
		{"неизвестная роль", userID, treeID, targetID, authz.Role("owner")},
		{"пустая роль", userID, treeID, targetID, authz.Role("")},
		{"пустой пользователь", uuid.Nil, treeID, targetID, authz.RoleEditor},
		{"пустое дерево", userID, uuid.Nil, targetID, authz.RoleEditor},
		{"пустой участник", userID, treeID, uuid.Nil, authz.RoleEditor},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validationService().SetRole(context.Background(), tt.actorID, tt.treeID, tt.targetID, tt.role)
			assertValidation(t, err)
		})
	}
}

func TestAddMemberValidation(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	tests := []struct {
		name   string
		treeID uuid.UUID
		userID uuid.UUID
		role   authz.Role
	}{
		{"неизвестная роль", treeID, userID, authz.Role("admin")},
		{"пустое дерево", uuid.Nil, userID, authz.RoleViewer},
		{"пустой пользователь", treeID, uuid.Nil, authz.RoleViewer},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validationService().AddMember(context.Background(), tt.treeID, tt.userID, tt.role)
			assertValidation(t, err)
		})
	}
}

func TestRemoveMemberValidation(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	targetID := uuid.New()

	tests := []struct {
		name     string
		actorID  uuid.UUID
		treeID   uuid.UUID
		targetID uuid.UUID
	}{
		{"пустой пользователь", uuid.Nil, treeID, targetID},
		{"пустое дерево", userID, uuid.Nil, targetID},
		{"пустой участник", userID, treeID, uuid.Nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validationService().RemoveMember(context.Background(), tt.actorID, tt.treeID, tt.targetID)
			assertValidation(t, err)
		})
	}
}

func TestReadValidation(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	ctx := context.Background()
	service := validationService()

	_, err := service.ListForUser(ctx, uuid.Nil)
	assertValidation(t, err)

	_, _, err = service.Get(ctx, uuid.Nil, treeID)
	assertValidation(t, err)
	_, _, err = service.Get(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.RoleOf(ctx, uuid.Nil, treeID)
	assertValidation(t, err)
	_, err = service.RoleOf(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	_, err = service.Members(ctx, uuid.Nil, treeID)
	assertValidation(t, err)
	_, err = service.Members(ctx, userID, uuid.Nil)
	assertValidation(t, err)

	err = service.Delete(ctx, uuid.Nil, treeID)
	assertValidation(t, err)
	err = service.Delete(ctx, userID, uuid.Nil)
	assertValidation(t, err)
}

func TestMaxTreeAdmins(t *testing.T) {
	if trees.MaxTreeAdmins != 3 {
		t.Errorf("MaxTreeAdmins = %d, хотим 3: владелец плюс два администратора", trees.MaxTreeAdmins)
	}
}
