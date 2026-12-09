package assertion_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/assertion"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbFixture готовит пул и сервис на реальной PostgreSQL. Без DATABASE_URL
// тесты пропускаются: гейт не требует базы, а интеграционная проверка не
// выдаёт себя за выполненную. Если база есть, но миграции 00006–00012 ещё не
// применены (нет assertion, place или citation), тесты тоже пропускаются с
// явной пометкой — молча зелёными они не становятся.
type dbFixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	service *assertion.Service
	users   []uuid.UUID
	treeIDs []uuid.UUID
}

func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — интеграционные тесты утверждений пропущены")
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

	missing, err := missingTables(ctx, pool)
	if err != nil {
		pool.Close()
		t.Fatalf("проверить схему утверждений: %v", err)
	}
	if len(missing) > 0 {
		pool.Close()
		t.Skipf("нет таблиц %s — миграции 00006–00012 не применены, интеграционные тесты утверждений пропущены",
			strings.Join(missing, ", "))
	}

	treeService := trees.NewService(pool)
	f := &dbFixture{
		t:       t,
		pool:    pool,
		service: assertion.NewService(pool, treeService, revision.New(pool)),
	}
	t.Cleanup(f.cleanup)
	return f
}

// missingTables перечисляет таблицы схемы утверждений, которых нет в базе.
func missingTables(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	required := []string{
		"person", "genealogy_event", "family_union", "place",
		"source", "citation", "assertion", "assertion_evidence", "revision",
	}
	var missing []string
	for _, table := range required {
		var name *string
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1)::text`, table).Scan(&name); err != nil {
			return nil, err
		}
		if name == nil {
			missing = append(missing, table)
		}
	}
	return missing, nil
}

// cleanup удаляет созданные тестом данные. История удаляется первой: у неё
// нет внешних ключей, но так не остаётся строк, переживающих дерево.
func (f *dbFixture) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for _, id := range f.treeIDs {
		_, _ = f.pool.Exec(ctx, `DELETE FROM revision WHERE tree_id = $1`, id)
	}
	for _, id := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM revision WHERE actor_user_id = $1`, id)
	}
	for _, id := range f.treeIDs {
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree WHERE id = $1`, id)
	}
	for _, id := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree WHERE owner_user_id = $1`, id)
	}
	for _, id := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree_member WHERE user_id = $1`, id)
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
		id, "assertion-test-"+id.String()+"@example.invalid", "Тест")
	if err != nil {
		f.t.Fatalf("создать пользователя: %v", err)
	}
	f.users = append(f.users, id)
	return id
}

// tree создаёт дерево через сервис деревьев (владелец сразу tree_admin) и
// запоминает его для уборки.
func (f *dbFixture) tree(owner uuid.UUID) uuid.UUID {
	f.t.Helper()
	treeService := trees.NewService(f.pool)
	tree, err := treeService.Create(f.t.Context(), owner, "Семья "+uuid.NewString()[:8])
	if err != nil {
		f.t.Fatalf("создать дерево: %v", err)
	}
	f.treeIDs = append(f.treeIDs, tree.ID)
	return tree.ID
}

// member добавляет участника с ролью.
func (f *dbFixture) member(treeID, userID uuid.UUID, role authz.Role) {
	f.t.Helper()
	treeService := trees.NewService(f.pool)
	if err := treeService.AddMember(f.t.Context(), treeID, userID, role); err != nil {
		f.t.Fatalf("добавить участника %v с ролью %q: %v", userID, role, err)
	}
}

// person создаёт персону дерева.
func (f *dbFixture) person(treeID uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO person (id, tree_id, sex, living_status, visibility)
VALUES ($1, $2, 'unknown', 'unknown', 'tree')`, id, treeID)
	if err != nil {
		f.t.Fatalf("создать персону: %v", err)
	}
	return id
}

// event создаёт событие дерева.
func (f *dbFixture) event(treeID uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO genealogy_event (id, tree_id, kind) VALUES ($1, $2, 'birth')`, id, treeID)
	if err != nil {
		f.t.Fatalf("создать событие: %v", err)
	}
	return id
}

// union создаёт семейный союз дерева.
func (f *dbFixture) union(treeID uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO family_union (id, tree_id, kind, status) VALUES ($1, $2, 'marriage', 'current')`, id, treeID)
	if err != nil {
		f.t.Fatalf("создать союз: %v", err)
	}
	return id
}

// place создаёт место дерева.
func (f *dbFixture) place(treeID uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO place (id, tree_id, kind) VALUES ($1, $2, 'city')`, id, treeID)
	if err != nil {
		f.t.Fatalf("создать место: %v", err)
	}
	return id
}

// source создаёт источник дерева.
func (f *dbFixture) source(treeID uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO source (id, tree_id, title) VALUES ($1, $2, $3)`,
		id, treeID, "Метрическая книга "+uuid.NewString()[:8])
	if err != nil {
		f.t.Fatalf("создать источник: %v", err)
	}
	return id
}

