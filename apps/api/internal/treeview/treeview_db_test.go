package treeview

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/family"
	"github.com/HORHI-Inc/linorian/apps/api/internal/person"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbFixture готовит пул, сервис treeview и сервисы-источники данных на
// реальной PostgreSQL. Без DATABASE_URL тесты пропускаются: гейт не требует
// базы, а интеграционная проверка не выдаёт себя за выполненную. Если таблиц
// EP-005 ещё нет, тесты тоже пропускаются с явной причиной.
type dbFixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	service *Service

	trees   *trees.Service
	persons *person.Service
	family  *family.Service

	users   []uuid.UUID
	treeIDs []uuid.UUID
}

// newDBFixture подключается к базе из DATABASE_URL и проверяет схему.
func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — интеграционные тесты treeview пропущены")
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

	tables := []string{
		"app_user", "tree", "tree_member",
		"person", "person_name", "date_expression",
		"family_union", "family_partner", "parent_child_link",
		"revision",
	}
	for _, table := range tables {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil {
			pool.Close()
			t.Fatalf("проверить таблицу %s: %v", table, err)
		}
		if !exists {
			pool.Close()
			t.Skipf("таблицы %s нет: миграции 00006–00009 не применены — интеграционные тесты treeview пропущены", table)
		}
	}

	var trgm bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_extension WHERE extname = 'pg_trgm')`).Scan(&trgm); err != nil {
		pool.Close()
		t.Fatalf("проверить pg_trgm: %v", err)
	}
	if !trgm {
		pool.Close()
		t.Skip("расширение pg_trgm не установлено — поиск treeview пропущен")
	}

	treeService := trees.NewService(pool)
	f := &dbFixture{
		t:       t,
		pool:    pool,
		service: NewService(pool, treeService),
		trees:   treeService,
		persons: person.NewService(pool, treeService, revision.New(pool)),
		family:  family.NewService(pool, treeService, revision.New(pool)),
	}
	t.Cleanup(f.cleanup)
	return f
}

// cleanup удаляет созданные тестом доменные строки и деревья. Revision не
// имеет внешних ключей, поэтому чистится явно; порядок удаления — от зависимых
// таблиц к деревьям и пользователям.
func (f *dbFixture) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	for _, treeID := range f.treeIDs {
		_, _ = f.pool.Exec(ctx, `DELETE FROM revision WHERE tree_id = $1`, treeID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM parent_child_link WHERE tree_id = $1`, treeID)
		_, _ = f.pool.Exec(ctx, `
DELETE FROM family_partner
WHERE union_id IN (SELECT id FROM family_union WHERE tree_id = $1)`, treeID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM family_union WHERE tree_id = $1`, treeID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM person_name WHERE tree_id = $1`, treeID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM person WHERE tree_id = $1`, treeID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM date_expression WHERE tree_id = $1`, treeID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree_member WHERE tree_id = $1`, treeID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree WHERE id = $1`, treeID)
	}
	for _, userID := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM security_audit_event WHERE actor_user_id = $1`, userID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM app_user WHERE id = $1`, userID)
	}
	f.pool.Close()
}

