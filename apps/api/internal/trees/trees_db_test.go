package trees_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/audit"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbFixture готовит пул и сервис на реальной PostgreSQL. Без DATABASE_URL
// тесты пропускаются: гейт не требует базы, а интеграционная проверка не
// выдаёт себя за выполненную.
type dbFixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	service *trees.Service
	users   []uuid.UUID
	trees   []uuid.UUID
}

func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — интеграционные тесты деревьев пропущены")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("подключиться к базе: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("база из DATABASE_URL недоступна: %v", err)
	}

	f := &dbFixture{t: t, pool: pool, service: trees.NewService(pool)}
	t.Cleanup(f.cleanup)
	return f
}

// cleanup удаляет созданные тестом деревья и пользователей. Порядок важен:
// tree.owner_user_id держит пользователя через ON DELETE RESTRICT.
func (f *dbFixture) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Аудит ссылается на деревья и пользователей: события теста удаляются
	// первыми, иначе внешние ключи обнулят ссылки после DELETE и найти строки
	// будет нечем. Событие удаления дерева хранит его идентификатор в subject_id.
	for _, id := range f.trees {
		_, _ = f.pool.Exec(ctx,
			`DELETE FROM security_audit_event WHERE tree_id = $1 OR subject_id = $1::text`, id)
	}
	for _, id := range f.users {
		_, _ = f.pool.Exec(ctx,
			`DELETE FROM security_audit_event WHERE actor_user_id = $1 OR subject_id = $1::text`, id)
	}

	for _, id := range f.trees {
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree WHERE id = $1`, id)
	}
	for _, id := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree WHERE owner_user_id = $1`, id)
	}
	for _, id := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree_member WHERE user_id = $1`, id)
	}
	for _, id := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM app_user WHERE id = $1`, id)
	}
	f.pool.Close()
}

