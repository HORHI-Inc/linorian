package authz_test

import (
	"context"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/google/uuid"
)

// allActions — полный список действий матрицы. Новое действие обязано попасть
// сюда и в таблицу ниже, иначе тест не проверит его ни для одной роли.
var allActions = []authz.Action{
	authz.ActionTreeRead,
	authz.ActionTreeUpdate,
	authz.ActionTreeDelete,
	authz.ActionMemberList,
	authz.ActionMemberInvite,
	authz.ActionMemberRoleChange,
	authz.ActionMemberRemove,
}

func TestCan(t *testing.T) {
	tests := []struct {
		name    string
		role    authz.Role
		action  authz.Action
		allowed bool
	}{
		// tree_admin может всё.
		{"tree_admin читает дерево", authz.RoleTreeAdmin, authz.ActionTreeRead, true},
		{"tree_admin меняет дерево", authz.RoleTreeAdmin, authz.ActionTreeUpdate, true},
		{"tree_admin удаляет дерево", authz.RoleTreeAdmin, authz.ActionTreeDelete, true},
		{"tree_admin видит участников", authz.RoleTreeAdmin, authz.ActionMemberList, true},
		{"tree_admin приглашает", authz.RoleTreeAdmin, authz.ActionMemberInvite, true},
		{"tree_admin меняет роль", authz.RoleTreeAdmin, authz.ActionMemberRoleChange, true},
		{"tree_admin удаляет участника", authz.RoleTreeAdmin, authz.ActionMemberRemove, true},

		// editor читает, но не меняет состав и параметры дерева.
		{"editor читает дерево", authz.RoleEditor, authz.ActionTreeRead, true},
		{"editor меняет дерево", authz.RoleEditor, authz.ActionTreeUpdate, false},
		{"editor удаляет дерево", authz.RoleEditor, authz.ActionTreeDelete, false},
		{"editor видит участников", authz.RoleEditor, authz.ActionMemberList, true},
		{"editor приглашает", authz.RoleEditor, authz.ActionMemberInvite, false},
		{"editor меняет роль", authz.RoleEditor, authz.ActionMemberRoleChange, false},
		{"editor удаляет участника", authz.RoleEditor, authz.ActionMemberRemove, false},

		// researcher читает, но не меняет состав и параметры дерева.
		{"researcher читает дерево", authz.RoleResearcher, authz.ActionTreeRead, true},
		{"researcher меняет дерево", authz.RoleResearcher, authz.ActionTreeUpdate, false},
		{"researcher удаляет дерево", authz.RoleResearcher, authz.ActionTreeDelete, false},
		{"researcher видит участников", authz.RoleResearcher, authz.ActionMemberList, true},
		{"researcher приглашает", authz.RoleResearcher, authz.ActionMemberInvite, false},
		{"researcher меняет роль", authz.RoleResearcher, authz.ActionMemberRoleChange, false},
		{"researcher удаляет участника", authz.RoleResearcher, authz.ActionMemberRemove, false},

		// viewer читает, но не меняет состав и параметры дерева.
		{"viewer читает дерево", authz.RoleViewer, authz.ActionTreeRead, true},
		{"viewer меняет дерево", authz.RoleViewer, authz.ActionTreeUpdate, false},
		{"viewer удаляет дерево", authz.RoleViewer, authz.ActionTreeDelete, false},
		{"viewer видит участников", authz.RoleViewer, authz.ActionMemberList, true},
		{"viewer приглашает", authz.RoleViewer, authz.ActionMemberInvite, false},
		{"viewer меняет роль", authz.RoleViewer, authz.ActionMemberRoleChange, false},
		{"viewer удаляет участника", authz.RoleViewer, authz.ActionMemberRemove, false},

		// Всё неизвестное запрещено по умолчанию.
		{"неизвестная роль", authz.Role("owner"), authz.ActionTreeRead, false},
		{"пустая роль", authz.Role(""), authz.ActionMemberList, false},
		{"неизвестное действие у tree_admin", authz.RoleTreeAdmin, authz.Action("person.delete"), false},
		{"неизвестное действие у viewer", authz.RoleViewer, authz.Action("person.read"), false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := authz.Can(tt.role, tt.action); got != tt.allowed {
				t.Errorf("Can(%q, %q) = %v, хотим %v", tt.role, tt.action, got, tt.allowed)
			}
		})
	}
}

