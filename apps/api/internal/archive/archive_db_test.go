package archive

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbFixture готовит пул, сервис деревьев и сервис архивов на реальной
// PostgreSQL. Без DATABASE_URL тесты пропускаются: гейт не требует базы, а
// интеграционная проверка не выдаёт себя за выполненную.
type dbFixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	trees   *trees.Service
	service *Service
	users   []uuid.UUID
	treeIDs []uuid.UUID
}

// archiveTables — таблицы, без которых DB-тесты архива не имеют смысла.
var archiveTables = []string{
	"tree", "tree_member", "app_user",
	"person", "person_name", "family_union", "family_partner",
	"parent_child_link", "genealogy_event", "event_participant",
	"date_expression", "revision",
}

// newDBFixture подключается к базе из DATABASE_URL и пропускает тесты, если
// переменная не задана или миграции ядра генеалогии ещё не применены.
func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — DB-тесты архива пропущены")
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

	for _, table := range archiveTables {
		var exists bool
		err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists)
		if err != nil {
			pool.Close()
			t.Fatalf("проверить таблицу %s: %v", table, err)
		}
		if !exists {
			pool.Close()
			t.Skipf("таблицы %s нет — миграции EP-005 ещё не применены, DB-тесты архива пропущены", table)
		}
	}

	f := &dbFixture{
		t:       t,
		pool:    pool,
		trees:   trees.NewService(pool),
		service: NewService(pool, trees.NewService(pool)),
	}
	t.Cleanup(f.cleanup)
	return f
}

// cleanup удаляет созданные деревья (каскад уносит доменные сущности) и
// пользователей. revision внешних ключей не имеет, поэтому чистится явно.
func (f *dbFixture) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for _, id := range f.treeIDs {
		_, _ = f.pool.Exec(ctx, `DELETE FROM revision WHERE tree_id = $1`, id)
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree WHERE id = $1`, id)
	}
	for _, id := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM revision WHERE actor_user_id = $1`, id)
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
		id, "archive-test-"+id.String()+"@example.invalid", "Тест архива")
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
		f.t.Fatalf("добавить участника %s с ролью %q: %v", userID, role, err)
	}
}

// count считает строки таблицы в границах дерева. Имена таблиц — константы
// теста, поэтому подстановка в SQL безопасна.
func (f *dbFixture) count(table string, treeID uuid.UUID) int {
	f.t.Helper()
	var count int
	err := f.pool.QueryRow(f.t.Context(),
		fmt.Sprintf(`SELECT count(*) FROM %s WHERE tree_id = $1`, table), treeID).Scan(&count)
	if err != nil {
		f.t.Fatalf("посчитать строки %s: %v", table, err)
	}
	return count
}

// ids читает идентификаторы сущностей дерева по таблице с колонкой id.
func (f *dbFixture) ids(table string, treeID uuid.UUID) map[uuid.UUID]struct{} {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(),
		fmt.Sprintf(`SELECT id FROM %s WHERE tree_id = $1`, table), treeID)
	if err != nil {
		f.t.Fatalf("прочитать id из %s: %v", table, err)
	}
	defer rows.Close()

	result := make(map[uuid.UUID]struct{})
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			f.t.Fatalf("разобрать id из %s: %v", table, err)
		}
		result[id] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		f.t.Fatalf("прочитать id из %s: %v", table, err)
	}
	return result
}

