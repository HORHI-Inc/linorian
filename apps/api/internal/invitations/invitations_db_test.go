package invitations_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/invitations"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/audit"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbFixture готовит пул и сервисы на реальной PostgreSQL. Без DATABASE_URL
// тесты пропускаются: гейт не требует базы, а интеграционная проверка не
// выдаёт себя за выполненную.
type dbFixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	trees   *trees.Service
	service *invitations.Service
	users   []uuid.UUID
	treeIDs []uuid.UUID
}

func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — интеграционные тесты приглашений пропущены")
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

	treeService := trees.NewService(pool)
	f := &dbFixture{
		t:       t,
		pool:    pool,
		trees:   treeService,
		service: invitations.NewService(pool, treeService, audit.New(pool)),
	}
	t.Cleanup(f.cleanup)
	return f
}

// cleanup удаляет созданные тестом деревья и пользователей. Сначала события
// аудита, потом деревья (каскадом — приглашения и участие), потом учётные
// записи.
func (f *dbFixture) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for _, id := range f.treeIDs {
		_, _ = f.pool.Exec(ctx, `DELETE FROM security_audit_event WHERE tree_id = $1`, id)
	}
	for _, id := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM security_audit_event WHERE actor_user_id = $1`, id)
	}
	for _, id := range f.treeIDs {
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree WHERE id = $1`, id)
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
		id, "invitations-test-"+id.String()+"@example.invalid", "Тест")
	if err != nil {
		f.t.Fatalf("создать пользователя: %v", err)
	}
	f.users = append(f.users, id)
	return id
}

// email возвращает адрес учётной записи.
func (f *dbFixture) email(userID uuid.UUID) string {
	f.t.Helper()
	var email string
	if err := f.pool.QueryRow(f.t.Context(), `SELECT email FROM app_user WHERE id = $1`, userID).Scan(&email); err != nil {
		f.t.Fatalf("email пользователя %v: %v", userID, err)
	}
	return email
}

// tree создаёт дерево через сервис деревьев и запоминает его для уборки.
func (f *dbFixture) tree(owner uuid.UUID, name string) trees.Tree {
	f.t.Helper()
	tree, err := f.trees.Create(f.t.Context(), owner, name)
	if err != nil {
		f.t.Fatalf("создать дерево %q: %v", name, err)
	}
	f.treeIDs = append(f.treeIDs, tree.ID)
	return tree
}

// addMember добавляет участника и падает, если сервис вернул ошибку.
func (f *dbFixture) addMember(treeID, userID uuid.UUID, role authz.Role) {
	f.t.Helper()
	if err := f.trees.AddMember(f.t.Context(), treeID, userID, role); err != nil {
		f.t.Fatalf("добавить участника %v с ролью %q: %v", userID, role, err)
	}
}

// invite создаёт приглашение и падает при ошибке.
func (f *dbFixture) invite(actorID, treeID uuid.UUID, email string, role authz.Role) (string, invitations.Invitation) {
	f.t.Helper()
	token, invitation, err := f.service.Create(f.t.Context(), actorID, treeID, email, role)
	if err != nil {
		f.t.Fatalf("создать приглашение %q с ролью %q: %v", email, role, err)
	}
	return token, invitation
}

// invitationState читает следы принятия и отзыва прямо из базы.
func (f *dbFixture) invitationState(invID uuid.UUID) (acceptedAt, revokedAt *time.Time, acceptedBy *uuid.UUID) {
	f.t.Helper()
	err := f.pool.QueryRow(f.t.Context(), `
SELECT accepted_at, revoked_at, accepted_by FROM tree_invitation WHERE id = $1`, invID).
		Scan(&acceptedAt, &revokedAt, &acceptedBy)
	if err != nil {
		f.t.Fatalf("состояние приглашения %v: %v", invID, err)
	}
	return acceptedAt, revokedAt, acceptedBy
}