// citation создаёт цитату источника.
func (f *dbFixture) citation(treeID, sourceID uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO citation (id, tree_id, source_id, page) VALUES ($1, $2, $3, '12')`,
		id, treeID, sourceID)
	if err != nil {
		f.t.Fatalf("создать цитату: %v", err)
	}
	return id
}

// createAssertion создаёт утверждение и падает при ошибке.
func (f *dbFixture) createAssertion(actorID, treeID uuid.UUID, in assertion.Input) assertion.Assertion {
	f.t.Helper()
	item, err := f.service.Create(f.t.Context(), actorID, treeID, in)
	if err != nil {
		f.t.Fatalf("создать утверждение: %v", err)
	}
	return item
}

// assertionCount считает неудалённые утверждения дерева напрямую в базе.
func (f *dbFixture) assertionCount(treeID uuid.UUID) int {
	f.t.Helper()
	var count int
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM assertion WHERE tree_id = $1 AND deleted_at IS NULL`, treeID).
		Scan(&count); err != nil {
		f.t.Fatalf("посчитать утверждения: %v", err)
	}
	return count
}

func TestAssertionCRUDIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	researcher := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	treeID := f.tree(owner)
	f.member(treeID, researcher, authz.RoleResearcher)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, viewer, authz.RoleViewer)
	otherTreeID := f.tree(stranger)

	personID := f.person(treeID)
	ctx := f.t.Context()

	created, err := f.service.Create(ctx, researcher, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson,
		SubjectID:   personID,
		Predicate:   "birth",
		Value:       json.RawMessage(`{"date":"1900","place":"Москва"}`),
		Status:      assertion.StatusHypothesis,
	})
	if err != nil {
		t.Fatalf("Create исследователем: %v", err)
	}
	if created.ID == uuid.Nil || created.TreeID != treeID {
		t.Errorf("утверждение: получили id=%v tree=%v", created.ID, created.TreeID)
	}
	if created.SubjectType != "person" || created.SubjectID != personID ||
		created.Predicate != "birth" || created.Status != "hypothesis" {
		t.Errorf("поля утверждения: получили %+v", created)
	}
	if created.DisplayText == "" {
		t.Error("display_text не выведен из value")
	}
	if created.AuthorUserID == nil || *created.AuthorUserID != researcher {
		t.Errorf("автор: получили %v, хотим %v", created.AuthorUserID, researcher)
	}
	if created.Version != 1 {
		t.Errorf("версия нового утверждения: получили %d, хотим 1", created.Version)
	}
	var value map[string]string
	if err := json.Unmarshal(created.Value, &value); err != nil {
		t.Fatalf("value не JSON-объект: %v", err)
	}
	if value["date"] != "1900" || value["place"] != "Москва" {
		t.Errorf("value: получили %+v", value)
	}

	// Чтение доступно любой роли дерева.
	got, err := f.service.Get(ctx, viewer, created.ID)
	if err != nil {
		t.Fatalf("Get viewer: %v", err)
	}
	if got.ID != created.ID || got.Status != "hypothesis" {
		t.Errorf("Get: получили %+v", got)
	}
	evidence, err := f.service.Evidence(ctx, viewer, created.ID)
	if err != nil {
		t.Fatalf("Evidence viewer: %v", err)
	}
	if len(evidence) != 0 {
		t.Errorf("доказательства нового утверждения: получили %+v", evidence)
	}

	list, err := f.service.List(ctx, viewer, treeID, assertion.SubjectPerson, personID)
	if err != nil {
		t.Fatalf("List с фильтром: %v", err)
	}
	if len(list) != 1 || list[0].ID != created.ID {
		t.Errorf("список по субъекту: получили %+v", list)
	}
	list, err = f.service.List(ctx, viewer, treeID, "", uuid.Nil)
	if err != nil {
		t.Fatalf("List без фильтра: %v", err)
	}
	if len(list) != 1 {
		t.Errorf("список дерева: получили %d, хотим 1", len(list))
	}
	// Субъект другого дерева не находится фильтром этого дерева.
	list, err = f.service.List(ctx, viewer, treeID, assertion.SubjectPerson, uuid.New())
	if err != nil {
		t.Fatalf("List с чужим субъектом: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("утверждения чужого субъекта: получили %+v", list)
	}

	updated, err := f.service.Update(ctx, researcher, created.ID, assertion.UpdateInput{
		Predicate:   "birth",
		Value:       json.RawMessage(`{"date":"1901"}`),
		DisplayText: "1901",
		Status:      assertion.StatusProbable,
		Version:     created.Version,
	})
	if err != nil {
		t.Fatalf("Update исследователем: %v", err)
	}
	if updated.Status != "probable" || updated.DisplayText != "1901" ||
		updated.Version != created.Version+1 {
		t.Errorf("после правки: получили %+v", updated)
	}

	// Устаревшая версия — конфликт, а не молчаливая перезапись.
	_, err = f.service.Update(ctx, owner, created.ID, assertion.UpdateInput{
		Predicate: "birth",
		Value:     json.RawMessage(`{"date":"1902"}`),
		Version:   created.Version,
	})
	assertError(t, err, assertion.ErrVersionConflict)

	// Правка без версии выполняется, дата в value заменяется.
	updated, err = f.service.Update(ctx, editor, created.ID, assertion.UpdateInput{
		Predicate: "birth",
		Value:     json.RawMessage(`{"date":"1902"}`),
		Status:    assertion.StatusProbable,
	})
	if err != nil {
		t.Fatalf("Update без версии: %v", err)
	}
	if updated.Version != created.Version+2 {
		t.Errorf("версия после второй правки: получили %d, хотим %d",
			updated.Version, created.Version+2)
	}
	if updated.DisplayText == "" {
		t.Error("display_text после правки пуст: должен выводиться из value")
	}

	_, err = f.service.Update(ctx, viewer, created.ID, assertion.UpdateInput{
		Predicate: "birth", Value: json.RawMessage(`{"date":"1903"}`),
	})
	assertError(t, err, assertion.ErrForbidden)
	_, err = f.service.Update(ctx, stranger, created.ID, assertion.UpdateInput{
		Predicate: "birth", Value: json.RawMessage(`{"date":"1903"}`),
	})
	assertError(t, err, assertion.ErrNotFound)

	// Researcher создаёт и правит, но не удаляет: удаление — editor/admin.
	assertError(t, f.service.Delete(ctx, researcher, created.ID), assertion.ErrForbidden)
	assertError(t, f.service.Delete(ctx, stranger, created.ID), assertion.ErrNotFound)
	if err := f.service.Delete(ctx, editor, created.ID); err != nil {
		t.Fatalf("Delete редактором: %v", err)
	}
	_, err = f.service.Get(ctx, owner, created.ID)
	assertError(t, err, assertion.ErrNotFound)
	_, err = f.service.Evidence(ctx, owner, created.ID)
	assertError(t, err, assertion.ErrNotFound)
	list, err = f.service.List(ctx, owner, treeID, "", uuid.Nil)
	if err != nil {
		t.Fatalf("List после удаления: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("удалённое утверждение осталось в списке: %+v", list)
	}
	assertError(t, f.service.Delete(ctx, editor, created.ID), assertion.ErrNotFound)

	var deleted bool
	if err := f.pool.QueryRow(ctx,
		`SELECT deleted_at IS NOT NULL FROM assertion WHERE id = $1`, created.ID).Scan(&deleted); err != nil {
		t.Fatalf("прочитать удалённое утверждение: %v", err)
	}
	if !deleted {
		t.Error("мягкое удаление не выставило deleted_at")
	}

	// Чужое дерево и чужой субъект не раскрываются.
	_, err = f.service.Create(ctx, stranger, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson, SubjectID: personID,
		Predicate: "birth", Value: json.RawMessage(`{"date":"1900"}`),
	})
	assertError(t, err, assertion.ErrNotFound)
	_, err = f.service.Create(ctx, owner, otherTreeID, assertion.Input{
		SubjectType: assertion.SubjectPerson, SubjectID: personID,
		Predicate: "birth", Value: json.RawMessage(`{"date":"1900"}`),
	})
	assertError(t, err, assertion.ErrNotFound)

	// Персона из другого дерева — ошибка ввода, а не «не найдено».
	_, err = f.service.Create(ctx, owner, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson, SubjectID: f.person(otherTreeID),
		Predicate: "birth", Value: json.RawMessage(`{"date":"1900"}`),
	})
	assertError(t, err, assertion.ErrValidation)
}

func TestAssertionSubjectsIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	stranger := f.user()

	treeID := f.tree(owner)
	f.member(treeID, editor, authz.RoleEditor)
	otherTreeID := f.tree(stranger)
	ctx := f.t.Context()

	type subject struct {
		name  string
		kind  string
		id    uuid.UUID
		other uuid.UUID
	}
	subjects := []subject{
		{"персона", assertion.SubjectPerson, f.person(treeID), f.person(otherTreeID)},
		{"событие", assertion.SubjectEvent, f.event(treeID), f.event(otherTreeID)},
		{"союз", assertion.SubjectUnion, f.union(treeID), f.union(otherTreeID)},
		{"место", assertion.SubjectPlace, f.place(treeID), f.place(otherTreeID)},
	}

	for _, s := range subjects {
		t.Run(s.name, func(t *testing.T) {
			created := f.createAssertion(editor, treeID, assertion.Input{
				SubjectType: s.kind,
				SubjectID:   s.id,
				Predicate:   "other",
				Value:       json.RawMessage(`{"note":"проверка"}`),
			})
			if created.SubjectType != s.kind || created.SubjectID != s.id {
				t.Errorf("субъект: получили %s/%v, хотим %s/%v",
					created.SubjectType, created.SubjectID, s.kind, s.id)
			}
			list, err := f.service.List(ctx, editor, treeID, s.kind, s.id)
			if err != nil {
				t.Fatalf("List по субъекту: %v", err)
			}
			if len(list) != 1 || list[0].ID != created.ID {
				t.Errorf("список по субъекту %s: получили %+v", s.kind, list)
			}
		})
	}

	// Субъект чужого дерева каждого типа отклоняется.
	for _, s := range subjects {
		t.Run("чужое дерево: "+s.name, func(t *testing.T) {
			before := f.assertionCount(treeID)
			_, err := f.service.Create(ctx, owner, treeID, assertion.Input{
				SubjectType: s.kind, SubjectID: s.other,
				Predicate: "other", Value: json.RawMessage(`{"note":"чужое"}`),
			})
			assertError(t, err, assertion.ErrValidation)
			if after := f.assertionCount(treeID); after != before {
				t.Errorf("после отказа утверждений: получили %d, хотим %d", after, before)
			}
		})
	}

	// Мягко удалённый субъект тоже не принимает новых утверждений.
	deletedPerson := f.person(treeID)
	if _, err := f.pool.Exec(ctx, `UPDATE person SET deleted_at = now() WHERE id = $1`, deletedPerson); err != nil {
		t.Fatalf("удалить персону: %v", err)
	}
	_, err := f.service.Create(ctx, editor, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson, SubjectID: deletedPerson,
		Predicate: "birth", Value: json.RawMessage(`{"date":"1900"}`),
	})
	assertError(t, err, assertion.ErrValidation)
}

func TestAssertionStatusGuardIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	researcher := f.user()
	viewer := f.user()
	stranger := f.user()

	treeID := f.tree(owner)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, researcher, authz.RoleResearcher)
	f.member(treeID, viewer, authz.RoleViewer)
	personID := f.person(treeID)
	ctx := f.t.Context()

	// Researcher выставляет только «открытые» статусы.
	for _, status := range []string{
		assertion.StatusUnverified,
		assertion.StatusHypothesis,
		assertion.StatusProbable,
	} {
		created := f.createAssertion(researcher, treeID, assertion.Input{
			SubjectType: assertion.SubjectPerson,
			SubjectID:   personID,
			Predicate:   "other",
			Value:       json.RawMessage(`{"note":"открытый статус"}`),
			Status:      status,
		})
		if created.Status != status {
			t.Errorf("статус: получили %q, хотим %q", created.Status, status)
		}
	}

	// Закрывающие статусы researcher выставить не может.
	for _, status := range []string{
		assertion.StatusConfirmed,
		assertion.StatusDisputed,
		assertion.StatusRefuted,
	} {
		before := f.assertionCount(treeID)
		_, err := f.service.Create(ctx, researcher, treeID, assertion.Input{
			SubjectType: assertion.SubjectPerson,
			SubjectID:   personID,
			Predicate:   "other",
			Value:       json.RawMessage(`{"note":"закрытый статус"}`),
			Status:      status,
		})
		assertError(t, err, assertion.ErrForbidden)
		if after := f.assertionCount(treeID); after != before {
			t.Errorf("после отказа утверждений: получили %d, хотим %d", after, before)
		}
	}

	// Editor и tree_admin вправе выставлять любой статус.
	byEditor := f.createAssertion(editor, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson, SubjectID: personID, Predicate: "other",
		Value: json.RawMessage(`{"note":"editor"}`), Status: assertion.StatusConfirmed,
	})
	byOwner := f.createAssertion(owner, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson, SubjectID: personID, Predicate: "other",
		Value: json.RawMessage(`{"note":"admin"}`), Status: assertion.StatusRefuted,
	})
	if byEditor.Status != assertion.StatusConfirmed || byOwner.Status != assertion.StatusRefuted {
		t.Errorf("статусы editor/admin: получили %q/%q", byEditor.Status, byOwner.Status)
	}

	// Открытый статус меняется researcher'ом свободно.
	open := f.createAssertion(researcher, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson, SubjectID: personID, Predicate: "other",
		Value: json.RawMessage(`{"note":"было"}`), Status: assertion.StatusHypothesis,
	})
	updated, err := f.service.Update(ctx, researcher, open.ID, assertion.UpdateInput{
		Predicate: "other",
		Value:     json.RawMessage(`{"note":"стало"}`),
		Status:    assertion.StatusProbable,
		Version:   open.Version,
	})
	if err != nil {
		t.Fatalf("Update hypothesis→probable: %v", err)
	}
	if updated.Status != assertion.StatusProbable {
		t.Errorf("статус после правки: получили %q", updated.Status)
	}

	// Переход в закрывающий статус researcher'у запрещён.
	_, err = f.service.Update(ctx, researcher, open.ID, assertion.UpdateInput{
		Predicate: "other",
		Value:     json.RawMessage(`{"note":"подтверждено"}`),
		Status:    assertion.StatusConfirmed,
		Version:   updated.Version,
	})
	assertError(t, err, assertion.ErrForbidden)
	// Статус и версия не изменились.
	after, err := f.service.Get(ctx, owner, open.ID)
	if err != nil {
		t.Fatalf("Get после отказа: %v", err)
	}
	if after.Status != assertion.StatusProbable || after.Version != updated.Version {
		t.Errorf("после отказа: статус %q версия %d, хотим probable/%d",
			after.Status, after.Version, updated.Version)
	}

	// Поля утверждения с уже выставленным статусом researcher правит, не
	// меняя статус: предохранитель срабатывает на смену, а не на сам статус.
	edited, err := f.service.Update(ctx, researcher, byEditor.ID, assertion.UpdateInput{
		Predicate:   "other",
		Value:       json.RawMessage(`{"note":"уточнение"}`),
		DisplayText: "уточнение",
		Status:      assertion.StatusConfirmed,
		Version:     byEditor.Version,
	})
	if err != nil {
		t.Fatalf("Update полей confirmed-утверждения: %v", err)
	}
	if edited.Status != assertion.StatusConfirmed || edited.DisplayText != "уточнение" {
		t.Errorf("после правки полей: получили %+v", edited)
	}

	// Понижение закрытого статуса доступно researcher'у.
	downgraded, err := f.service.Update(ctx, researcher, byEditor.ID, assertion.UpdateInput{
		Predicate: "other",
		Value:     json.RawMessage(`{"note":"под сомнением"}`),
		Status:    assertion.StatusProbable,
		Version:   edited.Version,
	})
	if err != nil {
		t.Fatalf("понижение статуса: %v", err)
	}
	if downgraded.Status != assertion.StatusProbable {
		t.Errorf("статус после понижения: получили %q", downgraded.Status)
	}

	// Editor закрывает утверждение.
	closed, err := f.service.Update(ctx, editor, downgraded.ID, assertion.UpdateInput{
		Predicate: "other",
		Value:     json.RawMessage(`{"note":"спорно"}`),
		Status:    assertion.StatusDisputed,
		Version:   downgraded.Version,
	})
	if err != nil {
		t.Fatalf("Update editor disputed: %v", err)
	}
	if closed.Status != assertion.StatusDisputed {
		t.Errorf("статус editor: получили %q", closed.Status)
	}

	// Viewer читает, но не создаёт и не правит.
	_, err = f.service.Create(ctx, viewer, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson, SubjectID: personID, Predicate: "other",
		Value: json.RawMessage(`{"note":"viewer"}`),
	})
	assertError(t, err, assertion.ErrForbidden)
	_, err = f.service.Update(ctx, viewer, closed.ID, assertion.UpdateInput{
		Predicate: "other", Value: json.RawMessage(`{"note":"viewer"}`),
	})
	assertError(t, err, assertion.ErrForbidden)

	// Посторонний не видит дерево.
	_, err = f.service.Create(ctx, stranger, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson, SubjectID: personID, Predicate: "other",
		Value: json.RawMessage(`{"note":"stranger"}`),
	})
	assertError(t, err, assertion.ErrNotFound)
	_, err = f.service.Update(ctx, stranger, closed.ID, assertion.UpdateInput{
		Predicate: "other", Value: json.RawMessage(`{"note":"stranger"}`),
	})
	assertError(t, err, assertion.ErrNotFound)
}

func TestAssertionEvidenceIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	researcher := f.user()
	viewer := f.user()
	stranger := f.user()

	treeID := f.tree(owner)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, researcher, authz.RoleResearcher)
	f.member(treeID, viewer, authz.RoleViewer)
	otherTreeID := f.tree(stranger)
	personID := f.person(treeID)
	sourceID := f.source(treeID)
	citation1 := f.citation(treeID, sourceID)
	citation2 := f.citation(treeID, sourceID)
	foreignCitation := f.citation(otherTreeID, f.source(otherTreeID))
	ctx := f.t.Context()

	item := f.createAssertion(researcher, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson,
		SubjectID:   personID,
		Predicate:   "birth",
		Value:       json.RawMessage(`{"date":"1900"}`),
		Status:      assertion.StatusHypothesis,
	})

	added, err := f.service.AddEvidence(ctx, researcher, item.ID, citation1,
		assertion.DirectionSupports, "  метрика  ")
	if err != nil {
		t.Fatalf("AddEvidence supports: %v", err)
	}
	if added.AssertionID != item.ID || added.CitationID != citation1 ||
		added.Direction != assertion.DirectionSupports || added.Note != "метрика" {
		t.Errorf("доказательство: получили %+v", added)
	}

	if _, err := f.service.AddEvidence(ctx, researcher, item.ID, citation2,
		assertion.DirectionRefutes, "перепись"); err != nil {
		t.Fatalf("AddEvidence refutes: %v", err)
	}
	// Та же цитата в другом направлении допустима.
	if _, err := f.service.AddEvidence(ctx, researcher, item.ID, citation1,
		assertion.DirectionRefutes, ""); err != nil {
		t.Fatalf("AddEvidence supports→refutes: %v", err)
	}
	// Полный дубликат — конфликт.
	_, err = f.service.AddEvidence(ctx, researcher, item.ID, citation1,
		assertion.DirectionSupports, "")
	assertError(t, err, assertion.ErrConflict)

	evidence, err := f.service.Evidence(ctx, viewer, item.ID)
	if err != nil {
		t.Fatalf("Evidence viewer: %v", err)
	}
	if len(evidence) != 3 {
		t.Fatalf("доказательств: получили %d, хотим 3: %+v", len(evidence), evidence)
	}
	if evidence[0].Direction != assertion.DirectionSupports {
		t.Errorf("первым должен идти supports: получили %+v", evidence)
	}
	supports, refutes := 0, 0
	for _, e := range evidence {
		switch e.Direction {
		case assertion.DirectionSupports:
			supports++
		case assertion.DirectionRefutes:
			refutes++
		}
	}
	if supports != 1 || refutes != 2 {
		t.Errorf("состав доказательств: supports=%d refutes=%d", supports, refutes)
	}

	// Чужая и несуществующая цитаты отклоняются.
	_, err = f.service.AddEvidence(ctx, owner, item.ID, foreignCitation,
		assertion.DirectionSupports, "")
	assertError(t, err, assertion.ErrValidation)
	_, err = f.service.AddEvidence(ctx, owner, item.ID, uuid.New(),
		assertion.DirectionSupports, "")
	assertError(t, err, assertion.ErrValidation)

	// Права: viewer не меняет доказательства, посторонний не видит дерево.
	_, err = f.service.AddEvidence(ctx, viewer, item.ID, citation2,
		assertion.DirectionSupports, "")
	assertError(t, err, assertion.ErrForbidden)
	_, err = f.service.AddEvidence(ctx, stranger, item.ID, citation2,
		assertion.DirectionSupports, "")
	assertError(t, err, assertion.ErrNotFound)
	assertError(t, f.service.RemoveEvidence(ctx, viewer, item.ID, citation1,
		assertion.DirectionSupports), assertion.ErrForbidden)
	assertError(t, f.service.RemoveEvidence(ctx, stranger, item.ID, citation1,
		assertion.DirectionSupports), assertion.ErrNotFound)

	// Удаление различает направление.
	assertError(t, f.service.RemoveEvidence(ctx, owner, item.ID, citation2,
		assertion.DirectionSupports), assertion.ErrNotFound)
	if err := f.service.RemoveEvidence(ctx, editor, item.ID, citation2,
		assertion.DirectionRefutes); err != nil {
		t.Fatalf("RemoveEvidence refutes: %v", err)
	}
	evidence, err = f.service.Evidence(ctx, owner, item.ID)
	if err != nil {
		t.Fatalf("Evidence после удаления: %v", err)
	}
	if len(evidence) != 2 {
		t.Errorf("доказательств после удаления: получили %d, хотим 2", len(evidence))
	}
	assertError(t, f.service.RemoveEvidence(ctx, owner, item.ID, citation2,
		assertion.DirectionRefutes), assertion.ErrNotFound)

	// Мягко удалённая цитата не принимается.
	deletedCitation := f.citation(treeID, sourceID)
	if _, err := f.pool.Exec(ctx,
		`UPDATE citation SET deleted_at = now() WHERE id = $1`, deletedCitation); err != nil {
		t.Fatalf("удалить цитату: %v", err)
	}
	_, err = f.service.AddEvidence(ctx, owner, item.ID, deletedCitation,
		assertion.DirectionSupports, "")
	assertError(t, err, assertion.ErrValidation)

	// Удалённое утверждение не принимает доказательств.
	if err := f.service.Delete(ctx, editor, item.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	_, err = f.service.AddEvidence(ctx, owner, item.ID, citation2,
		assertion.DirectionSupports, "")
	assertError(t, err, assertion.ErrNotFound)
	_, err = f.service.Evidence(ctx, owner, item.ID)
	assertError(t, err, assertion.ErrNotFound)
}