// TestCanMatrixCoversAllActions матрица проверяется для каждой роли и каждого
// действия: добавленное действие без строки в тесте уронит этот тест.
func TestCanMatrixCoversAllActions(t *testing.T) {
	roles := []authz.Role{
		authz.RoleTreeAdmin,
		authz.RoleEditor,
		authz.RoleResearcher,
		authz.RoleViewer,
	}
	for _, role := range roles {
		for _, action := range allActions {
			t.Run(string(role)+"/"+string(action), func(t *testing.T) {
				want := role == authz.RoleTreeAdmin ||
					action == authz.ActionTreeRead ||
					action == authz.ActionMemberList
				if got := authz.Can(role, action); got != want {
					t.Errorf("Can(%q, %q) = %v, хотим %v", role, action, got, want)
				}
			})
		}
	}
}

func TestParseRole(t *testing.T) {
	tests := []struct {
		name  string
		input string
		want  authz.Role
		ok    bool
	}{
		{"tree_admin", "tree_admin", authz.RoleTreeAdmin, true},
		{"editor", "editor", authz.RoleEditor, true},
		{"researcher", "researcher", authz.RoleResearcher, true},
		{"viewer", "viewer", authz.RoleViewer, true},
		{"пустая строка", "", "", false},
		{"старая роль owner", "owner", "", false},
		{"старая роль admin", "admin", "", false},
		{"верхний регистр", "TREE_ADMIN", "", false},
		{"пробелы", " viewer ", "", false},
		{"неизвестная роль", "superuser", "", false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := authz.ParseRole(tt.input)
			if ok != tt.ok {
				t.Fatalf("ParseRole(%q) ok = %v, хотим %v", tt.input, ok, tt.ok)
			}
			if got != tt.want {
				t.Errorf("ParseRole(%q) = %q, хотим %q", tt.input, got, tt.want)
			}
		})
	}
}

func TestRoleValid(t *testing.T) {
	roles := []authz.Role{
		authz.RoleTreeAdmin,
		authz.RoleEditor,
		authz.RoleResearcher,
		authz.RoleViewer,
	}
	for _, role := range roles {
		if !role.Valid() {
			t.Errorf("Role(%q).Valid() = false, хотим true", role)
		}
	}
	for _, role := range []authz.Role{"", "owner", "admin", "TreeAdmin"} {
		if role.Valid() {
			t.Errorf("Role(%q).Valid() = true, хотим false", role)
		}
	}
}

func TestUserIDFromContext(t *testing.T) {
	t.Run("пустой контекст", func(t *testing.T) {
		if id, ok := authz.UserIDFrom(context.Background()); ok || id != uuid.Nil {
			t.Fatalf("UserIDFrom(empty) = (%v, %v), хотим (Nil, false)", id, ok)
		}
	})

	t.Run("пользователь сохранён", func(t *testing.T) {
		want := uuid.New()
		ctx := authz.WithUserID(context.Background(), want)
		got, ok := authz.UserIDFrom(ctx)
		if !ok {
			t.Fatal("UserIDFrom вернул false для сохранённого пользователя")
		}
		if got != want {
			t.Fatalf("UserIDFrom = %v, хотим %v", got, want)
		}
	})

	t.Run("нулевой uuid не считается аутентификацией", func(t *testing.T) {
		ctx := authz.WithUserID(context.Background(), uuid.Nil)
		if id, ok := authz.UserIDFrom(ctx); ok || id != uuid.Nil {
			t.Fatalf("UserIDFrom(Nil) = (%v, %v), хотим (Nil, false)", id, ok)
		}
	})
}
