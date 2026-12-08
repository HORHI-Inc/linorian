// Package trees — деревья LINORIAN и участие в них: создание, переименование,
// удаление, роли участников и лимит администраторов. Каждый метод проверяет
// участие пользователя в дереве; чужое дерево неотличимо от несуществующего.
//
// Пакет работает со схемой миграций 00003 и 00005: роли tree_admin, editor,
// researcher, viewer, владелец дополнительно хранится в tree.owner_user_id.
package trees

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/audit"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MaxTreeAdmins — максимум tree_admin на одно дерево, включая владельца.
const MaxTreeAdmins = 3

// maxTreeNameLength — ограничение имени дерева в символах (совпадает с OpenAPI).
const maxTreeNameLength = 160

// Ошибки доменного слоя. HTTP-слой переводит их в статусы, не раскрывая
// существование чужих деревьев.
var (
	// ErrNotFound — дерево или участник не найдены либо недоступны пользователю.
	ErrNotFound = errors.New("trees: не найдено")
	// ErrForbidden — пользователь видит дерево, но действие ему не разрешено.
	ErrForbidden = errors.New("trees: действие запрещено")
	// ErrTooManyAdmins — в дереве уже MaxTreeAdmins администраторов.
	ErrTooManyAdmins = errors.New("trees: слишком много администраторов")
	// ErrValidation — некорректные входные данные.
	ErrValidation = errors.New("trees: некорректные данные")
	// ErrOwnerProtected — владельца нельзя исключить или понизить.
	ErrOwnerProtected = errors.New("trees: владелец защищён")
)

// Tree — дерево в границах доступа пользователя.
type Tree struct {
	ID          uuid.UUID
	Name        string
	OwnerUserID uuid.UUID
	Visibility  string
}

// Member — участие пользователя в дереве с ролью.
type Member struct {
	TreeID uuid.UUID
	UserID uuid.UUID
	Role   authz.Role
}

// Service — доменные операции над деревьями и участниками.
type Service struct {
	pool  *pgxpool.Pool
	audit *audit.Logger
}

// NewService создаёт сервис деревьев поверх пула PostgreSQL.
func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

// SetAudit подключает журнал аудита. nil означает «журнала нет»: сервис
// работает как раньше и ничего не пишет. Метод вызывается один раз при сборке
// (internal/api) до начала обслуживания запросов; менять логгер на лету нельзя.
func (s *Service) SetAudit(l *audit.Logger) {
	s.audit = l
}