// revisionRow — строка журнала изменений в виде, удобном для проверки.
type revisionRow struct {
	EntityType string
	EntityID   uuid.UUID
	Action     string
	ActorID    uuid.UUID
	Before     []byte
	After      []byte
}

// revisions читает историю дерева в порядке записи.
func (f *dbFixture) revisions(treeID uuid.UUID) []revisionRow {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `
SELECT entity_type, entity_id, action, actor_user_id, before, after
FROM revision
WHERE tree_id = $1
ORDER BY id`, treeID)
	if err != nil {
		f.t.Fatalf("прочитать историю: %v", err)
	}
	defer rows.Close()

	var result []revisionRow
	for rows.Next() {
		var row revisionRow
		if err := rows.Scan(&row.EntityType, &row.EntityID, &row.Action,
			&row.ActorID, &row.Before, &row.After); err != nil {
			f.t.Fatalf("разобрать строку истории: %v", err)
		}
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatalf("прочитать историю: %v", err)
	}
	return result
}

// historyRecord — часть снимка утверждения в истории, нужная проверкам.
type historyRecord struct {
	ID          uuid.UUID       `json:"id"`
	TreeID      uuid.UUID       `json:"treeId"`
	SubjectType string          `json:"subjectType"`
	SubjectID   uuid.UUID       `json:"subjectId"`
	Predicate   string          `json:"predicate"`
	Value       json.RawMessage `json:"value"`
	DisplayText string          `json:"displayText"`
	Status      string          `json:"status"`
	Version     int64           `json:"version"`
	Evidence    []struct {
		AssertionID uuid.UUID `json:"assertionId"`
		CitationID  uuid.UUID `json:"citationId"`
		Direction   string    `json:"direction"`
		Note        string    `json:"note"`
	} `json:"evidence"`
}

func TestAssertionRevisionIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	treeID := f.tree(owner)
	personID := f.person(treeID)
	sourceID := f.source(treeID)
	citation1 := f.citation(treeID, sourceID)
	citation2 := f.citation(treeID, sourceID)
	ctx := f.t.Context()

	created := f.createAssertion(owner, treeID, assertion.Input{
		SubjectType: assertion.SubjectPerson,
		SubjectID:   personID,
		Predicate:   "birth",
		Value:       json.RawMessage(`{"date":"1900"}`),
		Status:      assertion.StatusHypothesis,
	})
	updated, err := f.service.Update(ctx, owner, created.ID, assertion.UpdateInput{
		Predicate: "birth",
		Value:     json.RawMessage(`{"date":"1901"}`),
		Status:    assertion.StatusProbable,
		Version:   created.Version,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if _, err := f.service.AddEvidence(ctx, owner, created.ID, citation1,
		assertion.DirectionSupports, "метрика"); err != nil {
		t.Fatalf("AddEvidence supports: %v", err)
	}
	if _, err := f.service.AddEvidence(ctx, owner, created.ID, citation2,
		assertion.DirectionRefutes, "перепись"); err != nil {
		t.Fatalf("AddEvidence refutes: %v", err)
	}
	if err := f.service.RemoveEvidence(ctx, owner, created.ID, citation2,
		assertion.DirectionRefutes); err != nil {
		t.Fatalf("RemoveEvidence refutes: %v", err)
	}

	// Отклонённая операция (дубликат доказательства) историю не пополняет.
	if count := len(f.revisions(treeID)); count != 5 {
		t.Fatalf("строк истории до отказа: получили %d, хотим 5", count)
	}
	if _, err := f.service.AddEvidence(ctx, owner, created.ID, citation1,
		assertion.DirectionSupports, ""); !errors.Is(err, assertion.ErrConflict) {
		t.Fatalf("дубликат доказательства: ошибка = %v, хотим ErrConflict", err)
	}
	if count := len(f.revisions(treeID)); count != 5 {
		t.Errorf("история после отказа: получили %d строк, хотим 5", count)
	}

	if err := f.service.Delete(ctx, owner, created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	rows := f.revisions(treeID)
	want := []struct {
		action string
	}{
		{revision.ActionCreate},
		{revision.ActionUpdate},
		{revision.ActionUpdate},
		{revision.ActionUpdate},
		{revision.ActionUpdate},
		{revision.ActionDelete},
	}
	if len(rows) != len(want) {
		t.Fatalf("строк истории: получили %d, хотим %d: %+v", len(rows), len(want), rows)
	}
	for i, w := range want {
		got := rows[i]
		if got.EntityType != assertion.EntityTypeAssertion || got.EntityID != created.ID ||
			got.Action != w.action || got.ActorID != owner {
			t.Errorf("строка %d: получили %s/%v/%s актор %v, хотим assertion/%v/%s актор %v",
				i, got.EntityType, got.EntityID, got.Action, got.ActorID,
				created.ID, w.action, owner)
		}
	}

	// Создание: before пуст, after содержит поля и пустой состав доказательств.
	if string(rows[0].Before) != "null" {
		t.Errorf("before создания = %s, хотим null", rows[0].Before)
	}
	var afterCreate historyRecord
	if err := json.Unmarshal(rows[0].After, &afterCreate); err != nil {
		t.Fatalf("after создания не JSON: %v", err)
	}
	if afterCreate.SubjectType != assertion.SubjectPerson || afterCreate.SubjectID != personID ||
		afterCreate.Predicate != "birth" || afterCreate.Status != assertion.StatusHypothesis {
		t.Errorf("after создания: получили %+v", afterCreate)
	}
	if afterCreate.Evidence == nil || len(afterCreate.Evidence) != 0 {
		t.Errorf("доказательства при создании: получили %+v, хотим []", afterCreate.Evidence)
	}

	// Правка: статус и версия до/после.
	var beforeUpdate, afterUpdate historyRecord
	if err := json.Unmarshal(rows[1].Before, &beforeUpdate); err != nil {
		t.Fatalf("before правки не JSON: %v", err)
	}
	if err := json.Unmarshal(rows[1].After, &afterUpdate); err != nil {
		t.Fatalf("after правки не JSON: %v", err)
	}
	if beforeUpdate.Status != assertion.StatusHypothesis ||
		afterUpdate.Status != assertion.StatusProbable {
		t.Errorf("история правки: before=%q after=%q",
			beforeUpdate.Status, afterUpdate.Status)
	}
	if afterUpdate.Version != updated.Version {
		t.Errorf("версия в истории: получили %d, хотим %d", afterUpdate.Version, updated.Version)
	}

	// Добавление доказательства: состав вырос с 0 до 1.
	var beforeAdd, afterAdd historyRecord
	if err := json.Unmarshal(rows[2].Before, &beforeAdd); err != nil {
		t.Fatalf("before добавления не JSON: %v", err)
	}
	if err := json.Unmarshal(rows[2].After, &afterAdd); err != nil {
		t.Fatalf("after добавления не JSON: %v", err)
	}
	if len(beforeAdd.Evidence) != 0 || len(afterAdd.Evidence) != 1 {
		t.Errorf("состав при добавлении: before=%d after=%d",
			len(beforeAdd.Evidence), len(afterAdd.Evidence))
	}
	if afterAdd.Evidence[0].CitationID != citation1 ||
		afterAdd.Evidence[0].Direction != assertion.DirectionSupports ||
		afterAdd.Evidence[0].Note != "метрика" {
		t.Errorf("доказательство в after: получили %+v", afterAdd.Evidence[0])
	}
	if afterAdd.Status != beforeAdd.Status || afterAdd.Version != beforeAdd.Version {
		t.Errorf("поля утверждения изменились при добавлении доказательства: %+v → %+v",
			beforeAdd, afterAdd)
	}

	// Второе добавление: 1 → 2; удаление: 2 → 1.
	var afterSecond, beforeRemove, afterRemove historyRecord
	if err := json.Unmarshal(rows[3].After, &afterSecond); err != nil {
		t.Fatalf("after второго добавления не JSON: %v", err)
	}
	if err := json.Unmarshal(rows[4].Before, &beforeRemove); err != nil {
		t.Fatalf("before удаления доказательства не JSON: %v", err)
	}
	if err := json.Unmarshal(rows[4].After, &afterRemove); err != nil {
		t.Fatalf("after удаления доказательства не JSON: %v", err)
	}
	if len(afterSecond.Evidence) != 2 || len(beforeRemove.Evidence) != 2 ||
		len(afterRemove.Evidence) != 1 {
		t.Errorf("состав доказательств: add2=%d beforeRemove=%d afterRemove=%d",
			len(afterSecond.Evidence), len(beforeRemove.Evidence), len(afterRemove.Evidence))
	}
	if afterRemove.Evidence[0].CitationID != citation1 {
		t.Errorf("после удаления осталось %+v, хотим цитату %v",
			afterRemove.Evidence, citation1)
	}

	// Удаление: before заполнен, after пуст.
	var beforeDelete historyRecord
	if err := json.Unmarshal(rows[5].Before, &beforeDelete); err != nil {
		t.Fatalf("before удаления не JSON: %v", err)
	}
	if beforeDelete.ID != created.ID || len(beforeDelete.Evidence) != 1 {
		t.Errorf("before удаления: получили %+v", beforeDelete)
	}
	if string(rows[5].After) != "null" {
		t.Errorf("after удаления = %s, хотим null", rows[5].After)
	}
}