// user создаёт тестовую учётную запись с уникальным email.
func (f *dbFixture) user() uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO app_user (id, email, display_name) VALUES ($1, $2, $3)`,
		id, "treeview-test-"+id.String()+"@example.invalid", "Тест")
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

// newPerson создаёт персону с одним именем.
func (f *dbFixture) newPerson(actor, treeID uuid.UUID, given, surname string) person.Person {
	f.t.Helper()
	return f.newPersonSex(actor, treeID, given, surname, "unknown")
}

// newPersonSex создаёт персону с заданным полом.
func (f *dbFixture) newPersonSex(actor, treeID uuid.UUID, given, surname, sex string) person.Person {
	f.t.Helper()
	p, err := f.persons.Create(f.t.Context(), actor, treeID, person.CreateInput{
		Name:         person.NameInput{Given: given, Surname: surname},
		Sex:          sex,
		LivingStatus: "deceased",
	})
	if err != nil {
		f.t.Fatalf("создать персону %q %q: %v", given, surname, err)
	}
	return p
}

// addName добавляет персоне вариант имени.
func (f *dbFixture) addName(actor, personID uuid.UUID, given, surname string) person.Name {
	f.t.Helper()
	name, err := f.persons.AddName(f.t.Context(), actor, personID, person.NameInput{
		Kind: "alias", Given: given, Surname: surname,
	})
	if err != nil {
		f.t.Fatalf("добавить имя %q %q: %v", given, surname, err)
	}
	return name
}

// link создаёт связь родитель–ребёнок.
func (f *dbFixture) link(actor, treeID, parentID, childID uuid.UUID) {
	f.t.Helper()
	if _, err := f.family.CreateLink(f.t.Context(), actor, treeID, family.LinkInput{
		ParentID: parentID, ChildID: childID, Kind: "biological", Certainty: "confirmed",
	}); err != nil {
		f.t.Fatalf("создать связь %v → %v: %v", parentID, childID, err)
	}
}

// union создаёт союз с партнёрами.
func (f *dbFixture) union(actor, treeID uuid.UUID, partners ...uuid.UUID) family.Union {
	f.t.Helper()
	list := make([]family.PartnerInput, 0, len(partners))
	for _, id := range partners {
		list = append(list, family.PartnerInput{PersonID: id, Role: "partner"})
	}
	created, err := f.family.CreateUnion(f.t.Context(), actor, treeID, family.UnionInput{
		Kind: "marriage", Status: "current",
	}, list)
	if err != nil {
		f.t.Fatalf("создать союз %v: %v", partners, err)
	}
	return created
}

// nodeIDs возвращает множество идентификаторов узлов графа.
func nodeIDs(graph Graph) map[uuid.UUID]bool {
	ids := make(map[uuid.UUID]bool, len(graph.Nodes))
	for _, node := range graph.Nodes {
		ids[node.PersonID] = true
	}
	return ids
}

// hasNode сообщает, есть ли персона среди узлов.
func hasNode(graph Graph, id uuid.UUID) bool {
	return nodeIDs(graph)[id]
}

// hasEdge проверяет ребро; для partner направление не важно.
func hasEdge(graph Graph, kind string, a, b uuid.UUID) bool {
	for _, edge := range graph.Edges {
		if edge.Kind != kind {
			continue
		}
		if edge.From == a && edge.To == b {
			return true
		}
		if kind == EdgeKindPartner && edge.From == b && edge.To == a {
			return true
		}
	}
	return false
}

// edgeKindCount считает рёбра указанного вида.
func edgeKindCount(graph Graph, kind string) int {
	count := 0
	for _, edge := range graph.Edges {
		if edge.Kind == kind {
			count++
		}
	}
	return count
}

// TestSearchIntegration проверяет поиск по регистру, кириллице, латинице,
// вариантам имени, лимитам, удалённым персонам и изоляции деревьев.
func TestSearchIntegration(t *testing.T) {
	f := newDBFixture(t)
	ctx := f.t.Context()
	owner := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Поиск")
	f.addMember(tree.ID, viewer, authz.RoleViewer)

	ivan := f.newPerson(owner, tree.ID, "Иван", "Романов")
	petr := f.newPerson(owner, tree.ID, "Пётр", "Романов")
	latin := f.newPerson(owner, tree.ID, "Ivan", "Petrov")
	nikolai := f.newPerson(owner, tree.ID, "Николай", "Романов")
	alias := f.addName(owner, nikolai.ID, "Nikolai", "Romanov")

	// Второе дерево: его персоны не должны попадать в поиск по первому.
	otherTree := f.tree(owner, "Чужое")
	f.newPerson(owner, otherTree.ID, "Семён", "Романов")

	t.Run("регистр и кириллица", func(t *testing.T) {
		hits, err := f.service.Search(ctx, viewer, tree.ID, "  РОМАНОВ ", 10)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		ids := map[uuid.UUID]Hit{}
		for _, hit := range hits {
			ids[hit.PersonID] = hit
		}
		if _, ok := ids[ivan.ID]; !ok {
			t.Fatalf("Иван Романов не найден: %+v", hits)
		}
		if _, ok := ids[petr.ID]; !ok {
			t.Fatalf("Пётр Романов не найден: %+v", hits)
		}
		for _, hit := range hits {
			if hit.Score <= 0 || hit.Score > 1 {
				t.Fatalf("score = %v, хотим (0, 1]: %+v", hit.Score, hit)
			}
			if hit.NameID == uuid.Nil || hit.Display == "" {
				t.Fatalf("неполный результат: %+v", hit)
			}
		}
	})

	t.Run("латиница", func(t *testing.T) {
		hits, err := f.service.Search(ctx, viewer, tree.ID, "IVAN", 10)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(hits) == 0 || hits[0].PersonID != latin.ID {
			t.Fatalf("латинское имя не найдено: %+v", hits)
		}
		if hits[0].Display != "Ivan Petrov" {
			t.Fatalf("display = %q, хотим %q", hits[0].Display, "Ivan Petrov")
		}
	})

	t.Run("вариант имени", func(t *testing.T) {
		hits, err := f.service.Search(ctx, owner, tree.ID, "romanov", 10)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(hits) != 1 {
			t.Fatalf("совпадений = %d, хотим 1: %+v", len(hits), hits)
		}
		if hits[0].PersonID != nikolai.ID || hits[0].NameID != alias.ID {
			t.Fatalf("найдено не то имя: %+v, alias %v", hits[0], alias.ID)
		}
		if hits[0].Display != "Nikolai Romanov" {
			t.Fatalf("display = %q", hits[0].Display)
		}
	})

	t.Run("одна строка на персону", func(t *testing.T) {
		// У Николы два совпадающих имени (русское и латинское) при запросе
		// по фамилии; персона должна встретиться один раз.
		hits, err := f.service.Search(ctx, owner, tree.ID, "романов", 10)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		seen := map[uuid.UUID]int{}
		for _, hit := range hits {
			seen[hit.PersonID]++
		}
		for id, count := range seen {
			if count != 1 {
				t.Fatalf("персона %v встречается %d раза", id, count)
			}
		}
	})

	t.Run("лимит", func(t *testing.T) {
		hits, err := f.service.Search(ctx, owner, tree.ID, "романов", 1)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(hits) != 1 {
			t.Fatalf("строк = %d, хотим 1", len(hits))
		}
	})

	t.Run("сортировка по score", func(t *testing.T) {
		hits, err := f.service.Search(ctx, owner, tree.ID, "романов", 50)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		for i := 1; i < len(hits); i++ {
			if hits[i-1].Score < hits[i].Score {
				t.Fatalf("порядок score нарушен: %v < %v", hits[i-1].Score, hits[i].Score)
			}
		}
	})

	t.Run("пустой запрос", func(t *testing.T) {
		if _, err := f.service.Search(ctx, owner, tree.ID, "   ", 10); !errors.Is(err, ErrValidation) {
			t.Fatalf("пустой запрос = %v, хотим ErrValidation", err)
		}
	})

	t.Run("чужая роль", func(t *testing.T) {
		if _, err := f.service.Search(ctx, stranger, tree.ID, "романов", 10); !errors.Is(err, ErrNotFound) {
			t.Fatalf("чужая роль = %v, хотим ErrNotFound", err)
		}
	})

	t.Run("изоляция деревьев", func(t *testing.T) {
		hits, err := f.service.Search(ctx, owner, tree.ID, "семен", 10)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		if len(hits) != 0 {
			t.Fatalf("поиск вернул персону другого дерева: %+v", hits)
		}
	})

	t.Run("удалённая персона", func(t *testing.T) {
		if err := f.persons.Delete(ctx, owner, petr.ID); err != nil {
			t.Fatalf("удалить персону: %v", err)
		}
		hits, err := f.service.Search(ctx, owner, tree.ID, "романов", 50)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		for _, hit := range hits {
			if hit.PersonID == petr.ID {
				t.Fatalf("удалённая персона в поиске: %+v", hit)
			}
		}
	})
}
