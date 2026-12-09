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

// Действия над деревом, его участниками и доменными сущностями.
const (
	ActionTreeRead   Action = "tree.read"
	ActionTreeUpdate Action = "tree.update"
	ActionTreeDelete Action = "tree.delete"
	ActionTreeSearch Action = "tree.search"
	ActionTreeGraph  Action = "tree.graph"

	ActionMemberList       Action = "member.list"
	ActionMemberInvite     Action = "member.invite"
	ActionMemberRoleChange Action = "member.role_change"
	ActionMemberRemove     Action = "member.remove"

	ActionPersonRead   Action = "person.read"
	ActionPersonCreate Action = "person.create"
	ActionPersonUpdate Action = "person.update"
	ActionPersonDelete Action = "person.delete"

	ActionFamilyRead   Action = "family.read"
	ActionFamilyCreate Action = "family.create"
	ActionFamilyUpdate Action = "family.update"
	ActionFamilyDelete Action = "family.delete"

	ActionEventRead   Action = "event.read"
	ActionEventCreate Action = "event.create"
	ActionEventUpdate Action = "event.update"
	ActionEventDelete Action = "event.delete"

	ActionSourceRead   Action = "source.read"
	ActionSourceCreate Action = "source.create"
	ActionSourceUpdate Action = "source.update"
	ActionSourceDelete Action = "source.delete"

	ActionAssertionRead   Action = "assertion.read"
	ActionAssertionCreate Action = "assertion.create"
	ActionAssertionUpdate Action = "assertion.update"
	ActionAssertionDelete Action = "assertion.delete"

	ActionMediaRead   Action = "media.read"
	ActionMediaCreate Action = "media.create"
	ActionMediaUpdate Action = "media.update"
	ActionMediaDelete Action = "media.delete"

	ActionPlaceRead   Action = "place.read"
	ActionPlaceCreate Action = "place.create"
	ActionPlaceUpdate Action = "place.update"
	ActionPlaceDelete Action = "place.delete"
)

// readActions — действия чтения: разрешены любой роли дерева.
var readActions = map[Action]bool{
	ActionTreeRead:   true,
	ActionTreeSearch: true,
	ActionTreeGraph:  true,
	ActionMemberList: true,
	ActionPersonRead: true,
	ActionFamilyRead: true,
	ActionEventRead:  true,
	ActionSourceRead:    true,
	ActionAssertionRead: true,
	ActionMediaRead:     true,
	ActionPlaceRead:     true,
}

// editorActions — изменения доменных данных: разрешены tree_admin и editor.
// Состав и параметры дерева (member.*, tree.update, tree.delete) сюда не входят.
var editorActions = map[Action]bool{
	ActionPersonCreate: true,
	ActionPersonUpdate: true,
	ActionPersonDelete: true,
	ActionFamilyCreate: true,
	ActionFamilyUpdate: true,
	ActionFamilyDelete: true,
	ActionEventCreate:  true,
	ActionEventUpdate:  true,
	ActionEventDelete:  true,
	ActionSourceCreate:    true,
	ActionSourceUpdate:    true,
	ActionSourceDelete:    true,
	ActionAssertionCreate: true,
	ActionAssertionUpdate: true,
	ActionAssertionDelete: true,
	ActionMediaCreate:     true,
	ActionMediaUpdate:     true,
	ActionMediaDelete:     true,
	ActionPlaceCreate:     true,
	ActionPlaceUpdate:     true,
	ActionPlaceDelete:     true,
}

// researcherActions — исследования: гипотезы, источники, документы и места.
// Researcher создаёт и правит их, но не удаляет: удаление — у editor и admin.
var researcherActions = map[Action]bool{
	ActionSourceCreate:    true,
	ActionSourceUpdate:    true,
	ActionAssertionCreate: true,
	ActionAssertionUpdate: true,
	ActionMediaCreate:     true,
	ActionMediaUpdate:     true,
	ActionPlaceCreate:     true,
	ActionPlaceUpdate:     true,
}

// Can отвечает, разрешено ли роли действие. tree_admin может всё; editor —
// читать и менять доменные данные; researcher и viewer — только читать.
// Неизвестные роль или действие запрещены по умолчанию.
func Can(role Role, action Action) bool {
	if !role.Valid() {
		return false
	}
	if role == RoleTreeAdmin {
		return knownAction(action)
	}
	if readActions[action] {
		return true
	}
	if role == RoleEditor {
		return editorActions[action]
	}
	if role == RoleResearcher {
		return researcherActions[action]
	}
	return false
}

// knownAction перечисляет все действия матрицы: нужно, чтобы tree_admin не
// получал разрешение на действие, которого нет в модели.
func knownAction(action Action) bool {
	if readActions[action] || editorActions[action] || researcherActions[action] {
		return true
	}
	switch action {
	case ActionTreeUpdate, ActionTreeDelete,
		ActionMemberInvite, ActionMemberRoleChange, ActionMemberRemove:
		return true
	}
	return false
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
