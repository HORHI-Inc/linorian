package event_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/event"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/dateexpr"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbFixture готовит пул, сервис событий и сервис деревьев на реальной
// PostgreSQL. Без DATABASE_URL тесты пропускаются: гейт не требует базы, а
// интеграционная проверка не выдаёт себя за выполненную.
type dbFixture struct {
	t           *testing.T
	pool        *pgxpool.Pool
	service     *event.Service
	treeService *trees.Service
	users       []uuid.UUID
	trees       []uuid.UUID
}

func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — интеграционные тесты событий пропущены")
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

	// Миграции 00006–00009 делает отдельная часть; пока их нет, тесты честно
	// пропускаются, а не падают на отсутствующей таблице.
	for _, table := range []string{
		"app_user", "tree", "tree_member",
		"person", "date_expression", "genealogy_event", "event_participant", "revision",
	} {
		var exists bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&exists); err != nil {
			pool.Close()
			t.Fatalf("проверить таблицу %s: %v", table, err)
		}
		if !exists {
			pool.Close()
			t.Skipf("таблица %s ещё не создана: миграции 00006–00009 не применены — интеграционные тесты событий пропущены", table)
		}
	}

	treeService := trees.NewService(pool)
	f := &dbFixture{
		t:           t,
		pool:        pool,
		service:     event.NewService(pool, treeService, revision.New(pool)),
		treeService: treeService,
	}
	t.Cleanup(f.cleanup)
	return f
}

