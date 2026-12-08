package person

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbFixture готовит пул, сервис персон и участников на реальной PostgreSQL.
// Без DATABASE_URL тесты пропускаются: гейт не требует базы, а интеграционная
// проверка не выдаёт себя за выполненную.
//
// Если миграции EP-005 ещё не применены (в этой ветке их нет — они живут в
// отдельной части), таблиц person, person_name и revision не будет. Тогда
// тесты пропускаются с явной причиной, а не падают.
type dbFixture struct {
	t         *testing.T
	pool      *pgxpool.Pool
	trees     *trees.Service
	service   *Service
	revisions *revision.Log
	users     []uuid.UUID
	treeIDs   []uuid.UUID
}

func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — интеграционные тесты персон пропущены")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("подключиться к базе: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("база из DATABASE_URL недоступна: %v", err)
	}

	for _, table := range []string{"person", "person_name", "revision"} {
		var exists bool
		err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists)
		if err != nil {
			pool.Close()
			t.Fatalf("проверить таблицу %s: %v", table, err)
		}
		if !exists {
			pool.Close()
			t.Skipf("таблицы %s нет — миграции EP-005 ещё не применены, DB-тесты персон пропущены", table)
		}
	}

	f := &dbFixture{
		t:         t,
		pool:      pool,
		trees:     trees.NewService(pool),
		revisions: revision.New(pool),
	}
	f.service = NewService(pool, f.trees, f.revisions)
	t.Cleanup(f.cleanup)
	return f
}

// cleanup удаляет созданные деревья и пользователей. Персоны и историю чистим
// явно, не полагаясь на каскады: в черновой схеме внешние ключи могут отличаться.
func (f *dbFixture) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for _, id := range f.treeIDs {
		_, _ = f.pool.Exec(ctx, `DELETE FROM revision WHERE tree_id = $1`, id)
		_, _ = f.pool.Exec(ctx, `DELETE FROM person_name WHERE tree_id = $1`, id)
		_, _ = f.pool.Exec(ctx, `DELETE FROM person WHERE tree_id = $1`, id)
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree WHERE id = $1`, id)
	}
	for _, id := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM revision WHERE actor_user_id = $1`, id)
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
		id, "person-test-"+id.String()+"@example.invalid", "Тест")
	if err != nil {
		f.t.Fatalf("создать пользователя: %v", err)
	}
	f.users = append(f.users, id)
	return id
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

// addMember добавляет участника дерева.
func (f *dbFixture) addMember(treeID, userID uuid.UUID, role authz.Role) {
	f.t.Helper()
	if err := f.trees.AddMember(f.t.Context(), treeID, userID, role); err != nil {
		f.t.Fatalf("добавить участника %v с ролью %q: %v", userID, role, err)
	}
}

// createPerson создаёт персону от имени actor и падает при ошибке.
func (f *dbFixture) createPerson(actor, treeID uuid.UUID, given string) Person {
	f.t.Helper()
	p, err := f.service.Create(f.t.Context(), actor, treeID, CreateInput{
		Name:         NameInput{Given: given, Surname: "Романов", Patronymic: "Алексеевич"},
		Sex:          "male",
		LivingStatus: "deceased",
		Visibility:   "tree",
	})
	if err != nil {
		f.t.Fatalf("создать персону %q: %v", given, err)
	}
	return p
}

func assertError(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("ошибка = %v, хотим %v", got, want)
	}
}

func validInput(given string) CreateInput {
	return CreateInput{
		Name:         NameInput{Given: given, Surname: "Романов"},
		Sex:          "male",
		LivingStatus: "deceased",
		Visibility:   "tree",
	}
}

