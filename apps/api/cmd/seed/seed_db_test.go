package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/archive"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// seedDBTables — таблицы, без которых сквозной DB-тест seed не имеет смысла.
// Тест пропускается, пока миграции ядра генеалогии не применены: гейт не
// требует PostgreSQL, а интеграционная проверка не выдаёт себя за выполненную.
var seedDBTables = []string{
	"app_user", "tree", "tree_member",
	"person", "person_name", "family_union", "family_partner",
	"parent_child_link", "date_expression", "genealogy_event",
	"event_participant", "revision",
}

// TestSeedAgainstDatabase — сквозная проверка на реальной PostgreSQL: первый
// запуск создаёт пользователя и дерево, повторный без -force отказывается, с
// -force создаёт второе дерево. Без DATABASE_URL тест пропускается.
func TestSeedAgainstDatabase(t *testing.T) {
	dsn := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — DB-тест seed пропущен")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatalf("подключиться к базе: %v", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		t.Fatalf("база из DATABASE_URL недоступна: %v", err)
	}

	for _, table := range seedDBTables {
		var exists bool
		err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists)
		if err != nil {
			pool.Close()
			t.Fatalf("проверить таблицу %s: %v", table, err)
		}
		if !exists {
			pool.Close()
			t.Skipf("таблицы %s нет — миграции EP-005 ещё не применены, DB-тест seed пропущен", table)
		}
	}

	email := "seed-test-" + uuid.NewString() + "@example.invalid"
	// Имя дерева уникально для запуска: уборка удаляет только созданные деревья,
	// а совпадение с деревом другого прогона не должно влиять на идемпотентность.
	treeName := "Романовы-тест-" + uuid.NewString()[:8]
	var treeIDs []uuid.UUID
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cleanupCancel()
		for _, id := range treeIDs {
			// revision внешних ключей не имеет, поэтому чистится явно.
			_, _ = pool.Exec(cleanupCtx, `DELETE FROM revision WHERE tree_id = $1`, id)
			_, _ = pool.Exec(cleanupCtx, `DELETE FROM tree WHERE id = $1`, id)
		}
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM app_user WHERE lower(email) = lower($1)`, email)
		pool.Close()
	})

	treeService := trees.NewService(pool)
	deps := dependencies{
		users:    newPGUsers(pool),
		trees:    newPGTrees(pool),
		importer: archive.NewService(pool, treeService),
	}
	opts := options{
		archivePath: demoFixturePath(t),
		email:       email,
		password:    "correct horse battery",
		treeName:    treeName,
	}

	first, err := run(ctx, opts, deps)
	if err != nil {
		t.Fatalf("первый запуск seed: %v", err)
	}
	treeIDs = append(treeIDs, first.Tree.ID)

	if !first.UserCreated {
		t.Error("первый запуск не создал пользователя")
	}
	if first.Tree.Name != treeName {
		t.Errorf("имя дерева %q, хотим %q", first.Tree.Name, treeName)
	}
	if first.Stats.Persons != 40 || first.Stats.Unions != 15 ||
		first.Stats.Links != 46 || first.Stats.Events != 80 {
		t.Errorf("статистика первого импорта: %+v", first.Stats)
	}

	var stored struct {
		Persons      int
		Names        int
		Unions       int
		Partners     int
		Links        int
		Events       int
		Participants int
		Dates        int
	}
	err = pool.QueryRow(ctx, `
SELECT
    (SELECT count(*) FROM person WHERE tree_id = $1),
    (SELECT count(*) FROM person_name WHERE tree_id = $1),
    (SELECT count(*) FROM family_union WHERE tree_id = $1),
    (SELECT count(*) FROM family_partner fp
        JOIN family_union fu ON fu.id = fp.union_id
        WHERE fu.tree_id = $1),
    (SELECT count(*) FROM parent_child_link WHERE tree_id = $1),
    (SELECT count(*) FROM genealogy_event WHERE tree_id = $1),
    (SELECT count(*) FROM event_participant ep
        JOIN genealogy_event ge ON ge.id = ep.event_id
        WHERE ge.tree_id = $1),
    (SELECT count(*) FROM date_expression WHERE tree_id = $1)`,
		first.Tree.ID).
		Scan(&stored.Persons, &stored.Names, &stored.Unions, &stored.Partners,
			&stored.Links, &stored.Events, &stored.Participants, &stored.Dates)
	if err != nil {
		t.Fatalf("посчитать сущности дерева: %v", err)
	}
	want := struct {
		Persons      int
		Names        int
		Unions       int
		Partners     int
		Links        int
		Events       int
		Participants int
		Dates        int
	}{40, 62, 15, 30, 46, 80, 80, 95}
	if stored != want {
		t.Errorf("в базе %+v, хотим %+v", stored, want)
	}

	// Повторный запуск без -force: понятная ошибка, число деревьев не растёт.
	_, err = run(ctx, opts, deps)
	if err == nil {
		t.Fatal("повторный запуск без -force не отказал")
	}
	if !strings.Contains(err.Error(), "уже есть") || !strings.Contains(err.Error(), "-force") {
		t.Errorf("ошибка повторного запуска %q не объясняет причину и не подсказывает -force", err)
	}
	if got := countTrees(t, ctx, pool, first.User.ID); got != 1 {
		t.Errorf("после отказа деревьев %d, хотим одно", got)
	}

	// С -force создаётся ещё одно дерево; первое остаётся на месте.
	forced := opts
	forced.force = true
	second, err := run(ctx, forced, deps)
	if err != nil {
		t.Fatalf("запуск seed с -force: %v", err)
	}
	treeIDs = append(treeIDs, second.Tree.ID)
	if second.Tree.ID == first.Tree.ID {
		t.Error("с -force вернулось то же дерево, а не новое")
	}
	if got := countTrees(t, ctx, pool, first.User.ID); got != 2 {
		t.Errorf("после -force деревьев %d, хотим два", got)
	}
	if second.Stats.Persons != 40 {
		t.Errorf("во втором дереве персон %d, хотим 40", second.Stats.Persons)
	}
}

// countTrees считает деревья, которыми владеет пользователь.
func countTrees(t *testing.T, ctx context.Context, pool *pgxpool.Pool, userID uuid.UUID) int {
	t.Helper()
	var count int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM tree WHERE owner_user_id = $1`, userID).
		Scan(&count); err != nil {
		t.Fatalf("посчитать деревья: %v", err)
	}
	return count
}