// Create создаёт дерево и делает создателя его владельцем и tree_admin.
// Обе записи (tree и tree_member) меняются в одной транзакции.
func (s *Service) Create(ctx context.Context, userID uuid.UUID, name string) (Tree, error) {
	name, err := validateName(name)
	if err != nil {
		return Tree{}, err
	}
	if err := validateID("пользователя", userID); err != nil {
		return Tree{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Tree{}, fmt.Errorf("trees: начать транзакцию создания: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var tree Tree
	err = tx.QueryRow(ctx, `
INSERT INTO tree (name, owner_user_id)
VALUES ($1, $2)
RETURNING id, name, owner_user_id, visibility`, name, userID).
		Scan(&tree.ID, &tree.Name, &tree.OwnerUserID, &tree.Visibility)
	if err != nil {
		return Tree{}, fmt.Errorf("trees: создать дерево: %w", err)
	}

	_, err = tx.Exec(ctx, `
INSERT INTO tree_member (tree_id, user_id, role)
VALUES ($1, $2, $3)`, tree.ID, userID, authz.RoleTreeAdmin)
	if err != nil {
		return Tree{}, fmt.Errorf("trees: добавить владельца в участники: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return Tree{}, fmt.Errorf("trees: зафиксировать создание дерева: %w", err)
	}

	s.recordAudit(ctx, audit.Event{
		TreeID:      idPtr(tree.ID),
		ActorID:     idPtr(userID),
		Action:      "tree.create",
		SubjectType: "tree",
		SubjectID:   tree.ID.String(),
	})
	return tree, nil
}

// ListForUser возвращает деревья, где пользователь владелец или участник.
func (s *Service) ListForUser(ctx context.Context, userID uuid.UUID) ([]Tree, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
SELECT t.id, t.name, t.owner_user_id, t.visibility
FROM tree t
LEFT JOIN tree_member tm ON tm.tree_id = t.id AND tm.user_id = $1
WHERE t.owner_user_id = $1 OR tm.user_id IS NOT NULL
ORDER BY t.created_at DESC, t.id`, userID)
	if err != nil {
		return nil, fmt.Errorf("trees: список деревьев: %w", err)
	}
	defer rows.Close()

	trees := make([]Tree, 0)
	for rows.Next() {
		var tree Tree
		if err := rows.Scan(&tree.ID, &tree.Name, &tree.OwnerUserID, &tree.Visibility); err != nil {
			return nil, fmt.Errorf("trees: прочитать дерево: %w", err)
		}
		trees = append(trees, tree)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("trees: список деревьев: %w", err)
	}
	return trees, nil
}

// Get возвращает дерево и роль пользователя в нём. Для чужого дерева —
// ErrNotFound, а не ErrForbidden: существование дерева не раскрывается.
func (s *Service) Get(ctx context.Context, userID, treeID uuid.UUID) (Tree, authz.Role, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Tree{}, "", err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Tree{}, "", err
	}
	return s.access(ctx, s.pool, treeID, userID)
}

// RoleOf возвращает роль пользователя в дереве; для чужого дерева — ErrNotFound.
func (s *Service) RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error) {
	if err := validateID("пользователя", userID); err != nil {
		return "", err
	}
	if err := validateID("дерева", treeID); err != nil {
		return "", err
	}
	_, role, err := s.access(ctx, s.pool, treeID, userID)
	if err != nil {
		return "", err
	}
	return role, nil
}

// Rename меняет имя дерева. Требуется право tree.update (tree_admin).
func (s *Service) Rename(ctx context.Context, userID, treeID uuid.UUID, name string) (Tree, error) {
	name, err := validateName(name)
	if err != nil {
		return Tree{}, err
	}
	if err := validateID("пользователя", userID); err != nil {
		return Tree{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Tree{}, err
	}

	_, role, err := s.Get(ctx, userID, treeID)
	if err != nil {
		return Tree{}, err
	}
	if !authz.Can(role, authz.ActionTreeUpdate) {
		return Tree{}, ErrForbidden
	}

	var tree Tree
	err = s.pool.QueryRow(ctx, `
UPDATE tree
SET name = $2
WHERE id = $1
RETURNING id, name, owner_user_id, visibility`, treeID, name).
		Scan(&tree.ID, &tree.Name, &tree.OwnerUserID, &tree.Visibility)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tree{}, ErrNotFound
	}
	if err != nil {
		return Tree{}, fmt.Errorf("trees: переименовать дерево: %w", err)
	}

	s.recordAudit(ctx, audit.Event{
		TreeID:      idPtr(tree.ID),
		ActorID:     idPtr(userID),
		Action:      "tree.rename",
		SubjectType: "tree",
		SubjectID:   tree.ID.String(),
	})
	return tree, nil
}

// Delete удаляет дерево. Удалять может только владелец; участник с ролью
// tree_admin получает ErrForbidden, посторонний — ErrNotFound.
func (s *Service) Delete(ctx context.Context, userID, treeID uuid.UUID) error {
	if err := validateID("пользователя", userID); err != nil {
		return err
	}
	if err := validateID("дерева", treeID); err != nil {
		return err
	}

	tree, _, err := s.Get(ctx, userID, treeID)
	if err != nil {
		return err
	}
	if tree.OwnerUserID != userID {
		return ErrForbidden
	}

	tag, err := s.pool.Exec(ctx, `DELETE FROM tree WHERE id = $1`, treeID)
	if err != nil {
		return fmt.Errorf("trees: удалить дерево: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	// Событие пишется после удаления, поэтому tree_id не заполняем: строка
	// дерева уже удалена, и внешний ключ security_audit_event отклонил бы
	// ссылку. Идентификатор дерева сохраняется в subject_id — по нему журнал
	// находит и удалённые деревья.
	s.recordAudit(ctx, audit.Event{
		ActorID:     idPtr(userID),
		Action:      "tree.delete",
		SubjectType: "tree",
		SubjectID:   treeID.String(),
	})
	return nil
}

// Members возвращает участников дерева. Доступно всем ролям участия.
func (s *Service) Members(ctx context.Context, userID, treeID uuid.UUID) ([]Member, error) {
	role, err := s.RoleOf(ctx, userID, treeID)
	if err != nil {
		return nil, err
	}
	if !authz.Can(role, authz.ActionMemberList) {
		return nil, ErrForbidden
	}

	rows, err := s.pool.Query(ctx, `
SELECT tree_id, user_id, role
FROM tree_member
WHERE tree_id = $1
ORDER BY created_at, user_id`, treeID)
	if err != nil {
		return nil, fmt.Errorf("trees: список участников: %w", err)
	}
	defer rows.Close()

	members := make([]Member, 0)
	for rows.Next() {
		var (
			member  Member
			roleRaw string
		)
		if err := rows.Scan(&member.TreeID, &member.UserID, &roleRaw); err != nil {
			return nil, fmt.Errorf("trees: прочитать участника: %w", err)
		}
		role, ok := authz.ParseRole(roleRaw)
		if !ok {
			return nil, fmt.Errorf("trees: неизвестная роль %q в базе", roleRaw)
		}
		member.Role = role
		members = append(members, member)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("trees: список участников: %w", err)
	}
	return members, nil
}

// SetRole меняет роль участника. Требуется member.role_change; владельца
// понизить или повысить нельзя, а tree_admin не может стать больше
// MaxTreeAdmins с учётом владельца.
func (s *Service) SetRole(ctx context.Context, actorID, treeID, targetID uuid.UUID, role authz.Role) error {
	if err := validateRole(role); err != nil {
		return err
	}
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("дерева", treeID); err != nil {
		return err
	}
	if err := validateID("участника", targetID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("trees: начать транзакцию смены роли: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ownerID, err := lockTree(ctx, tx, treeID)
	if err != nil {
		return err
	}
	actorRole, err := memberRole(ctx, tx, treeID, actorID, ownerID)
	if err != nil {
		return err
	}
	if !authz.Can(actorRole, authz.ActionMemberRoleChange) {
		return ErrForbidden
	}
	if targetID == ownerID {
		return ErrOwnerProtected
	}

	var currentRaw string
	err = tx.QueryRow(ctx, `
SELECT role FROM tree_member WHERE tree_id = $1 AND user_id = $2`, treeID, targetID).Scan(&currentRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("trees: роль участника: %w", err)
	}
	currentRole, ok := authz.ParseRole(currentRaw)
	if !ok {
		return fmt.Errorf("trees: неизвестная роль %q в базе", currentRaw)
	}

	if role == authz.RoleTreeAdmin && currentRole != authz.RoleTreeAdmin {
		count, err := adminCount(ctx, tx, treeID, ownerID)
		if err != nil {
			return err
		}
		if count >= MaxTreeAdmins {
			return ErrTooManyAdmins
		}
	}

	tag, err := tx.Exec(ctx, `
UPDATE tree_member SET role = $3 WHERE tree_id = $1 AND user_id = $2`, treeID, targetID, role)
	if err != nil {
		return fmt.Errorf("trees: сменить роль участника: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("trees: зафиксировать смену роли: %w", err)
	}

	s.recordAudit(ctx, audit.Event{
		TreeID:      idPtr(treeID),
		ActorID:     idPtr(actorID),
		Action:      "member.role_change",
		SubjectType: "member",
		SubjectID:   targetID.String(),
		Metadata:    map[string]any{"role": role.String()},
	})
	return nil
}

// RemoveMember удаляет участника из дерева. Владельца удалить нельзя.
// Требуется member.remove (tree_admin); посторонний видит ErrNotFound.
func (s *Service) RemoveMember(ctx context.Context, actorID, treeID, targetID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("дерева", treeID); err != nil {
		return err
	}
	if err := validateID("участника", targetID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("trees: начать транзакцию удаления участника: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ownerID, err := lockTree(ctx, tx, treeID)
	if err != nil {
		return err
	}
	actorRole, err := memberRole(ctx, tx, treeID, actorID, ownerID)
	if err != nil {
		return err
	}
	if !authz.Can(actorRole, authz.ActionMemberRemove) {
		return ErrForbidden
	}
	if targetID == ownerID {
		return ErrOwnerProtected
	}

	tag, err := tx.Exec(ctx, `
DELETE FROM tree_member WHERE tree_id = $1 AND user_id = $2`, treeID, targetID)
	if err != nil {
		return fmt.Errorf("trees: удалить участника: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("trees: зафиксировать удаление участника: %w", err)
	}

	s.recordAudit(ctx, audit.Event{
		TreeID:      idPtr(treeID),
		ActorID:     idPtr(actorID),
		Action:      "member.remove",
		SubjectType: "member",
		SubjectID:   targetID.String(),
	})
	return nil
}

// AddMember добавляет участие в дерево. Вызывается приглашением после его
// принятия; отдельной проверки роли актора нет, лимит администраторов
// проверяется здесь. Повторное добавление уже состоящего участника — no-op.
func (s *Service) AddMember(ctx context.Context, treeID, userID uuid.UUID, role authz.Role) error {
	if err := validateRole(role); err != nil {
		return err
	}
	if err := validateID("дерева", treeID); err != nil {
		return err
	}
	if err := validateID("пользователя", userID); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("trees: начать транзакцию добавления участника: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	ownerID, err := lockTree(ctx, tx, treeID)
	if err != nil {
		return err
	}

	var existing string
	err = tx.QueryRow(ctx, `
SELECT role FROM tree_member WHERE tree_id = $1 AND user_id = $2`, treeID, userID).Scan(&existing)
	switch {
	case err == nil:
		// Уже участник: роль не перезаписываем, приглашение не понижает права.
		return nil
	case !errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("trees: проверить участие: %w", err)
	}

	if role == authz.RoleTreeAdmin {
		count, err := adminCount(ctx, tx, treeID, ownerID)
		if err != nil {
			return err
		}
		if count >= MaxTreeAdmins {
			return ErrTooManyAdmins
		}
	}

	_, err = tx.Exec(ctx, `
INSERT INTO tree_member (tree_id, user_id, role) VALUES ($1, $2, $3)`, treeID, userID, role)
	if err != nil {
		return fmt.Errorf("trees: добавить участника: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("trees: зафиксировать добавление участника: %w", err)
	}

	// Отдельного актора у AddMember нет: в сценарии приглашения действие
	// выполняет сам принимающий, поэтому актором считается добавленный
	// пользователь. Приглашение дополнительно пишет invitation.accept.
	s.recordAudit(ctx, audit.Event{
		TreeID:      idPtr(treeID),
		ActorID:     idPtr(userID),
		Action:      "member.add",
		SubjectType: "member",
		SubjectID:   userID.String(),
		Metadata:    map[string]any{"role": role.String()},
	})
	return nil
}

// recordAudit пишет событие в журнал аудита, если он подключён. Ошибка записи
// не отменяет уже выполненное действие: аудит — след операции, а не её часть.
// Сбой логируется вместе с request ID и дальше работа продолжается.
func (s *Service) recordAudit(ctx context.Context, e audit.Event) {
	if s.audit == nil {
		return
	}
	if err := s.audit.Record(ctx, e); err != nil {
		slog.Default().Error("trees: запись аудита",
			"action", e.Action,
			"subject_id", e.SubjectID,
			"error", err,
			"request_id", httpx.RequestIDFromContext(ctx),
		)
	}
}

// idPtr возвращает указатель на идентификатор для необязательных полей
// audit.Event: так nil означает «поля нет», а значение — заполненное поле.
func idPtr(id uuid.UUID) *uuid.UUID {
	return &id
}

// rowQuerier — общий интерфейс пула и транзакции для читающих запросов.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// access возвращает дерево и действующую роль пользователя. Владелец всегда
// tree_admin, даже если строка участия потеряна. Посторонний получает
// ErrNotFound: запрос не отличает чужое дерево от несуществующего.
func (s *Service) access(ctx context.Context, q rowQuerier, treeID, userID uuid.UUID) (Tree, authz.Role, error) {
	var (
		tree    Tree
		roleRaw string
	)
	err := q.QueryRow(ctx, `
SELECT t.id, t.name, t.owner_user_id, t.visibility,
       CASE WHEN t.owner_user_id = $2 THEN 'tree_admin' ELSE tm.role END
FROM tree t
LEFT JOIN tree_member tm ON tm.tree_id = t.id AND tm.user_id = $2
WHERE t.id = $1 AND (t.owner_user_id = $2 OR tm.user_id IS NOT NULL)`,
		treeID, userID).
		Scan(&tree.ID, &tree.Name, &tree.OwnerUserID, &tree.Visibility, &roleRaw)
	if errors.Is(err, pgx.ErrNoRows) {
		return Tree{}, "", ErrNotFound
	}
	if err != nil {
		return Tree{}, "", fmt.Errorf("trees: доступ к дереву: %w", err)
	}
	role, ok := authz.ParseRole(roleRaw)
	if !ok {
		return Tree{}, "", fmt.Errorf("trees: неизвестная роль %q в базе", roleRaw)
	}
	return tree, role, nil
}

// lockTree блокирует строку дерева на время транзакции и возвращает владельца.
// Блокировка сериализует изменения состава и проверку лимита администраторов.
func lockTree(ctx context.Context, q rowQuerier, treeID uuid.UUID) (uuid.UUID, error) {
	var ownerID uuid.UUID
	err := q.QueryRow(ctx, `
SELECT owner_user_id FROM tree WHERE id = $1 FOR UPDATE`, treeID).Scan(&ownerID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("trees: заблокировать дерево: %w", err)
	}
	return ownerID, nil
}

// memberRole возвращает действующую роль пользователя в дереве; владелец
// трактуется как tree_admin.
func memberRole(ctx context.Context, q rowQuerier, treeID, userID, ownerID uuid.UUID) (authz.Role, error) {
	if userID == ownerID {
		return authz.RoleTreeAdmin, nil
	}
	var raw string
	err := q.QueryRow(ctx, `
SELECT role FROM tree_member WHERE tree_id = $1 AND user_id = $2`, treeID, userID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("trees: роль пользователя в дереве: %w", err)
	}
	role, ok := authz.ParseRole(raw)
	if !ok {
		return "", fmt.Errorf("trees: неизвестная роль %q в базе", raw)
	}
	return role, nil
}

// adminCount считает tree_admin дерева, обязательно включая владельца.
func adminCount(ctx context.Context, q rowQuerier, treeID, ownerID uuid.UUID) (int, error) {
	var count int
	err := q.QueryRow(ctx, `
SELECT count(*) FROM (
    SELECT user_id FROM tree_member WHERE tree_id = $1 AND role = 'tree_admin'
    UNION
    SELECT $2::uuid
) AS admins`, treeID, ownerID).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("trees: посчитать администраторов: %w", err)
	}
	return count, nil
}

// validateName обрезает пробелы и проверяет непустое имя в пределах лимита.
func validateName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", fmt.Errorf("%w: имя дерева не может быть пустым", ErrValidation)
	}
	if utf8.RuneCountInString(name) > maxTreeNameLength {
		return "", fmt.Errorf("%w: имя дерева длиннее %d символов", ErrValidation, maxTreeNameLength)
	}
	return name, nil
}

// validateRole проверяет, что роль входит в известный набор.
func validateRole(role authz.Role) error {
	if !role.Valid() {
		return fmt.Errorf("%w: неизвестная роль %q", ErrValidation, role)
	}
	return nil
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}