// user создаёт тестовую учётную запись с уникальным email.
func (f *dbFixture) user() uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO app_user (id, email, display_name) VALUES ($1, $2, $3)`,
		id, "trees-test-"+id.String()+"@example.invalid", "Тест")
	if err != nil {
		f.t.Fatalf("создать пользователя: %v", err)
	}
	f.users = append(f.users, id)
	return id
}

// tree создаёт дерево через сервис и запоминает его для уборки.
func (f *dbFixture) tree(owner uuid.UUID, name string) trees.Tree {
	f.t.Helper()
	tree, err := f.service.Create(f.t.Context(), owner, name)
	if err != nil {
		f.t.Fatalf("создать дерево %q: %v", name, err)
	}
	f.trees = append(f.trees, tree.ID)
	return tree
}

// addMember добавляет участника и падает, если сервис вернул ошибку.
func (f *dbFixture) addMember(treeID, userID uuid.UUID, role authz.Role) {
	f.t.Helper()
	if err := f.service.AddMember(f.t.Context(), treeID, userID, role); err != nil {
		f.t.Fatalf("добавить участника %v с ролью %q: %v", userID, role, err)
	}
}

// requireRole проверяет действующую роль пользователя в дереве.
func (f *dbFixture) requireRole(treeID, userID uuid.UUID, want authz.Role) {
	f.t.Helper()
	role, err := f.service.RoleOf(f.t.Context(), userID, treeID)
	if err != nil {
		f.t.Fatalf("RoleOf(%v, %v): %v", userID, treeID, err)
	}
	if role != want {
		f.t.Fatalf("роль %v в дереве %v: получили %q, хотим %q", userID, treeID, role, want)
	}
}

func assertError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("ошибка = %v, хотим %v", got, want)
	}
}

func treeIDs(list []trees.Tree) map[uuid.UUID]bool {
	ids := make(map[uuid.UUID]bool, len(list))
	for _, tree := range list {
		ids[tree.ID] = true
	}
	return ids
}

func memberRoles(members []trees.Member) map[uuid.UUID]authz.Role {
	roles := make(map[uuid.UUID]authz.Role, len(members))
	for _, member := range members {
		roles[member.UserID] = member.Role
	}
	return roles
}

func TestServiceCreateAndAccessIntegration(t *testing.T) {
	f := newDBFixture(t)
	alice := f.user()
	bob := f.user()
	stranger := f.user()

	aliceTree := f.tree(alice, "  Романовы  ")
	if aliceTree.Name != "Романовы" {
		t.Errorf("имя создателя дерева: получили %q, хотим %q", aliceTree.Name, "Романовы")
	}
	if aliceTree.OwnerUserID != alice {
		t.Errorf("владелец: получили %v, хотим %v", aliceTree.OwnerUserID, alice)
	}
	if aliceTree.Visibility != "private" {
		t.Errorf("видимость: получили %q, хотим private", aliceTree.Visibility)
	}

	bobTree := f.tree(bob, "Смирновы")
	f.addMember(bobTree.ID, alice, authz.RoleViewer)

	// Членство проверяется по роли, владение — по owner_user_id.
	f.requireRole(aliceTree.ID, alice, authz.RoleTreeAdmin)
	f.requireRole(bobTree.ID, alice, authz.RoleViewer)

	tree, role, err := f.service.Get(f.t.Context(), alice, bobTree.ID)
	if err != nil {
		t.Fatalf("Get чужого доступного дерева: %v", err)
	}
	if tree.ID != bobTree.ID || role != authz.RoleViewer {
		t.Errorf("Get: получили tree=%v role=%q", tree.ID, role)
	}

	// Посторонний не отличает чужое дерево от несуществующего.
	_, _, err = f.service.Get(f.t.Context(), alice, uuid.New())
	assertError(t, err, trees.ErrNotFound)
	_, _, err = f.service.Get(f.t.Context(), stranger, aliceTree.ID)
	assertError(t, err, trees.ErrNotFound)
	_, err = f.service.RoleOf(f.t.Context(), stranger, aliceTree.ID)
	assertError(t, err, trees.ErrNotFound)

	list, err := f.service.ListForUser(f.t.Context(), alice)
	if err != nil {
		t.Fatalf("ListForUser(alice): %v", err)
	}
	ids := treeIDs(list)
	if len(ids) != 2 || !ids[aliceTree.ID] || !ids[bobTree.ID] {
		t.Errorf("деревья alice: получили %v, хотим оба дерева", ids)
	}

	list, err = f.service.ListForUser(f.t.Context(), bob)
	if err != nil {
		t.Fatalf("ListForUser(bob): %v", err)
	}
	ids = treeIDs(list)
	if len(ids) != 1 || !ids[bobTree.ID] {
		t.Errorf("деревья bob: получили %v, хотим только своё", ids)
	}

	list, err = f.service.ListForUser(f.t.Context(), stranger)
	if err != nil {
		t.Fatalf("ListForUser(stranger): %v", err)
	}
	if list == nil {
		t.Error("ListForUser должен возвращать пустой срез, а не nil")
	}
	if len(list) != 0 {
		t.Errorf("деревья постороннего: получили %d, хотим 0", len(list))
	}

	members, err := f.service.Members(f.t.Context(), alice, aliceTree.ID)
	if err != nil {
		t.Fatalf("Members: %v", err)
	}
	roles := memberRoles(members)
	if len(roles) != 1 || roles[alice] != authz.RoleTreeAdmin {
		t.Errorf("участники нового дерева: получили %v, хотим владельца tree_admin", roles)
	}
}

func TestServiceRenameIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	admin := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Старое имя")
	f.addMember(tree.ID, admin, authz.RoleTreeAdmin)
	f.addMember(tree.ID, editor, authz.RoleEditor)
	f.addMember(tree.ID, viewer, authz.RoleViewer)

	renamed, err := f.service.Rename(f.t.Context(), owner, tree.ID, "  Новое имя  ")
	if err != nil {
		t.Fatalf("Rename владельцем: %v", err)
	}
	if renamed.Name != "Новое имя" {
		t.Errorf("имя: получили %q, хотим %q", renamed.Name, "Новое имя")
	}

	renamed, err = f.service.Rename(f.t.Context(), admin, tree.ID, "Имя администратора")
	if err != nil {
		t.Fatalf("Rename администратором: %v", err)
	}
	if renamed.Name != "Имя администратора" {
		t.Errorf("имя после администратора: получили %q", renamed.Name)
	}

	_, err = f.service.Rename(f.t.Context(), editor, tree.ID, "Чужое имя")
	assertError(t, err, trees.ErrForbidden)
	_, err = f.service.Rename(f.t.Context(), viewer, tree.ID, "Чужое имя")
	assertError(t, err, trees.ErrForbidden)
	_, err = f.service.Rename(f.t.Context(), stranger, tree.ID, "Чужое имя")
	assertError(t, err, trees.ErrNotFound)
	_, err = f.service.Rename(f.t.Context(), owner, uuid.New(), "Нет дерева")
	assertError(t, err, trees.ErrNotFound)
	_, err = f.service.Rename(f.t.Context(), owner, tree.ID, "   ")
	assertError(t, err, trees.ErrValidation)

	current, _, err := f.service.Get(f.t.Context(), owner, tree.ID)
	if err != nil {
		t.Fatalf("Get после Rename: %v", err)
	}
	if current.Name != "Имя администратора" {
		t.Errorf("имя в базе: получили %q, хотим %q", current.Name, "Имя администратора")
	}
}

func TestServiceDeleteIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	admin := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, admin, authz.RoleTreeAdmin)

	err := f.service.Delete(f.t.Context(), admin, tree.ID)
	assertError(t, err, trees.ErrForbidden)
	err = f.service.Delete(f.t.Context(), stranger, tree.ID)
	assertError(t, err, trees.ErrNotFound)
	err = f.service.Delete(f.t.Context(), owner, uuid.New())
	assertError(t, err, trees.ErrNotFound)

	if err := f.service.Delete(f.t.Context(), owner, tree.ID); err != nil {
		t.Fatalf("Delete владельцем: %v", err)
	}
	err = f.service.Delete(f.t.Context(), owner, tree.ID)
	assertError(t, err, trees.ErrNotFound)

	_, _, err = f.service.Get(f.t.Context(), owner, tree.ID)
	assertError(t, err, trees.ErrNotFound)
	_, err = f.service.Members(f.t.Context(), owner, tree.ID)
	assertError(t, err, trees.ErrNotFound)

	list, err := f.service.ListForUser(f.t.Context(), owner)
	if err != nil {
		t.Fatalf("ListForUser после Delete: %v", err)
	}
	if treeIDs(list)[tree.ID] {
		t.Error("удалённое дерево осталось в списке")
	}

	var members int
	err = f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM tree_member WHERE tree_id = $1`, tree.ID).Scan(&members)
	if err != nil {
		t.Fatalf("посчитать участников удалённого дерева: %v", err)
	}
	if members != 0 {
		t.Errorf("участники удалённого дерева: получили %d, хотим 0", members)
	}
}

func TestServiceMembersIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, viewer, authz.RoleViewer)

	members, err := f.service.Members(f.t.Context(), owner, tree.ID)
	if err != nil {
		t.Fatalf("Members владельцем: %v", err)
	}
	roles := memberRoles(members)
	if len(roles) != 2 {
		t.Fatalf("участников: получили %d, хотим 2: %v", len(roles), roles)
	}
	if roles[owner] != authz.RoleTreeAdmin || roles[viewer] != authz.RoleViewer {
		t.Errorf("роли участников: получили %v", roles)
	}

	// viewer может читать список участников: member.list разрешён всем ролям.
	members, err = f.service.Members(f.t.Context(), viewer, tree.ID)
	if err != nil {
		t.Fatalf("Members viewer: %v", err)
	}
	if len(members) != 2 {
		t.Errorf("участников для viewer: получили %d, хотим 2", len(members))
	}

	_, err = f.service.Members(f.t.Context(), stranger, tree.ID)
	assertError(t, err, trees.ErrNotFound)
	_, err = f.service.Members(f.t.Context(), owner, uuid.New())
	assertError(t, err, trees.ErrNotFound)

	_, err = f.service.RoleOf(f.t.Context(), stranger, tree.ID)
	assertError(t, err, trees.ErrNotFound)
}

func TestServiceSetRoleIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	admin1 := f.user()
	admin2 := f.user()
	candidate := f.user()
	editor := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, admin1, authz.RoleTreeAdmin)
	f.addMember(tree.ID, admin2, authz.RoleTreeAdmin)
	f.addMember(tree.ID, candidate, authz.RoleViewer)
	f.addMember(tree.ID, editor, authz.RoleEditor)

	ctx := f.t.Context()

	// Владелец и два администратора — лимит 3 уже занят.
	err := f.service.SetRole(ctx, owner, tree.ID, candidate, authz.RoleTreeAdmin)
	assertError(t, err, trees.ErrTooManyAdmins)

	// editor не может менять роли, viewer тем более.
	err = f.service.SetRole(ctx, editor, tree.ID, candidate, authz.RoleResearcher)
	assertError(t, err, trees.ErrForbidden)
	err = f.service.SetRole(ctx, candidate, tree.ID, editor, authz.RoleViewer)
	assertError(t, err, trees.ErrForbidden)

	err = f.service.SetRole(ctx, stranger, tree.ID, editor, authz.RoleViewer)
	assertError(t, err, trees.ErrNotFound)
	err = f.service.SetRole(ctx, owner, uuid.New(), editor, authz.RoleViewer)
	assertError(t, err, trees.ErrNotFound)
	err = f.service.SetRole(ctx, owner, tree.ID, uuid.New(), authz.RoleViewer)
	assertError(t, err, trees.ErrNotFound)

	// Владельца нельзя понизить.
	err = f.service.SetRole(ctx, owner, tree.ID, owner, authz.RoleViewer)
	assertError(t, err, trees.ErrOwnerProtected)
	err = f.service.SetRole(ctx, admin1, tree.ID, owner, authz.RoleViewer)
	assertError(t, err, trees.ErrOwnerProtected)

	// Неизвестная роль отсекается до базы.
	err = f.service.SetRole(ctx, owner, tree.ID, candidate, authz.Role("owner"))
	assertError(t, err, trees.ErrValidation)

	// Освобождаем место и повышаем кандидата.
	if err := f.service.SetRole(ctx, owner, tree.ID, admin1, authz.RoleViewer); err != nil {
		t.Fatalf("понизить admin1: %v", err)
	}
	f.requireRole(tree.ID, admin1, authz.RoleViewer)

	if err := f.service.SetRole(ctx, owner, tree.ID, candidate, authz.RoleTreeAdmin); err != nil {
		t.Fatalf("повысить candidate: %v", err)
	}
	f.requireRole(tree.ID, candidate, authz.RoleTreeAdmin)

	// Мест снова нет.
	err = f.service.SetRole(ctx, owner, tree.ID, admin1, authz.RoleTreeAdmin)
	assertError(t, err, trees.ErrTooManyAdmins)

	// Администратор может менять роли других участников.
	if err := f.service.SetRole(ctx, admin2, tree.ID, candidate, authz.RoleResearcher); err != nil {
		t.Fatalf("admin2 меняет роль candidate: %v", err)
	}
	f.requireRole(tree.ID, candidate, authz.RoleResearcher)
}

func TestServiceRemoveMemberIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	admin := f.user()
	editor := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, admin, authz.RoleTreeAdmin)
	f.addMember(tree.ID, editor, authz.RoleEditor)

	ctx := f.t.Context()

	err := f.service.RemoveMember(ctx, editor, tree.ID, admin)
	assertError(t, err, trees.ErrForbidden)
	err = f.service.RemoveMember(ctx, stranger, tree.ID, editor)
	assertError(t, err, trees.ErrNotFound)
	err = f.service.RemoveMember(ctx, owner, uuid.New(), editor)
	assertError(t, err, trees.ErrNotFound)

	// Владельца нельзя удалить ни владельцу, ни администратору.
	err = f.service.RemoveMember(ctx, owner, tree.ID, owner)
	assertError(t, err, trees.ErrOwnerProtected)
	err = f.service.RemoveMember(ctx, admin, tree.ID, owner)
	assertError(t, err, trees.ErrOwnerProtected)

	if err := f.service.RemoveMember(ctx, admin, tree.ID, editor); err != nil {
		t.Fatalf("удалить editor: %v", err)
	}
	_, err = f.service.RoleOf(ctx, editor, tree.ID)
	assertError(t, err, trees.ErrNotFound)

	err = f.service.RemoveMember(ctx, admin, tree.ID, editor)
	assertError(t, err, trees.ErrNotFound)

	if err := f.service.RemoveMember(ctx, owner, tree.ID, admin); err != nil {
		t.Fatalf("удалить admin: %v", err)
	}
	_, err = f.service.RoleOf(ctx, admin, tree.ID)
	assertError(t, err, trees.ErrNotFound)
}

func TestServiceAddMemberIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	admin1 := f.user()
	admin2 := f.user()
	candidate := f.user()
	existing := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, admin1, authz.RoleTreeAdmin)
	f.addMember(tree.ID, admin2, authz.RoleTreeAdmin)
	f.addMember(tree.ID, existing, authz.RoleEditor)

	ctx := f.t.Context()

	// Лимит 3 с учётом владельца: повышение нового участника невозможно.
	err := f.service.AddMember(ctx, tree.ID, candidate, authz.RoleTreeAdmin)
	assertError(t, err, trees.ErrTooManyAdmins)

	// viewer добавляется, повторное добавление не меняет роль.
	if err := f.service.AddMember(ctx, tree.ID, candidate, authz.RoleViewer); err != nil {
		t.Fatalf("добавить candidate viewer: %v", err)
	}
	f.requireRole(tree.ID, candidate, authz.RoleViewer)
	if err := f.service.AddMember(ctx, tree.ID, candidate, authz.RoleTreeAdmin); err != nil {
		t.Fatalf("повторное добавление участника: %v", err)
	}
	f.requireRole(tree.ID, candidate, authz.RoleViewer)

	// Повторное добавление существующего администратора не упирается в лимит.
	if err := f.service.AddMember(ctx, tree.ID, admin1, authz.RoleTreeAdmin); err != nil {
		t.Fatalf("повторное добавление администратора: %v", err)
	}

	err = f.service.AddMember(ctx, uuid.New(), existing, authz.RoleViewer)
	assertError(t, err, trees.ErrNotFound)
	err = f.service.AddMember(ctx, tree.ID, candidate, authz.Role("owner"))
	assertError(t, err, trees.ErrValidation)
}

// TestServiceAdminLimitConcurrentIntegration проверяет, что лимит держится при
// одновременном повышении: блокировка строки дерева пропускает только одного.
func TestServiceAdminLimitConcurrentIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	admin := f.user()
	candidateA := f.user()
	candidateB := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, admin, authz.RoleTreeAdmin) // владелец + 1 = 2
	f.addMember(tree.ID, candidateA, authz.RoleViewer)
	f.addMember(tree.ID, candidateB, authz.RoleViewer)

	ctx := f.t.Context()
	results := make([]error, 2)
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		results[0] = f.service.SetRole(ctx, owner, tree.ID, candidateA, authz.RoleTreeAdmin)
	}()
	go func() {
		defer wg.Done()
		results[1] = f.service.SetRole(ctx, owner, tree.ID, candidateB, authz.RoleTreeAdmin)
	}()
	wg.Wait()

	succeeded, limited := 0, 0
	for _, err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, trees.ErrTooManyAdmins):
			limited++
		default:
			t.Fatalf("неожиданная ошибка параллельного повышения: %v", err)
		}
	}
	if succeeded != 1 || limited != 1 {
		t.Fatalf("параллельное повышение: успехов %d, отказов по лимиту %d; хотим 1 и 1", succeeded, limited)
	}

	members, err := f.service.Members(f.t.Context(), owner, tree.ID)
	if err != nil {
		t.Fatalf("Members после параллельного повышения: %v", err)
	}
	admins := 0
	for _, role := range memberRoles(members) {
		if role == authz.RoleTreeAdmin {
			admins++
		}
	}
	if admins != trees.MaxTreeAdmins {
		t.Errorf("администраторов: получили %d, хотим %d", admins, trees.MaxTreeAdmins)
	}
}

// auditRow — строка журнала в виде, удобном для сравнения: отсутствующие
// идентификаторы приходят пустой строкой, metadata — разобранным JSON.
type auditRow struct {
	TreeID      string
	ActorID     string
	Action      string
	SubjectType string
	SubjectID   string
	Metadata    map[string]any
}