// seedTree записывает в дерево полный набор доменных сущностей, возвращая
// архив, который экспорт обязан вернуть. Дополнительно в базу добавляются
// мягко удалённые персона, союз и осиротевшая дата: в архив они попадать не
// должны.
func (f *dbFixture) seedTree(treeID uuid.UUID) Archive {
	f.t.Helper()

	a := sampleArchive()
	prepared, err := prepareArchive(a)
	if err != nil {
		f.t.Fatalf("подготовить архив для засева: %v", err)
	}

	tx, err := f.pool.Begin(f.t.Context())
	if err != nil {
		f.t.Fatalf("начать транзакцию засева: %v", err)
	}
	defer func() { _ = tx.Rollback(f.t.Context()) }()

	snap := snapshotFromArchive(prepared)
	if err := insertSnapshot(f.t.Context(), tx, treeID, &snap); err != nil {
		f.t.Fatalf("записать сущности дерева: %v", err)
	}

	// Мягко удалённая персона с именем: export не должен её воскрешать.
	ghost := uuid.New()
	if _, err := tx.Exec(f.t.Context(), `
INSERT INTO person (id, tree_id, sex, living_status, visibility, deleted_at)
VALUES ($1, $2, 'unknown', 'unknown', 'private', now())`, ghost, treeID); err != nil {
		f.t.Fatalf("добавить удалённую персону: %v", err)
	}
	if _, err := tx.Exec(f.t.Context(), `
INSERT INTO person_name (id, tree_id, person_id, kind, given, full_text)
VALUES ($1, $2, $3, 'birth', 'Призрак', 'призрак')`, uuid.New(), treeID, ghost); err != nil {
		f.t.Fatalf("добавить имя удалённой персоны: %v", err)
	}

	// Мягко удалённый союз: в архив не попадает.
	if _, err := tx.Exec(f.t.Context(), `
INSERT INTO family_union (id, tree_id, kind, status, deleted_at)
VALUES ($1, $2, 'marriage', 'unknown', now())`, uuid.New(), treeID); err != nil {
		f.t.Fatalf("добавить удалённый союз: %v", err)
	}

	// Дата, на которую никто не ссылается: в архив не попадает.
	orphan := time.Date(1700, time.January, 1, 0, 0, 0, 0, time.UTC)
	if _, err := tx.Exec(f.t.Context(), `
INSERT INTO date_expression (id, tree_id, raw_text, calendar, precision, qualifier, earliest_date, latest_date)
VALUES ($1, $2, '1700', 'gregorian', 'year', 'exact', $3, $4)`,
		uuid.New(), treeID, orphan, orphan); err != nil {
		f.t.Fatalf("добавить осиротевшую дату: %v", err)
	}

	if err := tx.Commit(f.t.Context()); err != nil {
		f.t.Fatalf("зафиксировать засев: %v", err)
	}
	return prepared
}

// TestExportFullTreeDB проверяет, что экспорт отдаёт все живые сущности дерева
// и не отдаёт мягко удалённые и осиротевшие записи.
func TestExportFullTreeDB(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	tree := f.tree(owner, "Романовы")
	want := f.seedTree(tree.ID)

	editor := f.user()
	f.addMember(tree.ID, editor, authz.RoleEditor)

	got, err := f.service.Export(f.t.Context(), editor, tree.ID)
	if err != nil {
		t.Fatalf("экспорт дерева редактором: %v", err)
	}
	if got.SchemaVersion != FormatVersion {
		t.Errorf("schemaVersion: получили %d, хотим %d", got.SchemaVersion, FormatVersion)
	}
	if got.ExportedAt.IsZero() || got.ExportedAt.Location() != time.UTC {
		t.Errorf("exportedAt: получили %v, хотим заполненное время UTC", got.ExportedAt)
	}
	if got.Tree != want.Tree {
		t.Errorf("параметры дерева: получили %+v, хотим %+v", got.Tree, want.Tree)
	}

	assertSameArchiveContent(t, want, got)
	assertSameIDs(t, want, got)

	// Мягко удалённые и осиротевшие записи не попадают в архив: количество
	// строк в архиве совпадает с числом живых сущностей исходного набора.
	if gotCount := len(got.Persons); gotCount != len(want.Persons) {
		t.Errorf("персон в архиве: получили %d, хотим %d (удалённая не должна попадать)",
			gotCount, len(want.Persons))
	}
	if gotCount := len(got.Dates); gotCount != len(want.Dates) {
		t.Errorf("дат в архиве: получили %d, хотим %d (осиротевшая не должна попадать)",
			gotCount, len(want.Dates))
	}
	if gotCount := len(got.Names); gotCount != len(want.Names) {
		t.Errorf("имён в архиве: получили %d, хотим %d (имя удалённой персоны не должно попадать)",
			gotCount, len(want.Names))
	}
	if gotCount := len(got.Unions); gotCount != len(want.Unions) {
		t.Errorf("союзов в архиве: получили %d, хотим %d (удалённый союз не должен попадать)",
			gotCount, len(want.Unions))
	}

	// Исходные идентификаторы сохраняются: архив ссылается на них.
	personIDs := make(map[uuid.UUID]struct{}, len(got.Persons))
	for _, person := range got.Persons {
		personIDs[person.ID] = struct{}{}
	}
	for _, person := range want.Persons {
		if _, ok := personIDs[person.ID]; !ok {
			t.Errorf("в экспорте нет персоны %s", person.ID)
		}
	}
}

