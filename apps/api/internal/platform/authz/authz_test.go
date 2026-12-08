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
	authz.ActionTreeSearch,
	authz.ActionTreeGraph,
	authz.ActionMemberList,
	authz.ActionMemberInvite,
	authz.ActionMemberRoleChange,
	authz.ActionMemberRemove,
	authz.ActionPersonRead,
	authz.ActionPersonCreate,
	authz.ActionPersonUpdate,
	authz.ActionPersonDelete,
	authz.ActionFamilyRead,
	authz.ActionFamilyCreate,
	authz.ActionFamilyUpdate,
	authz.ActionFamilyDelete,
	authz.ActionEventRead,
	authz.ActionEventCreate,
	authz.ActionEventUpdate,
	authz.ActionEventDelete,
}

// readActions — действия чтения, разрешённые любой роли дерева.
var readActions = map[authz.Action]bool{
	authz.ActionTreeRead:   true,
	authz.ActionTreeSearch: true,
	authz.ActionTreeGraph:  true,
	authz.ActionMemberList: true,
	authz.ActionPersonRead: true,
	authz.ActionFamilyRead: true,
	authz.ActionEventRead:  true,
}

// editorActions — действия редактора: доменные данные, но не состав дерева.
var editorActions = map[authz.Action]bool{
	authz.ActionPersonCreate: true,
	authz.ActionPersonUpdate: true,
	authz.ActionPersonDelete: true,
	authz.ActionFamilyCreate: true,
	authz.ActionFamilyUpdate: true,
	authz.ActionFamilyDelete: true,
	authz.ActionEventCreate:  true,
	authz.ActionEventUpdate:  true,
	authz.ActionEventDelete:  true,
}

func TestCan(t *testing.T) {
	tests := []struct {
		name    string
		role    authz.Role
		action  authz.Action
		allowed bool
	}{
		// tree_admin может всё известное.
		{"tree_admin читает дерево", authz.RoleTreeAdmin, authz.ActionTreeRead, true},
		{"tree_admin меняет дерево", authz.RoleTreeAdmin, authz.ActionTreeUpdate, true},
		{"tree_admin удаляет дерево", authz.RoleTreeAdmin, authz.ActionTreeDelete, true},
		{"tree_admin приглашает", authz.RoleTreeAdmin, authz.ActionMemberInvite, true},
		{"tree_admin создаёт персону", authz.RoleTreeAdmin, authz.ActionPersonCreate, true},
		{"tree_admin удаляет персону", authz.RoleTreeAdmin, authz.ActionPersonDelete, true},

		// editor читает и меняет доменные данные, но не состав дерева.
		{"editor читает дерево", authz.RoleEditor, authz.ActionTreeRead, true},
		{"editor меняет дерево", authz.RoleEditor, authz.ActionTreeUpdate, false},
		{"editor приглашает", authz.RoleEditor, authz.ActionMemberInvite, false},
		{"editor создаёт персону", authz.RoleEditor, authz.ActionPersonCreate, true},
		{"editor меняет персону", authz.RoleEditor, authz.ActionPersonUpdate, true},
		{"editor удаляет персону", authz.RoleEditor, authz.ActionPersonDelete, true},
		{"editor создаёт союз", authz.RoleEditor, authz.ActionFamilyCreate, true},
		{"editor создаёт событие", authz.RoleEditor, authz.ActionEventCreate, true},

		// researcher только читает.
		{"researcher читает персон", authz.RoleResearcher, authz.ActionPersonRead, true},
		{"researcher ищет", authz.RoleResearcher, authz.ActionTreeSearch, true},
		{"researcher строит граф", authz.RoleResearcher, authz.ActionTreeGraph, true},
		{"researcher создаёт персону", authz.RoleResearcher, authz.ActionPersonCreate, false},
		{"researcher меняет союз", authz.RoleResearcher, authz.ActionFamilyUpdate, false},

		// viewer только читает.
		{"viewer читает персон", authz.RoleViewer, authz.ActionPersonRead, true},
		{"viewer читает события", authz.RoleViewer, authz.ActionEventRead, true},
		{"viewer создаёт событие", authz.RoleViewer, authz.ActionEventCreate, false},
		{"viewer удаляет персону", authz.RoleViewer, authz.ActionPersonDelete, false},

		// Всё неизвестное запрещено по умолчанию.
		{"неизвестная роль", authz.Role("owner"), authz.ActionTreeRead, false},
		{"пустая роль", authz.Role(""), authz.ActionMemberList, false},
		{"неизвестное действие у tree_admin", authz.RoleTreeAdmin, authz.Action("person.purge"), false},
		{"неизвестное действие у editor", authz.RoleEditor, authz.Action("person.purge"), false},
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
					readActions[action] ||
					(role == authz.RoleEditor && editorActions[action])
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