// TestServiceCreateIntegration проверяет создание с первым именем, чтение,
// права и нормализованный full_text в базе.
func TestServiceCreateIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, editor, authz.RoleEditor)
	f.addMember(tree.ID, viewer, authz.RoleViewer)

	ctx := f.t.Context()
	p, err := f.service.Create(ctx, editor, tree.ID, CreateInput{
		Name:         NameInput{Given: "  Пётр ", Surname: "РомАНОВ ", Patronymic: "Алексеевич"},
		Sex:          "male",
		LivingStatus: "deceased",
		Visibility:   "tree",
		Notes:        "  император  ",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if p.ID == uuid.Nil || p.TreeID != tree.ID {
		t.Errorf("персона = %+v", p)
	}
	if p.Sex != "male" || p.LivingStatus != "deceased" || p.Visibility != "tree" {
		t.Errorf("поля персоны = %+v", p)
	}
	if p.Notes != "император" {
		t.Errorf("notes = %q, хотим %q", p.Notes, "император")
	}
	if p.Version != 1 {
		t.Errorf("version = %d, хотим 1", p.Version)
	}
	if p.CreatedAt.IsZero() || p.UpdatedAt.IsZero() {
		t.Error("временные метки не заполнены")
	}

	got, err := f.service.Get(ctx, viewer, p.ID)
	if err != nil {
		t.Fatalf("Get viewer: %v", err)
	}
	if got.ID != p.ID || got.Version != p.Version {
		t.Errorf("Get = %+v", got)
	}

	names, err := f.service.Names(ctx, viewer, p.ID)
	if err != nil {
		t.Fatalf("Names viewer: %v", err)
	}
	if len(names) != 1 {
		t.Fatalf("имён = %d, хотим 1: %+v", len(names), names)
	}
	if !names[0].Preferred || names[0].Kind != "birth" {
		t.Errorf("первое имя = %+v, хотим preferred birth", names[0])
	}
	if names[0].Given != "Пётр" || names[0].Surname != "РомАНОВ" {
		t.Errorf("имя не нормализовано: %+v", names[0])
	}
	if names[0].FullText != "петр романов алексеевич" {
		t.Errorf("full_text = %q", names[0].FullText)
	}

	var fullText string
	err = f.pool.QueryRow(ctx, `SELECT full_text FROM person_name WHERE person_id = $1`, p.ID).Scan(&fullText)
	if err != nil {
		t.Fatalf("прочитать full_text: %v", err)
	}
	if fullText != "петр романов алексеевич" {
		t.Errorf("full_text в базе = %q", fullText)
	}

	_, err = f.service.Create(ctx, viewer, tree.ID, validInput("Алексей"))
	assertError(t, err, ErrForbidden)
	_, err = f.service.Create(ctx, stranger, tree.ID, validInput("Алексей"))
	assertError(t, err, ErrNotFound)
	_, err = f.service.Create(ctx, editor, tree.ID, CreateInput{Name: NameInput{Surname: "  "}})
	assertError(t, err, ErrValidation)

	_, err = f.service.Get(ctx, stranger, p.ID)
	assertError(t, err, ErrNotFound)
	_, err = f.service.List(ctx, stranger, tree.ID, 10, 0)
	assertError(t, err, ErrNotFound)
}

// TestServiceNamesIntegration проверяет несколько имён, предпочтительное имя,
// правку и удаление вариантов.
func TestServiceNamesIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, editor, authz.RoleEditor)
	f.addMember(tree.ID, viewer, authz.RoleViewer)
	ctx := f.t.Context()

	p, err := f.service.Create(ctx, owner, tree.ID, CreateInput{
		Name: NameInput{Given: "Пётр", Surname: "Романов", Patronymic: "Алексеевич"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	primary, err := f.service.Names(ctx, owner, p.ID)
	if err != nil || len(primary) != 1 {
		t.Fatalf("Names после Create: %v, %+v", err, primary)
	}

	alias, err := f.service.AddName(ctx, editor, p.ID, NameInput{
		Kind: "alias", Given: "Пётр Великий", Preferred: true,
	})
	if err != nil {
		t.Fatalf("AddName alias: %v", err)
	}
	if !alias.Preferred || alias.FullText != "петр великий" {
		t.Errorf("alias = %+v", alias)
	}

	names, err := f.service.Names(ctx, viewer, p.ID)
	if err != nil {
		t.Fatalf("Names viewer: %v", err)
	}
	if len(names) != 2 || names[0].ID != alias.ID || !names[0].Preferred {
		t.Fatalf("предпочтительное имя не первое: %+v", names)
	}
	for _, name := range names[1:] {
		if name.Preferred {
			t.Errorf("у имени %v остался признак предпочтительного", name.ID)
		}
	}

	married, err := f.service.AddName(ctx, editor, p.ID, NameInput{
		Kind: "married", Surname: "Романова",
	})
	if err != nil {
		t.Fatalf("AddName married: %v", err)
	}
	names, err = f.service.Names(ctx, viewer, p.ID)
	if err != nil {
		t.Fatalf("Names после married: %v", err)
	}
	if len(names) != 3 || names[0].ID != alias.ID {
		t.Errorf("после добавления имени = %+v", names)
	}

	updated, err := f.service.UpdateName(ctx, editor, alias.ID, NameInput{
		Given: "Пётр I", Surname: "Романов",
	})
	if err != nil {
		t.Fatalf("UpdateName: %v", err)
	}
	if updated.Kind != "alias" {
		t.Errorf("kind при пустом значении = %q, хотим alias", updated.Kind)
	}
	if updated.FullText != "петр i романов" {
		t.Errorf("full_text после правки = %q", updated.FullText)
	}

	if err := f.service.DeleteName(ctx, editor, married.ID); err != nil {
		t.Fatalf("DeleteName: %v", err)
	}
	names, err = f.service.Names(ctx, viewer, p.ID)
	if err != nil {
		t.Fatalf("Names после DeleteName: %v", err)
	}
	if len(names) != 2 {
		t.Errorf("имён после удаления = %d, хотим 2", len(names))
	}

	_, err = f.service.AddName(ctx, viewer, p.ID, NameInput{Kind: "alias", Surname: "Иванова"})
	assertError(t, err, ErrForbidden)
	_, err = f.service.AddName(ctx, editor, p.ID, NameInput{Kind: "baptism", Surname: "Иванова"})
	assertError(t, err, ErrValidation)
	_, err = f.service.Names(ctx, stranger, p.ID)
	assertError(t, err, ErrNotFound)
	_, err = f.service.UpdateName(ctx, editor, uuid.New(), NameInput{Surname: "Нет"})
	assertError(t, err, ErrNotFound)

	var created, updatedNames, deleted int
	err = f.pool.QueryRow(ctx, `
SELECT
    count(*) FILTER (WHERE action = 'create'),
    count(*) FILTER (WHERE action = 'update'),
    count(*) FILTER (WHERE action = 'delete')
FROM revision
WHERE tree_id = $1 AND entity_type = 'person_name'`, tree.ID).
		Scan(&created, &updatedNames, &deleted)
	if err != nil {
		t.Fatalf("посчитать историю имён: %v", err)
	}
	if created != 3 || updatedNames != 1 || deleted != 1 {
		t.Errorf("история имён: create=%d update=%d delete=%d, хотим 3/1/1",
			created, updatedNames, deleted)
	}
}

// TestServiceUpdateIntegration проверяет правку, version++, конфликт версий и
// историю с before/after.
func TestServiceUpdateIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, editor, authz.RoleEditor)
	f.addMember(tree.ID, viewer, authz.RoleViewer)
	ctx := f.t.Context()

	p, err := f.service.Create(ctx, owner, tree.ID, validInput("Пётр"))
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if p.Version != 1 {
		t.Fatalf("version после Create = %d", p.Version)
	}

	sex := "female"
	notes := "  изменённые заметки  "
	version := int64(1)
	updated, err := f.service.Update(ctx, editor, p.ID, UpdatePatch{
		Sex: &sex, Notes: &notes, Version: &version,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Version != 2 {
		t.Errorf("version = %d, хотим 2", updated.Version)
	}
	if updated.Sex != "female" || updated.Notes != "изменённые заметки" {
		t.Errorf("после Update = %+v", updated)
	}
	if updated.CreatedAt != p.CreatedAt {
		t.Errorf("created_at изменился: %v → %v", p.CreatedAt, updated.CreatedAt)
	}
	if !updated.UpdatedAt.After(p.UpdatedAt) && !updated.UpdatedAt.Equal(p.UpdatedAt) {
		t.Errorf("updated_at не обновился: %v → %v", p.UpdatedAt, updated.UpdatedAt)
	}

	// Повтор с той же ожидаемой версией — конфликт, данные не меняются.
	_, err = f.service.Update(ctx, editor, p.ID, UpdatePatch{Notes: &notes, Version: &version})
	assertError(t, err, ErrConflict)

	// Без Version патч применяется к текущей версии.
	visibility := "private"
	updated, err = f.service.Update(ctx, editor, p.ID, UpdatePatch{Visibility: &visibility})
	if err != nil {
		t.Fatalf("Update без Version: %v", err)
	}
	if updated.Version != 3 || updated.Visibility != "private" {
		t.Errorf("после Update без Version = %+v", updated)
	}

	badSex := "M"
	_, err = f.service.Update(ctx, editor, p.ID, UpdatePatch{Sex: &badSex})
	assertError(t, err, ErrValidation)
	_, err = f.service.Update(ctx, editor, p.ID, UpdatePatch{})
	assertError(t, err, ErrValidation)
	_, err = f.service.Update(ctx, viewer, p.ID, UpdatePatch{Notes: &notes})
	assertError(t, err, ErrForbidden)
	_, err = f.service.Update(ctx, stranger, p.ID, UpdatePatch{Notes: &notes})
	assertError(t, err, ErrNotFound)

	rows, err := f.revisions.List(ctx, tree.ID, EntityTypePerson, p.ID, 20)
	if err != nil {
		t.Fatalf("история персоны: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("строк истории = %d, хотим 3: %+v", len(rows), rows)
	}
	// Свежие первыми: update visibility, update sex, create.
	if rows[0].Action != revision.ActionUpdate || rows[2].Action != revision.ActionCreate {
		t.Errorf("действия истории: %q, %q, %q", rows[0].Action, rows[1].Action, rows[2].Action)
	}
	if rows[2].Before != nil && string(rows[2].Before) != "null" {
		t.Errorf("before у создания = %s, хотим null", rows[2].Before)
	}

	var before, after map[string]any
	if err := json.Unmarshal(rows[1].Before, &before); err != nil {
		t.Fatalf("before не JSON: %v", err)
	}
	if err := json.Unmarshal(rows[1].After, &after); err != nil {
		t.Fatalf("after не JSON: %v", err)
	}
	if before["version"] != float64(1) || after["version"] != float64(2) {
		t.Errorf("версии в истории: before=%v after=%v", before["version"], after["version"])
	}
	if after["sex"] != "female" {
		t.Errorf("sex в after = %v", after["sex"])
	}
}

// TestServiceDeleteIntegration проверяет мягкое удаление, скрытие из API и
// историю.
func TestServiceDeleteIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, editor, authz.RoleEditor)
	f.addMember(tree.ID, viewer, authz.RoleViewer)
	ctx := f.t.Context()

	first := f.createPerson(owner, tree.ID, "Пётр")
	second := f.createPerson(owner, tree.ID, "Алексей")
	third := f.createPerson(owner, tree.ID, "Николай")

	total, err := f.service.Count(ctx, viewer, tree.ID)
	if err != nil || total != 3 {
		t.Fatalf("Count = %d, %v; хотим 3", total, err)
	}
	list, err := f.service.List(ctx, viewer, tree.ID, 2, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 2 {
		t.Errorf("List limit 2 вернул %d", len(list))
	}

	if err := f.service.Delete(ctx, editor, first.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	_, err = f.service.Get(ctx, viewer, first.ID)
	assertError(t, err, ErrNotFound)
	_, err = f.service.Names(ctx, viewer, first.ID)
	assertError(t, err, ErrNotFound)
	_, err = f.service.AddName(ctx, editor, first.ID, NameInput{Surname: "Иванова"})
	assertError(t, err, ErrNotFound)
	err = f.service.Delete(ctx, editor, first.ID)
	assertError(t, err, ErrNotFound)

	total, err = f.service.Count(ctx, viewer, tree.ID)
	if err != nil || total != 2 {
		t.Fatalf("Count после удаления = %d, %v; хотим 2", total, err)
	}
	list, err = f.service.List(ctx, viewer, tree.ID, 10, 0)
	if err != nil {
		t.Fatalf("List после удаления: %v", err)
	}
	for _, p := range list {
		if p.ID == first.ID {
			t.Error("удалённая персона осталась в списке")
		}
	}

	var deletedAt *time.Time
	err = f.pool.QueryRow(ctx, `SELECT deleted_at FROM person WHERE id = $1`, first.ID).Scan(&deletedAt)
	if err != nil {
		t.Fatalf("прочитать deleted_at: %v", err)
	}
	if deletedAt == nil {
		t.Error("deleted_at не заполнен: удаление не мягкое")
	}

	err = f.service.Delete(ctx, viewer, second.ID)
	assertError(t, err, ErrForbidden)
	err = f.service.Delete(ctx, stranger, third.ID)
	assertError(t, err, ErrNotFound)

	rows, err := f.revisions.List(ctx, tree.ID, EntityTypePerson, first.ID, 10)
	if err != nil {
		t.Fatalf("история удаления: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("история удалённой персоны: %d строк, хотим 2", len(rows))
	}
	if rows[0].Action != revision.ActionDelete {
		t.Errorf("свежее действие = %q, хотим delete", rows[0].Action)
	}
	if rows[0].After != nil && string(rows[0].After) != "null" {
		t.Errorf("after у удаления = %s, хотим null", rows[0].After)
	}
	if string(rows[0].Before) == "null" || len(rows[0].Before) == 0 {
		t.Error("before у удаления пуст")
	}
}

// TestHandlerWithServiceIntegration проверяет сквозной путь HTTP → сервис →
// PostgreSQL: маршруты, пользователь из контекста, JSON и роли.
func TestHandlerWithServiceIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, editor, authz.RoleEditor)
	f.addMember(tree.ID, viewer, authz.RoleViewer)

	mux := http.NewServeMux()
	NewHandler(f.service).Register(mux, "/api/v1")

	do := func(user uuid.UUID, method, path, body string) *httptest.ResponseRecorder {
		var reader io.Reader
		if body != "" {
			reader = strings.NewReader(body)
		}
		req := httptest.NewRequest(method, path, reader)
		if user != uuid.Nil {
			req = req.WithContext(authz.WithUserID(req.Context(), user))
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec
	}

	createBody := `{"name":{"given":"Пётр","surname":"Романов","patronymic":"Алексеевич"},"sex":"male","livingStatus":"deceased"}`
	rec := do(editor, http.MethodPost, "/api/v1/trees/"+tree.ID.String()+"/persons", createBody)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST статус = %d: %s", rec.Code, rec.Body.String())
	}
	var created Person
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("разобрать созданную персону: %v", err)
	}
	if created.ID == uuid.Nil || created.TreeID != tree.ID || created.Version != 1 {
		t.Errorf("созданная персона = %+v", created)
	}

	rec = do(viewer, http.MethodGet, "/api/v1/persons/"+created.ID.String(), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET статус = %d: %s", rec.Code, rec.Body.String())
	}
	var detail struct {
		Person
		Name  *Name  `json:"name"`
		Names []Name `json:"names"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatalf("разобрать персону: %v", err)
	}
	if detail.Name == nil || detail.Name.FullText != "петр романов алексеевич" {
		t.Errorf("name = %+v", detail.Name)
	}
	if len(detail.Names) != 1 || !detail.Names[0].Preferred {
		t.Errorf("names = %+v", detail.Names)
	}

	rec = do(viewer, http.MethodGet, "/api/v1/trees/"+tree.ID.String()+"/persons", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("LIST статус = %d: %s", rec.Code, rec.Body.String())
	}
	var list struct {
		Persons []Person `json:"persons"`
		Total   int      `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("разобрать список: %v", err)
	}
	if list.Total != 1 || len(list.Persons) != 1 || list.Persons[0].ID != created.ID {
		t.Errorf("список = %+v", list)
	}

	if rec := do(uuid.Nil, http.MethodGet, "/api/v1/persons/"+created.ID.String(), ""); rec.Code != http.StatusUnauthorized {
		t.Errorf("без пользователя статус = %d, хотим 401", rec.Code)
	}
	if rec := do(viewer, http.MethodPost, "/api/v1/trees/"+tree.ID.String()+"/persons", createBody); rec.Code != http.StatusForbidden {
		t.Errorf("viewer создаёт персону: статус = %d, хотим 403", rec.Code)
	}
	if rec := do(stranger, http.MethodGet, "/api/v1/persons/"+created.ID.String(), ""); rec.Code != http.StatusNotFound {
		t.Errorf("посторонний читает персону: статус = %d, хотим 404", rec.Code)
	}
}

// failingRecorder изображает недоступный журнал изменений.
type failingRecorder struct{}

func (failingRecorder) Record(context.Context, pgx.Tx, revision.Entry) error {
	return errors.New("журнал изменений недоступен")
}

// TestServiceWithoutHistoryIntegration проверяет, что nil-журнал допустим и
// операции не пишут строк revision.
func TestServiceWithoutHistoryIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	tree := f.tree(owner, "Без истории")

	svc := NewService(f.pool, f.trees, nil)
	p, err := svc.Create(f.t.Context(), owner, tree.ID, validInput("Пётр"))
	if err != nil {
		t.Fatalf("Create без журнала: %v", err)
	}
	notes := "правка"
	if _, err := svc.Update(f.t.Context(), owner, p.ID, UpdatePatch{Notes: &notes}); err != nil {
		t.Fatalf("Update без журнала: %v", err)
	}
	if err := svc.Delete(f.t.Context(), owner, p.ID); err != nil {
		t.Fatalf("Delete без журнала: %v", err)
	}

	var count int
	err = f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM revision
WHERE tree_id = $1 AND entity_type IN ('person', 'person_name')`, tree.ID).Scan(&count)
	if err != nil {
		t.Fatalf("посчитать историю: %v", err)
	}
	if count != 0 {
		t.Errorf("строк истории без журнала = %d, хотим 0", count)
	}
}

// TestServiceHistoryFailureRollsBackIntegration проверяет, что сбой записи
// истории откатывает бизнес-операцию, а не оставляет половину данных.
func TestServiceHistoryFailureRollsBackIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	tree := f.tree(owner, "Сбой истории")

	svc := NewService(f.pool, f.trees, failingRecorder{})
	_, err := svc.Create(f.t.Context(), owner, tree.ID, validInput("Пётр"))
	if err == nil {
		t.Fatal("Create со сломанным журналом не вернул ошибку")
	}

	var count int
	err = f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM person WHERE tree_id = $1`, tree.ID).Scan(&count)
	if err != nil {
		t.Fatalf("посчитать персон: %v", err)
	}
	if count != 0 {
		t.Errorf("после отката персон = %d, хотим 0", count)
	}
}