// cleanup удаляет созданные тестом доменные строки. Порядок важен: revision,
// события и даты не должны держать пользователей и деревья.
func (f *dbFixture) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Служебные таблицы аудита и приглашений тест не трогает; деревья удаляются
	// после доменных строк, чтобы каскады не оставили сирот.
	for _, treeID := range f.trees {
		_, _ = f.pool.Exec(ctx, `DELETE FROM revision WHERE tree_id = $1`, treeID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM genealogy_event WHERE tree_id = $1`, treeID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM date_expression WHERE tree_id = $1`, treeID)
		_, _ = f.pool.Exec(ctx, `DELETE FROM person WHERE tree_id = $1`, treeID)
	}
	for _, treeID := range f.trees {
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree WHERE id = $1`, treeID)
	}
	for _, userID := range f.users {
		_, _ = f.pool.Exec(ctx, `DELETE FROM tree WHERE owner_user_id = $1`, userID)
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
		id, "events-test-"+id.String()+"@example.invalid", "Тест")
	if err != nil {
		f.t.Fatalf("создать пользователя: %v", err)
	}
	f.users = append(f.users, id)
	return id
}

// tree создаёт дерево через сервис деревьев и запоминает его для уборки.
func (f *dbFixture) tree(owner uuid.UUID, name string) trees.Tree {
	f.t.Helper()
	tree, err := f.treeService.Create(f.t.Context(), owner, name)
	if err != nil {
		f.t.Fatalf("создать дерево %q: %v", name, err)
	}
	f.trees = append(f.trees, tree.ID)
	return tree
}

// addMember добавляет участника дерева с ролью.
func (f *dbFixture) addMember(treeID, userID uuid.UUID, role authz.Role) {
	f.t.Helper()
	if err := f.treeService.AddMember(f.t.Context(), treeID, userID, role); err != nil {
		f.t.Fatalf("добавить участника %v с ролью %q: %v", userID, role, err)
	}
}

// person создаёт персону дерева минимальным набором полей.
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

// createEvent создаёт событие через сервис и падает при ошибке.
func (f *dbFixture) createEvent(actorID, treeID uuid.UUID, in event.EventInput, participants []event.ParticipantInput) event.Event {
	f.t.Helper()
	created, err := f.service.Create(f.t.Context(), actorID, treeID, in, participants)
	if err != nil {
		f.t.Fatalf("создать событие: %v", err)
	}
	return created
}

// countEventParticipants считает участников события в базе.
func (f *dbFixture) countEventParticipants(eventID uuid.UUID) int {
	f.t.Helper()
	var count int
	if err := f.pool.QueryRow(f.t.Context(),
		`SELECT count(*) FROM event_participant WHERE event_id = $1`, eventID).Scan(&count); err != nil {
		f.t.Fatalf("посчитать участников: %v", err)
	}
	return count
}

// countDateExpressions считает строки дат дерева.
func (f *dbFixture) countDateExpressions(treeID uuid.UUID) int {
	f.t.Helper()
	var count int
	if err := f.pool.QueryRow(f.t.Context(),
		`SELECT count(*) FROM date_expression WHERE tree_id = $1`, treeID).Scan(&count); err != nil {
		f.t.Fatalf("посчитать даты: %v", err)
	}
	return count
}

// storedDate — строка date_expression, связанная с событием.
type storedDate struct {
	Raw       string
	Calendar  string
	Precision string
	Qualifier string
	Earliest  *time.Time
	Latest    *time.Time
}

// dateOf читает дату события из date_expression.
func (f *dbFixture) dateOf(eventID uuid.UUID) storedDate {
	f.t.Helper()
	var (
		date             storedDate
		earliest, latest pgtype.Date
	)
	err := f.pool.QueryRow(f.t.Context(), `
SELECT d.raw_text, d.calendar, d.precision, d.qualifier, d.earliest_date, d.latest_date
FROM genealogy_event e
JOIN date_expression d ON d.id = e.date_id
WHERE e.id = $1`, eventID).Scan(&date.Raw, &date.Calendar, &date.Precision, &date.Qualifier, &earliest, &latest)
	if err != nil {
		f.t.Fatalf("прочитать дату события: %v", err)
	}
	if earliest.Valid {
		value := earliest.Time
		date.Earliest = &value
	}
	if latest.Valid {
		value := latest.Time
		date.Latest = &value
	}
	return date
}

// revisionRow — строка журнала revision для проверки.
type revisionRow struct {
	Action string
	Before []byte
	After  []byte
}

// revisions читает историю события в порядке записи.
func (f *dbFixture) revisions(eventID uuid.UUID) []revisionRow {
	f.t.Helper()
	rows, err := f.pool.Query(f.t.Context(), `
SELECT action, before, after
FROM revision
WHERE entity_type = $1 AND entity_id = $2
ORDER BY id`, event.EntityType, eventID)
	if err != nil {
		f.t.Fatalf("прочитать историю: %v", err)
	}
	defer rows.Close()

	list := make([]revisionRow, 0)
	for rows.Next() {
		var row revisionRow
		if err := rows.Scan(&row.Action, &row.Before, &row.After); err != nil {
			f.t.Fatalf("прочитать строку истории: %v", err)
		}
		list = append(list, row)
	}
	if err := rows.Err(); err != nil {
		f.t.Fatalf("прочитать историю: %v", err)
	}
	return list
}

func requireErrorIs(t *testing.T, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("ошибка = %v, хотим %v", got, want)
	}
}

// birthInput — событие рождения с датой «12 мая 1904».
func birthInput() event.EventInput {
	return event.EventInput{
		Kind:        event.KindBirth,
		PlaceText:   "Москва",
		Description: "рождение",
		Date:        &dateexpr.Input{Raw: "12 мая 1904", Calendar: dateexpr.CalendarJulian},
	}
}

func TestServiceCreateIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, editor, authz.RoleEditor)
	f.addMember(tree.ID, viewer, authz.RoleViewer)

	subject := f.person(tree.ID)
	witness := f.person(tree.ID)

	created := f.createEvent(editor, tree.ID, birthInput(), []event.ParticipantInput{
		{PersonID: subject, Role: event.RoleSubject, Position: 0},
		{PersonID: witness, Role: event.RoleWitness, Position: 1},
	})

	if created.TreeID != tree.ID || created.Kind != event.KindBirth {
		t.Errorf("событие: получили дерево %v тип %q", created.TreeID, created.Kind)
	}
	if created.Version != 1 {
		t.Errorf("version: получили %d, хотим 1", created.Version)
	}
	if created.Date == nil {
		t.Fatal("дата не сохранена")
	}
	if created.Date.Raw != "12 мая 1904" || created.Date.Precision != dateexpr.PrecisionDay {
		t.Errorf("дата: получили %+v", created.Date)
	}
	if created.Date.Calendar != dateexpr.CalendarJulian {
		t.Errorf("календарь: получили %q", created.Date.Calendar)
	}
	if created.Date.Earliest == nil || created.Date.Earliest.Format("2006-01-02") != "1904-05-12" {
		t.Errorf("earliest: получили %v", created.Date.Earliest)
	}

	stored := f.dateOf(created.ID)
	if stored.Raw != "12 мая 1904" || stored.Precision != dateexpr.PrecisionDay || stored.Calendar != dateexpr.CalendarJulian {
		t.Errorf("date_expression: получили %+v", stored)
	}
	if stored.Earliest == nil || stored.Earliest.Format("2006-01-02") != "1904-05-12" {
		t.Errorf("earliest в базе: получили %v", stored.Earliest)
	}
	if stored.Latest == nil || stored.Latest.Format("2006-01-02") != "1904-05-12" {
		t.Errorf("latest в базе: получили %v", stored.Latest)
	}

	if got := f.countEventParticipants(created.ID); got != 2 {
		t.Errorf("участников в базе: получили %d, хотим 2", got)
	}

	// Чтение доступно viewer, участники приходят в порядке позиции.
	got, participants, err := f.service.Get(f.t.Context(), viewer, created.ID)
	if err != nil {
		t.Fatalf("Get viewer: %v", err)
	}
	if got.ID != created.ID || got.PlaceText != "Москва" {
		t.Errorf("Get: получили %+v", got)
	}
	if len(participants) != 2 || participants[0].PersonID != subject || participants[1].Role != event.RoleWitness {
		t.Errorf("участники: получили %+v", participants)
	}

	rows := f.revisions(created.ID)
	if len(rows) != 1 || rows[0].Action != revision.ActionCreate {
		t.Fatalf("история: получили %+v, хотим одну строку create", rows)
	}
	if string(rows[0].Before) != "null" {
		t.Errorf("before создания: получили %s, хотим null", rows[0].Before)
	}
	var after map[string]any
	if err := json.Unmarshal(rows[0].After, &after); err != nil {
		t.Fatalf("after создания не JSON: %v", err)
	}
	if after["kind"] != event.KindBirth {
		t.Errorf("after.kind: получили %v", after["kind"])
	}
	if date, ok := after["date"].(map[string]any); !ok || date["raw"] != "12 мая 1904" {
		t.Errorf("after.date: получили %v", after["date"])
	}

	// Права и изоляция деревьев.
	_, err = f.service.Create(f.t.Context(), viewer, tree.ID, birthInput(), []event.ParticipantInput{{PersonID: subject, Role: event.RoleSubject}})
	requireErrorIs(t, err, event.ErrForbidden)

	_, err = f.service.Create(f.t.Context(), stranger, tree.ID, birthInput(), []event.ParticipantInput{{PersonID: subject, Role: event.RoleSubject}})
	requireErrorIs(t, err, event.ErrNotFound)

	// Персона чужого дерева не может быть участником.
	otherOwner := f.user()
	otherTree := f.tree(otherOwner, "Смирновы")
	foreignPerson := f.person(otherTree.ID)
	_, err = f.service.Create(f.t.Context(), editor, tree.ID, birthInput(), []event.ParticipantInput{{PersonID: foreignPerson, Role: event.RoleSubject}})
	requireErrorIs(t, err, event.ErrValidation)

	// Тип custom требует custom_kind.
	_, err = f.service.Create(f.t.Context(), editor, tree.ID, event.EventInput{Kind: event.KindCustom}, []event.ParticipantInput{{PersonID: subject, Role: event.RoleSubject}})
	requireErrorIs(t, err, event.ErrValidation)

	custom, err := f.service.Create(f.t.Context(), editor, tree.ID,
		event.EventInput{Kind: event.KindCustom, CustomKind: "перепись", PlaceText: "Архангельск"},
		[]event.ParticipantInput{{PersonID: subject, Role: event.RoleSubject}})
	if err != nil {
		t.Fatalf("создать custom-событие: %v", err)
	}
	if custom.CustomKind != "перепись" || custom.Date != nil {
		t.Errorf("custom-событие: получили %+v", custom)
	}

	// Событие без даты допустимо: date_id остаётся NULL.
	_, err = f.service.Create(f.t.Context(), editor, tree.ID,
		event.EventInput{Kind: event.KindDeath}, []event.ParticipantInput{{PersonID: subject, Role: event.RoleSubject}})
	if err != nil {
		t.Fatalf("создать событие без даты: %v", err)
	}
}

func TestServiceGetIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, viewer, authz.RoleViewer)
	subject := f.person(tree.ID)
	created := f.createEvent(owner, tree.ID, birthInput(), []event.ParticipantInput{
		{PersonID: subject, Role: event.RoleSubject},
	})

	got, participants, err := f.service.Get(f.t.Context(), viewer, created.ID)
	if err != nil {
		t.Fatalf("Get viewer: %v", err)
	}
	if got.ID != created.ID || len(participants) != 1 {
		t.Errorf("Get: получили %+v, участников %d", got, len(participants))
	}

	_, _, err = f.service.Get(f.t.Context(), stranger, created.ID)
	requireErrorIs(t, err, event.ErrNotFound)

	_, _, err = f.service.Get(f.t.Context(), viewer, uuid.New())
	requireErrorIs(t, err, event.ErrNotFound)

	_, _, err = f.service.Get(f.t.Context(), uuid.Nil, created.ID)
	requireErrorIs(t, err, event.ErrValidation)

	// Мягко удалённое событие исчезает из чтения.
	if err := f.service.Delete(f.t.Context(), owner, created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	_, _, err = f.service.Get(f.t.Context(), viewer, created.ID)
	requireErrorIs(t, err, event.ErrNotFound)
}

func TestServiceListIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, viewer, authz.RoleViewer)
	subject := f.person(tree.ID)

	birth := f.createEvent(owner, tree.ID, event.EventInput{Kind: event.KindBirth}, []event.ParticipantInput{{PersonID: subject, Role: event.RoleSubject}})
	death := f.createEvent(owner, tree.ID, event.EventInput{Kind: event.KindDeath}, []event.ParticipantInput{{PersonID: subject, Role: event.RoleSubject}})
	custom, err := f.service.Create(f.t.Context(), owner, tree.ID,
		event.EventInput{Kind: event.KindCustom, CustomKind: "перепись"},
		[]event.ParticipantInput{{PersonID: subject, Role: event.RoleSubject}})
	if err != nil {
		t.Fatalf("создать custom: %v", err)
	}
	otherTree := f.tree(owner, "Смирновы")
	otherSubject := f.person(otherTree.ID)
	foreign := f.createEvent(owner, otherTree.ID, event.EventInput{Kind: event.KindMarriage}, []event.ParticipantInput{
		{PersonID: otherSubject, Role: event.RoleSubject},
	})
	emptyTree := f.tree(owner, "Пустое")

	ctx := f.t.Context()

	list, err := f.service.List(ctx, viewer, tree.ID, "", 0, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("событий: получили %d, хотим 3", len(list))
	}
	for _, item := range list {
		if item.ID == foreign.ID {
			t.Error("в список попало событие чужого дерева")
		}
	}

	list, err = f.service.List(ctx, viewer, tree.ID, event.KindBirth, 0, 0)
	if err != nil {
		t.Fatalf("List birth: %v", err)
	}
	if len(list) != 1 || list[0].ID != birth.ID {
		t.Errorf("фильтр по типу: получили %+v", list)
	}

	// Пагинация: свежие события первыми, лимит и смещение работают.
	list, err = f.service.List(ctx, viewer, tree.ID, "", 2, 1)
	if err != nil {
		t.Fatalf("List с пагинацией: %v", err)
	}
	if len(list) != 2 {
		t.Fatalf("с пагинацией: получили %d, хотим 2", len(list))
	}
	if list[0].ID == birth.ID && list[1].ID == death.ID {
		t.Fatal("события не в порядке создания")
	}

	// Неизвестный тип — ошибка клиента, а не пустой список.
	_, err = f.service.List(ctx, viewer, tree.ID, "baptism", 0, 0)
	requireErrorIs(t, err, event.ErrValidation)

	_, err = f.service.List(ctx, stranger, tree.ID, "", 0, 0)
	requireErrorIs(t, err, event.ErrNotFound)

	// Удалённое событие не выдаётся.
	if err := f.service.Delete(ctx, owner, custom.ID); err != nil {
		t.Fatalf("Delete custom: %v", err)
	}
	list, err = f.service.List(ctx, viewer, tree.ID, event.KindCustom, 0, 0)
	if err != nil {
		t.Fatalf("List после удаления: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("удалённое событие осталось в списке: %+v", list)
	}

	// Пустой список — пустой срез, а не nil.
	list, err = f.service.List(ctx, owner, emptyTree.ID, "", 0, 0)
	if err != nil {
		t.Fatalf("List пустого дерева: %v", err)
	}
	if list == nil {
		t.Error("List должен возвращать пустой срез, а не nil")
	}
	if len(list) != 0 {
		t.Errorf("события пустого дерева: получили %d, хотим 0", len(list))
	}
}

func TestServiceUpdateIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, editor, authz.RoleEditor)
	f.addMember(tree.ID, viewer, authz.RoleViewer)
	subject := f.person(tree.ID)

	created := f.createEvent(editor, tree.ID,
		event.EventInput{Kind: event.KindBirth, PlaceText: "Москва", Date: &dateexpr.Input{Raw: "1900"}},
		[]event.ParticipantInput{{PersonID: subject, Role: event.RoleSubject}})
	if got := f.countDateExpressions(tree.ID); got != 1 {
		t.Fatalf("дат после создания: получили %d, хотим 1", got)
	}

	updated, err := f.service.Update(f.t.Context(), editor, created.ID, event.EventInput{
		Kind:        event.KindDeath,
		PlaceText:   "Санкт-Петербург",
		Description: "смерть",
		Date:        &dateexpr.Input{Raw: "12 мая 1904"},
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Version != 2 || updated.Kind != event.KindDeath || updated.PlaceText != "Санкт-Петербург" {
		t.Errorf("Update: получили %+v", updated)
	}
	if updated.Date == nil || updated.Date.Raw != "12 мая 1904" || updated.Date.Precision != dateexpr.PrecisionDay {
		t.Errorf("дата после Update: получили %+v", updated.Date)
	}

	// Старая дата остаётся в базе, событие ссылается на новую.
	if got := f.countDateExpressions(tree.ID); got != 2 {
		t.Errorf("дат после правки: получили %d, хотим 2", got)
	}
	stored := f.dateOf(created.ID)
	if stored.Raw != "12 мая 1904" {
		t.Errorf("date_expression события: получили %+v", stored)
	}

	rows := f.revisions(created.ID)
	if len(rows) != 2 || rows[1].Action != revision.ActionUpdate {
		t.Fatalf("история: получили %+v, хотим create и update", rows)
	}
	var before, after map[string]any
	if err := json.Unmarshal(rows[1].Before, &before); err != nil {
		t.Fatalf("before update не JSON: %v", err)
	}
	if err := json.Unmarshal(rows[1].After, &after); err != nil {
		t.Fatalf("after update не JSON: %v", err)
	}
	if before["kind"] != event.KindBirth {
		t.Errorf("before.kind: получили %v", before["kind"])
	}
	if after["kind"] != event.KindDeath {
		t.Errorf("after.kind: получили %v", after["kind"])
	}
	if date, ok := before["date"].(map[string]any); !ok || date["raw"] != "1900" {
		t.Errorf("before.date: получили %v", before["date"])
	}

	// nil-дата очищает дату события, version растёт дальше.
	cleared, err := f.service.Update(f.t.Context(), editor, created.ID, event.EventInput{Kind: event.KindDeath})
	if err != nil {
		t.Fatalf("Update без даты: %v", err)
	}
	if cleared.Date != nil {
		t.Errorf("дата не очищена: %+v", cleared.Date)
	}
	if cleared.Version != 3 {
		t.Errorf("version после очистки: получили %d, хотим 3", cleared.Version)
	}

	// Права и ошибки.
	_, err = f.service.Update(f.t.Context(), viewer, created.ID, event.EventInput{Kind: event.KindDeath})
	requireErrorIs(t, err, event.ErrForbidden)

	_, err = f.service.Update(f.t.Context(), stranger, created.ID, event.EventInput{Kind: event.KindDeath})
	requireErrorIs(t, err, event.ErrNotFound)

	_, err = f.service.Update(f.t.Context(), owner, uuid.New(), event.EventInput{Kind: event.KindDeath})
	requireErrorIs(t, err, event.ErrNotFound)

	_, err = f.service.Update(f.t.Context(), owner, created.ID, event.EventInput{
		Kind: event.KindDeath,
		Date: &dateexpr.Input{Raw: "31.02.1900"},
	})
	requireErrorIs(t, err, event.ErrValidation)

	// Неудачная правка не должна менять version.
	current, _, err := f.service.Get(f.t.Context(), owner, created.ID)
	if err != nil {
		t.Fatalf("Get после неудачной правки: %v", err)
	}
	if current.Version != 3 {
		t.Errorf("version после неудачной правки: получили %d, хотим 3", current.Version)
	}
}

func TestServiceDeleteIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, editor, authz.RoleEditor)
	f.addMember(tree.ID, viewer, authz.RoleViewer)
	subject := f.person(tree.ID)
	created := f.createEvent(editor, tree.ID, birthInput(), []event.ParticipantInput{
		{PersonID: subject, Role: event.RoleSubject},
	})

	ctx := f.t.Context()

	requireErrorIs(t, f.service.Delete(ctx, viewer, created.ID), event.ErrForbidden)
	requireErrorIs(t, f.service.Delete(ctx, stranger, created.ID), event.ErrNotFound)
	requireErrorIs(t, f.service.Delete(ctx, owner, uuid.New()), event.ErrNotFound)

	if err := f.service.Delete(ctx, editor, created.ID); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	// Мягкое удаление: строка осталась, deleted_at заполнен.
	var deletedAt *time.Time
	if err := f.pool.QueryRow(ctx, `SELECT deleted_at FROM genealogy_event WHERE id = $1`, created.ID).Scan(&deletedAt); err != nil {
		t.Fatalf("прочитать deleted_at: %v", err)
	}
	if deletedAt == nil {
		t.Error("deleted_at не заполнен: удаление жёсткое")
	}

	_, _, err := f.service.Get(ctx, owner, created.ID)
	requireErrorIs(t, err, event.ErrNotFound)
	requireErrorIs(t, f.service.Delete(ctx, owner, created.ID), event.ErrNotFound)

	_, err = f.service.Update(ctx, owner, created.ID, event.EventInput{Kind: event.KindBirth})
	requireErrorIs(t, err, event.ErrNotFound)

	rows := f.revisions(created.ID)
	if len(rows) != 2 || rows[1].Action != revision.ActionDelete {
		t.Fatalf("история: получили %+v, хотим create и delete", rows)
	}
	if string(rows[1].After) != "null" {
		t.Errorf("after удаления: получили %s, хотим null", rows[1].After)
	}
	var before map[string]any
	if err := json.Unmarshal(rows[1].Before, &before); err != nil {
		t.Fatalf("before удаления не JSON: %v", err)
	}
	if before["kind"] != event.KindBirth {
		t.Errorf("before.kind: получили %v", before["kind"])
	}
}

func TestServiceParticipantsIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Романовы")
	f.addMember(tree.ID, editor, authz.RoleEditor)
	f.addMember(tree.ID, viewer, authz.RoleViewer)
	subject := f.person(tree.ID)
	witness := f.person(tree.ID)
	secondSubject := f.person(tree.ID)

	created := f.createEvent(editor, tree.ID, event.EventInput{Kind: event.KindMarriage}, []event.ParticipantInput{
		{PersonID: subject, Role: event.RoleSubject, Position: 0},
	})
	ctx := f.t.Context()

	// Добавление свидетеля: version агрегата растёт, история фиксирует состав.
	added, err := f.service.AddParticipant(ctx, editor, created.ID, event.ParticipantInput{
		PersonID: witness, Role: event.RoleWitness, Position: 1,
	})
	if err != nil {
		t.Fatalf("AddParticipant: %v", err)
	}
	if added.PersonID != witness || added.Role != event.RoleWitness {
		t.Errorf("добавленный участник: получили %+v", added)
	}
	if got := f.countEventParticipants(created.ID); got != 2 {
		t.Errorf("участников: получили %d, хотим 2", got)
	}
	eventAfterAdd, participants, err := f.service.Get(ctx, owner, created.ID)
	if err != nil {
		t.Fatalf("Get после добавления: %v", err)
	}
	if eventAfterAdd.Version != 2 || len(participants) != 2 {
		t.Errorf("после добавления: version=%d участников=%d", eventAfterAdd.Version, len(participants))
	}

	// Повтор пары «персона + роль» отклоняется.
	_, err = f.service.AddParticipant(ctx, editor, created.ID, event.ParticipantInput{PersonID: witness, Role: event.RoleWitness})
	requireErrorIs(t, err, event.ErrValidation)

	// Персона другого дерева — не участник этого события.
	otherTree := f.tree(f.user(), "Смирновы")
	foreignPerson := f.person(otherTree.ID)
	_, err = f.service.AddParticipant(ctx, editor, created.ID, event.ParticipantInput{PersonID: foreignPerson, Role: event.RoleWitness})
	requireErrorIs(t, err, event.ErrValidation)

	// Права.
	_, err = f.service.AddParticipant(ctx, viewer, created.ID, event.ParticipantInput{PersonID: secondSubject, Role: event.RoleSubject})
	requireErrorIs(t, err, event.ErrForbidden)
	_, err = f.service.AddParticipant(ctx, stranger, created.ID, event.ParticipantInput{PersonID: secondSubject, Role: event.RoleSubject})
	requireErrorIs(t, err, event.ErrNotFound)

	// История: create и update, где before/after различаются составом.
	rows := f.revisions(created.ID)
	if len(rows) != 2 || rows[1].Action != revision.ActionUpdate {
		t.Fatalf("история участников: получили %+v", rows)
	}
	var before, after map[string]any
	if err := json.Unmarshal(rows[1].Before, &before); err != nil {
		t.Fatalf("before добавления не JSON: %v", err)
	}
	if err := json.Unmarshal(rows[1].After, &after); err != nil {
		t.Fatalf("after добавления не JSON: %v", err)
	}
	beforeParticipants, ok := before["participants"].([]any)
	if !ok {
		t.Fatalf("before.participants: получили %T", before["participants"])
	}
	afterParticipants, ok := after["participants"].([]any)
	if !ok {
		t.Fatalf("after.participants: получили %T", after["participants"])
	}
	if len(beforeParticipants) != 1 {
		t.Errorf("before.participants: получили %d, хотим 1", len(beforeParticipants))
	}
	if len(afterParticipants) != 2 {
		t.Errorf("after.participants: получили %d, хотим 2", len(afterParticipants))
	}

	// Удаление свидетеля.
	if err := f.service.RemoveParticipant(ctx, editor, created.ID, witness, event.RoleWitness); err != nil {
		t.Fatalf("RemoveParticipant: %v", err)
	}
	if got := f.countEventParticipants(created.ID); got != 1 {
		t.Errorf("участников после удаления: получили %d, хотим 1", got)
	}
	requireErrorIs(t, f.service.RemoveParticipant(ctx, editor, created.ID, witness, event.RoleWitness), event.ErrNotFound)
	requireErrorIs(t, f.service.RemoveParticipant(ctx, editor, created.ID, uuid.New(), event.RoleWitness), event.ErrNotFound)

	// Последнего субъекта удалить нельзя.
	requireErrorIs(t, f.service.RemoveParticipant(ctx, editor, created.ID, subject, event.RoleSubject), event.ErrValidation)

	// Второй субъект позволяет удалить первого, но последний остаётся.
	if _, err := f.service.AddParticipant(ctx, editor, created.ID, event.ParticipantInput{
		PersonID: secondSubject, Role: event.RoleSubject, Position: 2,
	}); err != nil {
		t.Fatalf("AddParticipant второго субъекта: %v", err)
	}
	if err := f.service.RemoveParticipant(ctx, editor, created.ID, subject, event.RoleSubject); err != nil {
		t.Fatalf("RemoveParticipant первого субъекта: %v", err)
	}
	requireErrorIs(t, f.service.RemoveParticipant(ctx, editor, created.ID, secondSubject, event.RoleSubject), event.ErrValidation)

	// Права на удаление участника.
	requireErrorIs(t, f.service.RemoveParticipant(ctx, viewer, created.ID, secondSubject, event.RoleSubject), event.ErrForbidden)
	requireErrorIs(t, f.service.RemoveParticipant(ctx, stranger, created.ID, secondSubject, event.RoleSubject), event.ErrNotFound)
}