// auditRows читает события двух пользователей теста в порядке записи.
func auditRows(t *testing.T, f *dbFixture, first, second uuid.UUID) []auditRow {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	rows, err := f.pool.Query(ctx, `
SELECT coalesce(tree_id::text, ''), coalesce(actor_user_id::text, ''),
       action, subject_type, subject_id, metadata
FROM security_audit_event
WHERE actor_user_id = $1 OR actor_user_id = $2
ORDER BY id`, first, second)
	if err != nil {
		t.Fatalf("прочитать журнал аудита: %v", err)
	}
	defer rows.Close()

	var events []auditRow
	for rows.Next() {
		var (
			event    auditRow
			metadata []byte
		)
		if err := rows.Scan(&event.TreeID, &event.ActorID, &event.Action,
			&event.SubjectType, &event.SubjectID, &metadata); err != nil {
			t.Fatalf("прочитать событие аудита: %v", err)
		}
		if err := json.Unmarshal(metadata, &event.Metadata); err != nil {
			t.Fatalf("metadata события не JSON: %v", err)
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("прочитать журнал аудита: %v", err)
	}
	return events
}

// TestServiceAuditIntegration проверяет, что успешные операции попадают в
// security_audit_event с деревом, актором и объектом, а отказы — нет.
func TestServiceAuditIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	member := f.user()
	f.service.SetAudit(audit.New(f.pool))

	ctx := f.t.Context()
	tree := f.tree(owner, "Романовы")

	if _, err := f.service.Rename(ctx, owner, tree.ID, "Романовы (новая)"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	f.addMember(tree.ID, member, authz.RoleViewer)
	if err := f.service.SetRole(ctx, owner, tree.ID, member, authz.RoleEditor); err != nil {
		t.Fatalf("SetRole: %v", err)
	}
	if err := f.service.RemoveMember(ctx, owner, tree.ID, member); err != nil {
		t.Fatalf("RemoveMember: %v", err)
	}
	if err := f.service.Delete(ctx, owner, tree.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	events := auditRows(t, f, owner, member)
	want := []struct {
		action      string
		actor       uuid.UUID
		subjectType string
		subjectID   uuid.UUID
		treeID      string
		role        string
	}{
		{"tree.create", owner, "tree", tree.ID, tree.ID.String(), ""},
		{"tree.rename", owner, "tree", tree.ID, tree.ID.String(), ""},
		{"member.add", member, "member", member, tree.ID.String(), "viewer"},
		{"member.role_change", owner, "member", member, tree.ID.String(), "editor"},
		{"member.remove", owner, "member", member, tree.ID.String(), ""},
		// Событие удаления пишется после DELETE: tree_id пуст, дерево — в subject_id.
		{"tree.delete", owner, "tree", tree.ID, "", ""},
	}
	if len(events) != len(want) {
		t.Fatalf("событий аудита: получили %d, хотим %d: %+v", len(events), len(want), events)
	}
	for i, w := range want {
		got := events[i]
		if got.Action != w.action {
			t.Errorf("событие %d: action = %q, хотим %q", i, got.Action, w.action)
		}
		if got.ActorID != w.actor.String() {
			t.Errorf("событие %d (%s): actor = %q, хотим %q", i, got.Action, got.ActorID, w.actor)
		}
		if got.SubjectType != w.subjectType || got.SubjectID != w.subjectID.String() {
			t.Errorf("событие %d (%s): subject = %q/%q, хотим %q/%q",
				i, got.Action, got.SubjectType, got.SubjectID, w.subjectType, w.subjectID)
		}
		if got.TreeID != w.treeID {
			t.Errorf("событие %d (%s): tree_id = %q, хотим %q", i, got.Action, got.TreeID, w.treeID)
		}
		if w.role == "" {
			continue
		}
		if role, _ := got.Metadata["role"].(string); role != w.role {
			t.Errorf("событие %d (%s): metadata role = %q, хотим %q", i, got.Action, role, w.role)
		}
	}
}

// failingExecer изображает недоступный журнал аудита.
type failingExecer struct{}

func (failingExecer) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("журнал аудита недоступен")
}

// TestServiceAuditFailureDoesNotBreakOperation: сбой записи журнала не отменяет
// уже выполненную операцию — дерево создаётся, несмотря на ошибку аудита.
func TestServiceAuditFailureDoesNotBreakOperation(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	f.service.SetAudit(audit.New(failingExecer{}))

	tree, err := f.service.Create(f.t.Context(), owner, "Романовы")
	if err != nil {
		t.Fatalf("Create при недоступном журнале: %v", err)
	}
	f.trees = append(f.trees, tree.ID)

	var count int
	if err := f.pool.QueryRow(f.t.Context(),
		`SELECT count(*) FROM tree WHERE id = $1`, tree.ID).Scan(&count); err != nil {
		t.Fatalf("проверить дерево: %v", err)
	}
	if count != 1 {
		t.Errorf("дерево после сбоя аудита: найдено %d, хотим 1", count)
	}
}
