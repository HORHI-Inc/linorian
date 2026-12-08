package invitations_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/invitations"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/google/uuid"
)

// emptyService — сервис без базы и без сервиса деревьев: проверки входа должны
// срабатывать до первого запроса к PostgreSQL, поэтому nil-зависимости здесь
// безопасны.
func emptyService() *invitations.Service {
	return invitations.NewService(nil, nil, nil)
}

func assertValidation(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, invitations.ErrValidation) {
		t.Fatalf("ошибка = %v, хотим ErrValidation", err)
	}
}

func TestCreateValidationWithoutDB(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()

	tests := []struct {
		name  string
		actor uuid.UUID
		tree  uuid.UUID
		email string
		role  authz.Role
	}{
		{"пустой пользователь", uuid.Nil, treeID, "bob@example.com", authz.RoleViewer},
		{"пустое дерево", userID, uuid.Nil, "bob@example.com", authz.RoleViewer},
		{"неизвестная роль", userID, treeID, "bob@example.com", authz.Role("owner")},
		{"пустая роль", userID, treeID, "bob@example.com", authz.Role("")},
		{"email без домена", userID, treeID, "bob", authz.RoleViewer},
		{"email без локальной части", userID, treeID, "@example.com", authz.RoleViewer},
		{"email с пробелом", userID, treeID, "bo b@example.com", authz.RoleViewer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := emptyService().Create(context.Background(), tt.actor, tt.tree, tt.email, tt.role)
			assertValidation(t, err)
		})
	}
}

func TestCreateEmptyEmailIsAllowedWithoutDB(t *testing.T) {
	// Пустой email допустим: приглашение по ссылке. Сервис без зависимостей
	// обязан дойти до проверки настройки, а не отвергнуть адрес.
	_, _, err := emptyService().Create(context.Background(), uuid.New(), uuid.New(), "   ", authz.RoleViewer)
	if err == nil {
		t.Fatal("Create без зависимостей вернул nil, хотим ошибку настройки")
	}
	if errors.Is(err, invitations.ErrValidation) {
		t.Fatalf("пустой email не должен быть ошибкой валидации: %v", err)
	}
}

func TestAcceptInvalidTokenWithoutDB(t *testing.T) {
	userID := uuid.New()
	tests := []string{
		"",
		"   ",
		strings.Repeat("x", 300),
	}
	for _, token := range tests {
		_, err := emptyService().Accept(context.Background(), userID, token)
		if !errors.Is(err, invitations.ErrInvitationInvalid) {
			t.Errorf("Accept(%q): ошибка = %v, хотим ErrInvitationInvalid", token, err)
		}
	}
}

func TestAcceptValidationWithoutDB(t *testing.T) {
	_, err := emptyService().Accept(context.Background(), uuid.Nil, "token")
	assertValidation(t, err)
}

func TestListValidationWithoutDB(t *testing.T) {
	userID := uuid.New()
	treeID := uuid.New()
	if _, err := emptyService().List(context.Background(), uuid.Nil, treeID); !errors.Is(err, invitations.ErrValidation) {
		t.Errorf("List с пустым пользователем: ошибка = %v, хотим ErrValidation", err)
	}
	if _, err := emptyService().List(context.Background(), userID, uuid.Nil); !errors.Is(err, invitations.ErrValidation) {
		t.Errorf("List с пустым деревом: ошибка = %v, хотим ErrValidation", err)
	}
}

func TestRevokeValidationWithoutDB(t *testing.T) {
	userID := uuid.New()
	invID := uuid.New()
	if err := emptyService().Revoke(context.Background(), uuid.Nil, invID); !errors.Is(err, invitations.ErrValidation) {
		t.Errorf("Revoke с пустым пользователем: ошибка = %v, хотим ErrValidation", err)
	}
	if err := emptyService().Revoke(context.Background(), userID, uuid.Nil); !errors.Is(err, invitations.ErrValidation) {
		t.Errorf("Revoke с пустым приглашением: ошибка = %v, хотим ErrValidation", err)
	}
}