// auditCount считает события аудита действия по дереву.
func (f *dbFixture) auditCount(action string, treeID uuid.UUID) int {
	f.t.Helper()
	var count int
	err := f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM security_audit_event WHERE action = $1 AND tree_id = $2`, action, treeID).Scan(&count)
	if err != nil {
		f.t.Fatalf("посчитать события %q: %v", action, err)
	}
	return count
}

// lastAudit читает последнее событие действия по дереву.
func (f *dbFixture) lastAudit(action string, treeID uuid.UUID) (actorID *uuid.UUID, subjectType, subjectID, metadata string) {
	f.t.Helper()
	err := f.pool.QueryRow(f.t.Context(), `
SELECT actor_user_id, subject_type, subject_id, metadata::text
FROM security_audit_event
WHERE action = $1 AND tree_id = $2
ORDER BY id DESC
LIMIT 1`, action, treeID).Scan(&actorID, &subjectType, &subjectID, &metadata)
	if err != nil {
		f.t.Fatalf("последнее событие %q: %v", action, err)
	}
	return actorID, subjectType, subjectID, metadata
}

func assertError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("ошибка = %v, хотим %v", got, want)
	}
}

func invitationIDs(list []invitations.Invitation) map[uuid.UUID]invitations.Invitation {
	byID := make(map[uuid.UUID]invitations.Invitation, len(list))
	for _, invitation := range list {
		byID[invitation.ID] = invitation
	}
	return byID
}

func TestServiceCreateAndListIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	admin := f.user()
	editor := f.user()
	stranger := f.user()
	ctx := f.t.Context()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, admin, authz.RoleTreeAdmin)
	f.addMember(tree.ID, editor, authz.RoleEditor)

	token, first := f.invite(owner, tree.ID, "  Bob@Example.com  ", authz.RoleEditor)
	if len(token) != 43 {
		t.Errorf("длина токена = %d, хотим 43", len(token))
	}
	if first.TreeID != tree.ID {
		t.Errorf("дерево приглашения: получили %v, хотим %v", first.TreeID, tree.ID)
	}
	if first.Email != "Bob@Example.com" {
		t.Errorf("email приглашения: получили %q, хотим обрезанный Bob@Example.com", first.Email)
	}
	if first.Role != authz.RoleEditor {
		t.Errorf("роль приглашения: получили %q, хотим editor", first.Role)
	}
	if first.AcceptedAt != nil {
		t.Errorf("acceptedAt нового приглашения = %v, хотим nil", first.AcceptedAt)
	}
	if diff := first.ExpiresAt.Sub(first.CreatedAt); diff != invitations.InvitationTTL {
		t.Errorf("срок приглашения = %v, хотим %v", diff, invitations.InvitationTTL)
	}

	// В базе — только хэш токена, открытый токен не хранится.
	var (
		storedHash []byte
		storedRole string
		createdBy  uuid.UUID
		expiresAt  time.Time
	)
	err := f.pool.QueryRow(ctx, `
SELECT token_hash, role, created_by, expires_at FROM tree_invitation WHERE id = $1`, first.ID).
		Scan(&storedHash, &storedRole, &createdBy, &expiresAt)
	if err != nil {
		t.Fatalf("прочитать приглашение из базы: %v", err)
	}
	if !bytes.Equal(storedHash, invitations.HashInvitationToken(token)) {
		t.Error("в базе не SHA-256 выданного токена")
	}
	if len(storedHash) != 32 {
		t.Errorf("длина token_hash = %d, хотим 32", len(storedHash))
	}
	if storedRole != string(authz.RoleEditor) || createdBy != owner {
		t.Errorf("роль и автор в базе: получили %q и %v", storedRole, createdBy)
	}
	if !expiresAt.Equal(first.ExpiresAt) {
		t.Errorf("expires_at в базе = %v, хотим %v", expiresAt, first.ExpiresAt)
	}

	// Пустой email — приглашение по ссылке, он допустим.
	_, empty := f.invite(owner, tree.ID, "   ", authz.RoleViewer)
	if empty.Email != "" {
		t.Errorf("email приглашения по ссылке = %q, хотим пусто", empty.Email)
	}

	// Администратор дерева тоже может приглашать.
	_, byAdmin := f.invite(admin, tree.ID, "carol@example.com", authz.RoleResearcher)

	// editor видит дерево, но приглашать не может; посторонний не отличает
	// чужое дерево от несуществующего.
	_, _, err = f.service.Create(ctx, editor, tree.ID, "", authz.RoleViewer)
	assertError(t, err, invitations.ErrForbidden)
	_, _, err = f.service.Create(ctx, stranger, tree.ID, "", authz.RoleViewer)
	assertError(t, err, invitations.ErrNotFound)
	_, _, err = f.service.Create(ctx, owner, uuid.New(), "", authz.RoleViewer)
	assertError(t, err, invitations.ErrNotFound)

	// Неизвестная роль и кривой email отсекаются валидацией.
	_, _, err = f.service.Create(ctx, owner, tree.ID, "bob@example.com", authz.Role("owner"))
	assertError(t, err, invitations.ErrValidation)
	_, _, err = f.service.Create(ctx, owner, tree.ID, "not-an-email", authz.RoleViewer)
	assertError(t, err, invitations.ErrValidation)

	// Владельца приглашать нельзя: он уже участник.
	ownerEmail := f.email(owner)
	_, _, err = f.service.Create(ctx, owner, tree.ID, strings.ToUpper(ownerEmail), authz.RoleViewer)
	assertError(t, err, invitations.ErrValidation)

	// Список — только для администраторов дерева.
	list, err := f.service.List(ctx, owner, tree.ID)
	if err != nil {
		t.Fatalf("List владельцем: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("приглашений в списке = %d, хотим 3", len(list))
	}
	byID := invitationIDs(list)
	for _, want := range []invitations.Invitation{first, empty, byAdmin} {
		got, ok := byID[want.ID]
		if !ok {
			t.Errorf("в списке нет приглашения %v", want.ID)
			continue
		}
		if got.Email != want.Email || got.Role != want.Role {
			t.Errorf("приглашение %v в списке: получили %+v", want.ID, got)
		}
	}
	_, err = f.service.List(ctx, editor, tree.ID)
	assertError(t, err, invitations.ErrForbidden)
	_, err = f.service.List(ctx, stranger, tree.ID)
	assertError(t, err, invitations.ErrNotFound)
	_, err = f.service.List(ctx, owner, uuid.New())
	assertError(t, err, invitations.ErrNotFound)

	// Аудит создания: по событию на каждое успешное приглашение, без email.
	if count := f.auditCount("invitation.create", tree.ID); count != 3 {
		t.Fatalf("событий invitation.create = %d, хотим 3", count)
	}
	actorID, subjectType, subjectID, metadata := f.lastAudit("invitation.create", tree.ID)
	if actorID == nil || *actorID != admin {
		t.Errorf("актор последнего invitation.create = %v, хотим %v", actorID, admin)
	}
	if subjectType != "invitation" {
		t.Errorf("subject_type = %q, хотим invitation", subjectType)
	}
	if subjectID != byAdmin.ID.String() {
		t.Errorf("subject_id = %q, хотим %v", subjectID, byAdmin.ID)
	}
	if strings.Contains(metadata, "carol@example.com") {
		t.Errorf("email попал в metadata аудита: %s", metadata)
	}
	if !strings.Contains(metadata, "researcher") {
		t.Errorf("в metadata нет роли: %s", metadata)
	}
}

func TestServiceRevokeIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	admin := f.user()
	editor := f.user()
	stranger := f.user()
	ctx := f.t.Context()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, admin, authz.RoleTreeAdmin)
	f.addMember(tree.ID, editor, authz.RoleEditor)

	token, first := f.invite(owner, tree.ID, "bob@example.com", authz.RoleEditor)
	_, second := f.invite(owner, tree.ID, "", authz.RoleViewer)

	// editor и посторонний отзывать не могут.
	assertError(t, f.service.Revoke(ctx, editor, first.ID), invitations.ErrForbidden)
	assertError(t, f.service.Revoke(ctx, stranger, first.ID), invitations.ErrNotFound)
	assertError(t, f.service.Revoke(ctx, owner, uuid.New()), invitations.ErrNotFound)

	// Администратор дерева может отозвать приглашение.
	if err := f.service.Revoke(ctx, admin, first.ID); err != nil {
		t.Fatalf("Revoke администратором: %v", err)
	}
	_, revokedAt, _ := f.invitationState(first.ID)
	if revokedAt == nil {
		t.Error("revoked_at не заполнен после отзыва")
	}

	// Отозванная ссылка не принимается, в списке её нет.
	_, err := f.service.Accept(ctx, f.user(), token)
	assertError(t, err, invitations.ErrInvitationInvalid)
	list, err := f.service.List(ctx, owner, tree.ID)
	if err != nil {
		t.Fatalf("List после отзыва: %v", err)
	}
	if _, ok := invitationIDs(list)[first.ID]; ok {
		t.Error("отозванное приглашение осталось в списке")
	}
	if len(list) != 1 || list[0].ID != second.ID {
		t.Errorf("список после отзыва: получили %v, хотим только второе", invitationIDs(list))
	}

	// Повторный отзыв идемпотентен.
	if err := f.service.Revoke(ctx, owner, first.ID); err != nil {
		t.Errorf("повторный Revoke: %v", err)
	}

	// Аудит: ровно одно событие отзыва.
	if count := f.auditCount("invitation.revoke", tree.ID); count != 1 {
		t.Fatalf("событий invitation.revoke = %d, хотим 1", count)
	}
	actorID, subjectType, subjectID, _ := f.lastAudit("invitation.revoke", tree.ID)
	if actorID == nil || *actorID != admin {
		t.Errorf("актор invitation.revoke = %v, хотим %v", actorID, admin)
	}
	if subjectType != "invitation" || subjectID != first.ID.String() {
		t.Errorf("subject отзыва: получили %q %q", subjectType, subjectID)
	}
}

func TestServiceAcceptIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	alice := f.user()
	ctx := f.t.Context()

	tree := f.tree(owner, "Романовы")
	token, invitation := f.invite(owner, tree.ID, "alice@example.com", authz.RoleEditor)

	acceptedTree, err := f.service.Accept(ctx, alice, token)
	if err != nil {
		t.Fatalf("Accept: %v", err)
	}
	if acceptedTree.ID != tree.ID || acceptedTree.Name != tree.Name {
		t.Errorf("дерево в ответе: получили %+v, хотим %v", acceptedTree, tree.ID)
	}

	role, err := f.trees.RoleOf(ctx, alice, tree.ID)
	if err != nil {
		t.Fatalf("RoleOf после принятия: %v", err)
	}
	if role != authz.RoleEditor {
		t.Errorf("роль принявшего = %q, хотим editor", role)
	}

	acceptedAt, revokedAt, acceptedBy := f.invitationState(invitation.ID)
	if acceptedAt == nil || acceptedBy == nil || *acceptedBy != alice {
		t.Errorf("след принятия: acceptedAt=%v acceptedBy=%v", acceptedAt, acceptedBy)
	}
	if revokedAt != nil {
		t.Errorf("revoked_at после принятия = %v, хотим nil", revokedAt)
	}

	// Принятое приглашение видно в списке с acceptedAt и не отзывается.
	list, err := f.service.List(ctx, owner, tree.ID)
	if err != nil {
		t.Fatalf("List после принятия: %v", err)
	}
	if got, ok := invitationIDs(list)[invitation.ID]; !ok || got.AcceptedAt == nil {
		t.Errorf("принятое приглашение в списке: %+v", got)
	}
	assertError(t, f.service.Revoke(ctx, owner, invitation.ID), invitations.ErrInvitationInvalid)

	// Повторное принятие и неизвестные токены отклоняются.
	_, err = f.service.Accept(ctx, f.user(), token)
	assertError(t, err, invitations.ErrInvitationInvalid)
	_, err = f.service.Accept(ctx, f.user(), "unknown-token")
	assertError(t, err, invitations.ErrInvitationInvalid)
	_, err = f.service.Accept(ctx, f.user(), strings.Repeat("x", 400))
	assertError(t, err, invitations.ErrInvitationInvalid)

	// Аудит принятия.
	if count := f.auditCount("invitation.accept", tree.ID); count != 1 {
		t.Fatalf("событий invitation.accept = %d, хотим 1", count)
	}
	actorID, subjectType, subjectID, metadata := f.lastAudit("invitation.accept", tree.ID)
	if actorID == nil || *actorID != alice {
		t.Errorf("актор invitation.accept = %v, хотим %v", actorID, alice)
	}
	if subjectType != "invitation" || subjectID != invitation.ID.String() {
		t.Errorf("subject принятия: получили %q %q", subjectType, subjectID)
	}
	if !strings.Contains(metadata, "editor") {
		t.Errorf("в metadata принятия нет роли: %s", metadata)
	}
}

func TestServiceAcceptTooManyAdminsIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	admin1 := f.user()
	admin2 := f.user()
	candidate := f.user()
	ctx := f.t.Context()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, admin1, authz.RoleTreeAdmin)
	f.addMember(tree.ID, admin2, authz.RoleTreeAdmin)
	// Владелец и два администратора: лимит trees.MaxTreeAdmins уже занят.

	token, invitation := f.invite(owner, tree.ID, "candidate@example.com", authz.RoleTreeAdmin)

	// Лимит уже занят: ошибка пробрасывается, приглашение не меняется.
	_, err := f.service.Accept(ctx, candidate, token)
	if !errors.Is(err, trees.ErrTooManyAdmins) {
		t.Fatalf("Accept при лимите админов: ошибка = %v, хотим trees.ErrTooManyAdmins", err)
	}
	acceptedAt, _, acceptedBy := f.invitationState(invitation.ID)
	if acceptedAt != nil || acceptedBy != nil {
		t.Errorf("приглашение изменилось при отказе: acceptedAt=%v acceptedBy=%v", acceptedAt, acceptedBy)
	}
	_, err = f.trees.RoleOf(ctx, candidate, tree.ID)
	assertError(t, err, trees.ErrNotFound)
	if count := f.auditCount("invitation.accept", tree.ID); count != 0 {
		t.Errorf("событий invitation.accept после отказа = %d, хотим 0", count)
	}

	// Освобождаем место — тот же токен срабатывает.
	if err := f.trees.SetRole(ctx, owner, tree.ID, admin1, authz.RoleViewer); err != nil {
		t.Fatalf("понизить admin1: %v", err)
	}
	if _, err := f.service.Accept(ctx, candidate, token); err != nil {
		t.Fatalf("Accept после освобождения места: %v", err)
	}
	role, err := f.trees.RoleOf(ctx, candidate, tree.ID)
	if err != nil {
		t.Fatalf("RoleOf candidate: %v", err)
	}
	if role != authz.RoleTreeAdmin {
		t.Errorf("роль candidate = %q, хотим tree_admin", role)
	}
}

func TestServiceAcceptExpiredIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	alice := f.user()
	ctx := f.t.Context()

	tree := f.tree(owner, "Романовы")
	token, invitation := f.invite(owner, tree.ID, "alice@example.com", authz.RoleViewer)

	// Срок истёк: приглашение остаётся, но принять его нельзя.
	_, err := f.pool.Exec(ctx, `
UPDATE tree_invitation SET expires_at = now() - interval '1 second' WHERE id = $1`, invitation.ID)
	if err != nil {
		t.Fatalf("сдвинуть срок приглашения: %v", err)
	}

	_, err = f.service.Accept(ctx, alice, token)
	assertError(t, err, invitations.ErrInvitationExpired)
	acceptedAt, _, _ := f.invitationState(invitation.ID)
	if acceptedAt != nil {
		t.Errorf("истёкшее приглашение отмечено принятым: %v", acceptedAt)
	}
	_, err = f.trees.RoleOf(ctx, alice, tree.ID)
	assertError(t, err, trees.ErrNotFound)
}

func TestServiceAcceptRevokedIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	alice := f.user()
	ctx := f.t.Context()

	tree := f.tree(owner, "Романовы")
	token, invitation := f.invite(owner, tree.ID, "alice@example.com", authz.RoleViewer)
	if err := f.service.Revoke(ctx, owner, invitation.ID); err != nil {
		t.Fatalf("Revoke: %v", err)
	}

	_, err := f.service.Accept(ctx, alice, token)
	assertError(t, err, invitations.ErrInvitationInvalid)
	_, err = f.trees.RoleOf(ctx, alice, tree.ID)
	assertError(t, err, trees.ErrNotFound)
}

func TestServiceAcceptDeletedTreeIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	alice := f.user()
	ctx := f.t.Context()

	tree := f.tree(owner, "Романовы")
	token, _ := f.invite(owner, tree.ID, "alice@example.com", authz.RoleViewer)
	if err := f.trees.Delete(ctx, owner, tree.ID); err != nil {
		t.Fatalf("Delete дерева: %v", err)
	}

	// Приглашение удалено каскадом: ссылка недействительна.
	_, err := f.service.Accept(ctx, alice, token)
	assertError(t, err, invitations.ErrInvitationInvalid)
}

func TestServiceAcceptConcurrentIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	alice := f.user()
	bob := f.user()
	ctx := f.t.Context()

	tree := f.tree(owner, "Романовы")
	token, invitation := f.invite(owner, tree.ID, "", authz.RoleViewer)

	// Один токен, два одновременных принятия: FOR UPDATE пропускает только
	// первого, второй видит заполненный accepted_at.
	results := make([]error, 2)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for i, userID := range []uuid.UUID{alice, bob} {
		wg.Add(1)
		go func(i int, userID uuid.UUID) {
			defer wg.Done()
			<-start
			_, results[i] = f.service.Accept(ctx, userID, token)
		}(i, userID)
	}
	close(start)
	wg.Wait()

	succeeded := 0
	for _, err := range results {
		switch {
		case err == nil:
			succeeded++
		case errors.Is(err, invitations.ErrInvitationInvalid):
		default:
			t.Fatalf("неожиданная ошибка одновременного принятия: %v", err)
		}
	}
	if succeeded != 1 {
		t.Fatalf("успешных принятий = %d, хотим ровно 1", succeeded)
	}

	acceptedAt, _, acceptedBy := f.invitationState(invitation.ID)
	if acceptedAt == nil || acceptedBy == nil {
		t.Fatalf("след принятия: acceptedAt=%v acceptedBy=%v", acceptedAt, acceptedBy)
	}
	if *acceptedBy != alice && *acceptedBy != bob {
		t.Errorf("принятие записано на постороннего: %v", *acceptedBy)
	}
	if count := f.auditCount("invitation.accept", tree.ID); count != 1 {
		t.Errorf("событий invitation.accept = %d, хотим 1", count)
	}
}

func TestServiceWithoutAuditIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	alice := f.user()
	ctx := f.t.Context()

	// Сервис без журнала: операции выполняются, события не пишутся.
	service := invitations.NewService(f.pool, f.trees, nil)
	tree := f.tree(owner, "Романовы")
	token, invitation, err := service.Create(ctx, owner, tree.ID, "alice@example.com", authz.RoleViewer)
	if err != nil {
		t.Fatalf("Create без аудита: %v", err)
	}
	if _, err := service.Accept(ctx, alice, token); err != nil {
		t.Fatalf("Accept без аудита: %v", err)
	}
	if count := f.auditCount("invitation.create", tree.ID); count != 0 {
		t.Errorf("событий invitation.create без аудита = %d, хотим 0", count)
	}
	if count := f.auditCount("invitation.accept", tree.ID); count != 0 {
		t.Errorf("событий invitation.accept без аудита = %d, хотим 0", count)
	}
	acceptedAt, _, acceptedBy := f.invitationState(invitation.ID)
	if acceptedAt == nil || acceptedBy == nil || *acceptedBy != alice {
		t.Errorf("след принятия без аудита: acceptedAt=%v acceptedBy=%v", acceptedAt, acceptedBy)
	}
}
