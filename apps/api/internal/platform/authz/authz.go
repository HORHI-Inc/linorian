// Package authz — роли участия в дереве, действия над деревом и матрица
// доступа. Пакет не ходит в базу: он отвечает только на вопрос «разрешено ли
// роли действие», а проверку участия и загрузку роли делает доменный сервис.
package authz

import (
	"context"

	"github.com/google/uuid"
)

// Role — роль пользователя в границах конкретного дерева.
type Role string

// Роли участия в дереве. Владелец дерева тоже хранится как tree_admin:
// отдельной роли владельца нет, владение проверяется по tree.owner_user_id.
const (
	RoleTreeAdmin  Role = "tree_admin"
	RoleEditor     Role = "editor"
	RoleResearcher Role = "researcher"
	RoleViewer     Role = "viewer"
)

// Valid сообщает, что роль входит в известный набор.
func (r Role) Valid() bool {
	switch r {
	case RoleTreeAdmin, RoleEditor, RoleResearcher, RoleViewer:
		return true
	default:
		return false
	}
}

// String возвращает строковое представление роли для JSON и логов.
func (r Role) String() string { return string(r) }

// ParseRole разбирает роль из строки базы или запроса. Регистр значим:
// в БД и API хранится только нижнее написание из Valid.
func ParseRole(s string) (Role, bool) {
	role := Role(s)
	if !role.Valid() {
		return "", false
	}
	return role, true
}

// Action — действие, которое проверяется на сервере до чтения или изменения.
type Action string

// Действия над деревом и его участниками. Действия над персонами появятся
// в M2 вместе с Genealogy Core.
const (
	ActionTreeRead   Action = "tree.read"
	ActionTreeUpdate Action = "tree.update"
	ActionTreeDelete Action = "tree.delete"

	ActionMemberList       Action = "member.list"
	ActionMemberInvite     Action = "member.invite"
	ActionMemberRoleChange Action = "member.role_change"
	ActionMemberRemove     Action = "member.remove"
)

// Can отвечает, разрешено ли роли действие. tree_admin может всё; editor,
// researcher и viewer — только читать дерево и список участников. Неизвестные
// роль или действие запрещены по умолчанию.
func Can(role Role, action Action) bool {
	switch role {
	case RoleTreeAdmin:
		switch action {
		case ActionTreeRead, ActionTreeUpdate, ActionTreeDelete,
			ActionMemberList, ActionMemberInvite, ActionMemberRoleChange, ActionMemberRemove:
			return true
		}
		return false
	case RoleEditor, RoleResearcher, RoleViewer:
		return action == ActionTreeRead || action == ActionMemberList
	default:
		return false
	}
}

// userIDKey — закрытый тип ключа контекста, чтобы значение нельзя было
// подменить строкой или ключом из другого пакета.
type userIDKey struct{}

// WithUserID кладёт идентификатор аутентифицированного пользователя в контекст.
// Вызывается middleware после проверки сессии.
func WithUserID(ctx context.Context, userID uuid.UUID) context.Context {
	return context.WithValue(ctx, userIDKey{}, userID)
}

// UserIDFrom достаёт идентификатор пользователя из контекста. Второй результат
// false означает, что запрос не аутентифицирован.
func UserIDFrom(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(userIDKey{}).(uuid.UUID)
	if !ok || id == uuid.Nil {
		return uuid.Nil, false
	}
	return id, true
}