// TestExportAccessDB проверяет матрицу доступа к экспорту на реальных ролях.
func TestExportAccessDB(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	tree := f.tree(owner, "Романовы")
	f.seedTree(tree.ID)
	stranger := f.user()
	viewer := f.user()
	f.addMember(tree.ID, viewer, authz.RoleViewer)
	researcher := f.user()
	f.addMember(tree.ID, researcher, authz.RoleResearcher)

	if _, err := f.service.Export(f.t.Context(), owner, tree.ID); err != nil {
		t.Errorf("владелец не смог экспортировать дерево: %v", err)
	}
	if _, err := f.service.Export(f.t.Context(), viewer, tree.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("просмотрщик: получили %v, хотим ErrForbidden", err)
	}
	if _, err := f.service.Export(f.t.Context(), researcher, tree.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("исследователь: получили %v, хотим ErrForbidden", err)
	}
	if _, err := f.service.Export(f.t.Context(), stranger, tree.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("посторонний: получили %v, хотим ErrNotFound", err)
	}
	if _, err := f.service.Export(f.t.Context(), owner, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Errorf("несуществующее дерево: получили %v, хотим ErrNotFound", err)
	}
}

// TestImportCreatesNewTreeDB проверяет, что импорт создаёт новое дерево
// текущего пользователя с новыми идентификаторами, участником tree_admin и
// записью revision о создании дерева.
func TestImportCreatesNewTreeDB(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	tree := f.tree(owner, "Романовы")
	f.seedTree(tree.ID)

	exported, err := f.service.Export(f.t.Context(), owner, tree.ID)
	if err != nil {
		t.Fatalf("экспорт исходного дерева: %v", err)
	}

	importer := f.user()
	created, stats, err := f.service.Import(f.t.Context(), importer, exported)
	if err != nil {
		t.Fatalf("импорт архива: %v", err)
	}
	f.treeIDs = append(f.treeIDs, created.ID)

	if created.ID == tree.ID {
		t.Error("импорт переиспользовал идентификатор исходного дерева")
	}
	if created.OwnerUserID != importer {
		t.Errorf("владелец нового дерева: получили %s, хотим %s", created.OwnerUserID, importer)
	}
	if created.Name != exported.Tree.Name || created.Visibility != exported.Tree.Visibility {
		t.Errorf("параметры нового дерева: получили %+v, хотим %+v", created, exported.Tree)
	}
	wantStats := ImportStats{
		Persons: len(exported.Persons),
		Unions:  len(exported.Unions),
		Links:   len(exported.Links),
		Events:  len(exported.Events),
	}
	if stats != wantStats {
		t.Errorf("статистика импорта: получили %+v, хотим %+v", stats, wantStats)
	}

	// Все сущности перенесены в новое дерево.
	for _, table := range []string{"person", "person_name", "family_union",
		"parent_child_link", "genealogy_event", "date_expression"} {
		if got := f.count(table, created.ID); got == 0 {
			t.Errorf("в новом дереве нет строк %s", table)
		}
	}

	// Идентификаторы сущностей новые и не пересекаются с исходными.
	oldIDs := allArchiveIDs(exported)
	for _, table := range []string{"person", "person_name", "family_union",
		"parent_child_link", "genealogy_event", "date_expression"} {
		for id := range f.ids(table, created.ID) {
			if _, overlap := oldIDs[id]; overlap {
				t.Errorf("%s: импорт переиспользовал исходный id %s", table, id)
			}
		}
	}

	// Импортировавший стал tree_admin.
	var role string
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT role FROM tree_member WHERE tree_id = $1 AND user_id = $2`,
		created.ID, importer).Scan(&role); err != nil {
		t.Fatalf("роль создателя в новом дереве: %v", err)
	}
	if role != authz.RoleTreeAdmin.String() {
		t.Errorf("роль создателя: получили %q, хотим tree_admin", role)
	}

	// Создание дерева записано в журнал изменений.
	var revisions int
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM revision
WHERE tree_id = $1 AND entity_type = 'tree' AND entity_id = $1 AND action = 'create'`,
		created.ID).Scan(&revisions); err != nil {
		t.Fatalf("проверить revision: %v", err)
	}
	if revisions != 1 {
		t.Errorf("revision create для дерева: получили %d, хотим 1", revisions)
	}

	// Исходное дерево не изменилось: живых персон по-прежнему столько же.
	var liveAfter int
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM person WHERE tree_id = $1 AND deleted_at IS NULL`,
		tree.ID).Scan(&liveAfter); err != nil {
		t.Fatalf("посчитать живых персон исходного дерева: %v", err)
	}
	if liveAfter != len(exported.Persons) {
		t.Errorf("исходное дерево после импорта: живых персон %d, было %d", liveAfter, len(exported.Persons))
	}
}

// TestRoundTripDB проверяет полный круг на PostgreSQL: экспорт → импорт →
// экспорт. Содержимое архивов должно совпасть с точностью до идентификаторов.
func TestRoundTripDB(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	tree := f.tree(owner, "Романовы")
	f.seedTree(tree.ID)

	first, err := f.service.Export(f.t.Context(), owner, tree.ID)
	if err != nil {
		t.Fatalf("первый экспорт: %v", err)
	}

	importer := f.user()
	imported, stats, err := f.service.Import(f.t.Context(), importer, first)
	if err != nil {
		t.Fatalf("импорт: %v", err)
	}
	f.treeIDs = append(f.treeIDs, imported.ID)

	second, err := f.service.Export(f.t.Context(), importer, imported.ID)
	if err != nil {
		t.Fatalf("второй экспорт: %v", err)
	}

	if second.Tree != first.Tree {
		t.Errorf("дерево после круга: получили %+v, хотим %+v", second.Tree, first.Tree)
	}
	assertSameArchiveContent(t, first, second)

	if stats.Persons != len(first.Persons) || stats.Unions != len(first.Unions) ||
		stats.Links != len(first.Links) || stats.Events != len(first.Events) {
		t.Errorf("статистика импорта не совпала с архивом: %+v при %d/%d/%d/%d",
			stats, len(first.Persons), len(first.Unions), len(first.Links), len(first.Events))
	}
}

// TestImportInvalidArchiveDB проверяет, что битый архив отклоняется до
// создания дерева и не оставляет следов.
func TestImportInvalidArchiveDB(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	tree := f.tree(owner, "Романовы")
	f.seedTree(tree.ID)

	exported, err := f.service.Export(f.t.Context(), owner, tree.ID)
	if err != nil {
		t.Fatalf("экспорт: %v", err)
	}
	exported.Links[0].ParentID = uuid.New()

	importer := f.user()
	var treesBefore int
	if err := f.pool.QueryRow(f.t.Context(),
		`SELECT count(*) FROM tree WHERE owner_user_id = $1`, importer).Scan(&treesBefore); err != nil {
		t.Fatalf("посчитать деревья до импорта: %v", err)
	}

	if _, _, err := f.service.Import(f.t.Context(), importer, exported); !errors.Is(err, ErrValidation) {
		t.Fatalf("битый архив: получили %v, хотим ErrValidation", err)
	}

	var treesAfter int
	if err := f.pool.QueryRow(f.t.Context(),
		`SELECT count(*) FROM tree WHERE owner_user_id = $1`, importer).Scan(&treesAfter); err != nil {
		t.Fatalf("посчитать деревья после импорта: %v", err)
	}
	if treesAfter != treesBefore {
		t.Errorf("после отклонённого импорта деревьев стало %d вместо %d", treesAfter, treesBefore)
	}
}

// assertSameArchiveContent сравнивает архивы без учёта идентификаторов.
func assertSameArchiveContent(t *testing.T, want, got Archive) {
	t.Helper()
	wantPrint := archiveFingerprint(t, want)
	gotPrint := archiveFingerprint(t, got)
	if len(wantPrint) != len(gotPrint) {
		t.Fatalf("размер содержимого архива: получили %d, хотим %d", len(gotPrint), len(wantPrint))
	}
	for i := range wantPrint {
		if wantPrint[i] != gotPrint[i] {
			t.Errorf("строка %d архива:\nполучили %s\nхотим    %s", i, gotPrint[i], wantPrint[i])
		}
	}
}

// assertSameIDs проверяет, что экспорт сохранил исходные идентификаторы.
func assertSameIDs(t *testing.T, want, got Archive) {
	t.Helper()
	compare := func(kind string, wantIDs, gotIDs map[uuid.UUID]struct{}) {
		if len(wantIDs) != len(gotIDs) {
			t.Errorf("%s: получили %d id, хотим %d", kind, len(gotIDs), len(wantIDs))
			return
		}
		for id := range wantIDs {
			if _, ok := gotIDs[id]; !ok {
				t.Errorf("%s: потерян исходный id %s", kind, id)
			}
		}
	}
	compare("person", personsIDs(want), personsIDs(got))
	compare("name", namesIDs(want), namesIDs(got))
	compare("union", unionsIDs(want), unionsIDs(got))
	compare("link", linksIDs(want), linksIDs(got))
	compare("event", eventsIDs(want), eventsIDs(got))
	compare("date", datesIDs(want), datesIDs(got))
}

// personsIDs собирает идентификаторы персон.
func personsIDs(a Archive) map[uuid.UUID]struct{} {
	ids := make(map[uuid.UUID]struct{}, len(a.Persons))
	for _, p := range a.Persons {
		ids[p.ID] = struct{}{}
	}
	return ids
}

// namesIDs собирает идентификаторы имён.
func namesIDs(a Archive) map[uuid.UUID]struct{} {
	ids := make(map[uuid.UUID]struct{}, len(a.Names))
	for _, n := range a.Names {
		ids[n.ID] = struct{}{}
	}
	return ids
}

// unionsIDs собирает идентификаторы союзов.
func unionsIDs(a Archive) map[uuid.UUID]struct{} {
	ids := make(map[uuid.UUID]struct{}, len(a.Unions))
	for _, u := range a.Unions {
		ids[u.ID] = struct{}{}
	}
	return ids
}

// linksIDs собирает идентификаторы связей.
func linksIDs(a Archive) map[uuid.UUID]struct{} {
	ids := make(map[uuid.UUID]struct{}, len(a.Links))
	for _, l := range a.Links {
		ids[l.ID] = struct{}{}
	}
	return ids
}

// eventsIDs собирает идентификаторы событий.
func eventsIDs(a Archive) map[uuid.UUID]struct{} {
	ids := make(map[uuid.UUID]struct{}, len(a.Events))
	for _, e := range a.Events {
		ids[e.ID] = struct{}{}
	}
	return ids
}

// datesIDs собирает идентификаторы дат.
func datesIDs(a Archive) map[uuid.UUID]struct{} {
	ids := make(map[uuid.UUID]struct{}, len(a.Dates))
	for _, d := range a.Dates {
		ids[d.ID] = struct{}{}
	}
	return ids
}

// allArchiveIDs собирает все идентификаторы архива — для проверки, что импорт
// не переиспользовал ни один исходный id.
func allArchiveIDs(a Archive) map[uuid.UUID]struct{} {
	all := make(map[uuid.UUID]struct{})
	for _, set := range []map[uuid.UUID]struct{}{
		personsIDs(a), namesIDs(a), unionsIDs(a),
		linksIDs(a), eventsIDs(a), datesIDs(a),
	} {
		for id := range set {
			all[id] = struct{}{}
		}
	}
	return all
}
