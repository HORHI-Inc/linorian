package family_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/family"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbFixture готовит пул и сервис на реальной PostgreSQL. Без DATABASE_URL
// тесты пропускаются: гейт не требует базы, а интеграционная проверка не
// выдаёт себя за выполненную. Если база есть, но миграции 00006–00009 ещё не
// применены (таблиц person/family_*/revision нет), тесты тоже пропускаются с
// явной пометкой — молча зелёными они не становятся.
type dbFixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	trees   *trees.Service
	service *family.Service
	users   []uuid.UUID
	treeIDs []uuid.UUID
}

func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — интеграционные тесты семьи пропущены")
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
		t.Fatalf("проверить схему семьи: %v", err)
	}
	if len(missing) > 0 {
		pool.Close()
		t.Skipf("нет таблиц %s — миграции 00006–00009 не применены, интеграционные тесты семьи пропущены",
			strings.Join(missing, ", "))
	}

	treeService := trees.NewService(pool)
	f := &dbFixture{
		t:       t,
		pool:    pool,
		trees:   treeService,
		service: family.NewService(pool, treeService, revision.New(pool)),
	}
	t.Cleanup(f.cleanup)
	return f
}

// missingTables перечисляет таблицы схемы семьи, которых нет в базе.
func missingTables(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	required := []string{"person", "date_expression", "family_union", "family_partner", "parent_child_link", "revision"}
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
		id, "family-test-"+id.String()+"@example.invalid", "Тест")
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
	tree, err := f.trees.Create(f.t.Context(), owner, "Семья "+uuid.NewString()[:8])
	if err != nil {
		f.t.Fatalf("создать дерево: %v", err)
	}
	f.treeIDs = append(f.treeIDs, tree.ID)
	return tree.ID
}

// member добавляет участника с ролью; повторное добавление владельца — no-op.
func (f *dbFixture) member(treeID, userID uuid.UUID, role authz.Role) {
	f.t.Helper()
	if err := f.trees.AddMember(f.t.Context(), treeID, userID, role); err != nil {
		f.t.Fatalf("добавить участника %v с ролью %q: %v", userID, role, err)
	}
}

// person создаёт персону дерева. Остальные поля person получают значения по
// умолчанию схемы: тесту семьи важна только привязка к дереву.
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

// date создаёт выражение даты дерева: family_union ссылается на
// date_expression по внешнему ключу.
func (f *dbFixture) date(treeID uuid.UUID, raw string) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO date_expression (id, tree_id, raw_text) VALUES ($1, $2, $3)`, id, treeID, raw)
	if err != nil {
		f.t.Fatalf("создать дату: %v", err)
	}
	return id
}

// union создаёт союз с партнёрами и возвращает его.
func (f *dbFixture) union(actorID, treeID uuid.UUID, partnerIDs ...uuid.UUID) family.Union {
	f.t.Helper()
	partners := make([]family.PartnerInput, 0, len(partnerIDs))
	for _, id := range partnerIDs {
		partners = append(partners, family.PartnerInput{PersonID: id})
	}
	union, err := f.service.CreateUnion(f.t.Context(), actorID, treeID,
		family.UnionInput{Kind: "marriage", Status: "current"}, partners)
	if err != nil {
		f.t.Fatalf("создать союз: %v", err)
	}
	return union
}

// unionCount считает неудалённые союзы дерева напрямую в базе.
func (f *dbFixture) unionCount(treeID uuid.UUID) int {
	f.t.Helper()
	var count int
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM family_union WHERE tree_id = $1 AND deleted_at IS NULL`, treeID).
		Scan(&count); err != nil {
		f.t.Fatalf("посчитать союзы: %v", err)
	}
	return count
}

func TestUnionCreateGetListIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	treeID := f.tree(owner)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, viewer, authz.RoleViewer)
	otherTreeID := f.tree(stranger)

	p1, p2, p3, foreign := f.person(treeID), f.person(treeID), f.person(treeID), f.person(otherTreeID)
	ctx := f.t.Context()

	union, err := f.service.CreateUnion(ctx, editor, treeID, family.UnionInput{
		Kind:      "marriage",
		Status:    "current",
		PlaceText: "  Санкт-Петербург  ",
		Notes:     "  венчание  ",
	}, []family.PartnerInput{
		{PersonID: p1},
		{PersonID: p2, Role: "spouse"},
	})
	if err != nil {
		t.Fatalf("CreateUnion редактором: %v", err)
	}
	if union.ID == uuid.Nil || union.TreeID != treeID {
		t.Errorf("союз: получили id=%v tree=%v", union.ID, union.TreeID)
	}
	if union.Kind != "marriage" || union.Status != "current" {
		t.Errorf("поля союза: получили %+v", union)
	}
	if union.PlaceText != "Санкт-Петербург" || union.Notes != "венчание" {
		t.Errorf("текст союза не обрезан: место %q, заметки %q", union.PlaceText, union.Notes)
	}
	if union.StartDateID != nil || union.EndDateID != nil {
		t.Errorf("даты без входа: получили %v/%v", union.StartDateID, union.EndDateID)
	}
	if union.Version < 1 {
		t.Errorf("версия нового союза: получили %d, хотим >= 1", union.Version)
	}

	got, partners, err := f.service.GetUnion(ctx, viewer, union.ID)
	if err != nil {
		t.Fatalf("GetUnion viewer: %v", err)
	}
	if got.ID != union.ID || got.Kind != union.Kind {
		t.Errorf("GetUnion: получили %+v", got)
	}
	if len(partners) != 2 {
		t.Fatalf("партнёров: получили %d, хотим 2", len(partners))
	}
	if partners[0].PersonID != p1 || partners[0].Role != "partner" ||
		partners[0].Position != 1 || partners[0].UnionID != union.ID {
		t.Errorf("первый партнёр: получили %+v", partners[0])
	}
	if partners[1].PersonID != p2 || partners[1].Role != "spouse" || partners[1].Position != 2 {
		t.Errorf("второй партнёр: получили %+v", partners[1])
	}

	list, err := f.service.ListUnions(ctx, viewer, treeID)
	if err != nil {
		t.Fatalf("ListUnions viewer: %v", err)
	}
	if len(list) != 1 || list[0].ID != union.ID {
		t.Errorf("список союзов: получили %+v", list)
	}

	// Несколько союзов у одной персоны допустимы.
	if _, err := f.service.CreateUnion(ctx, owner, treeID, family.UnionInput{},
		[]family.PartnerInput{{PersonID: p2}, {PersonID: p3}}); err != nil {
		t.Fatalf("второй союз у персоны: %v", err)
	}
	list, err = f.service.ListUnions(ctx, owner, treeID)
	if err != nil {
		t.Fatalf("ListUnions owner: %v", err)
	}
	if len(list) != 2 {
		t.Errorf("союзов после второго: получили %d, хотим 2", len(list))
	}

	// viewer читает, но не создаёт; посторонний не видит дерево и союз.
	_, err = f.service.CreateUnion(ctx, viewer, treeID, family.UnionInput{},
		[]family.PartnerInput{{PersonID: p1}, {PersonID: p2}})
	assertError(t, err, family.ErrForbidden)

	_, err = f.service.CreateUnion(ctx, stranger, treeID, family.UnionInput{},
		[]family.PartnerInput{{PersonID: p1}, {PersonID: p2}})
	assertError(t, err, family.ErrNotFound)

	_, _, err = f.service.GetUnion(ctx, stranger, union.ID)
	assertError(t, err, family.ErrNotFound)
	_, err = f.service.ListUnions(ctx, stranger, treeID)
	assertError(t, err, family.ErrNotFound)

	// Персона из другого дерева не проходит SQL-проверку, союз не создаётся.
	before := f.unionCount(treeID)
	_, err = f.service.CreateUnion(ctx, owner, treeID, family.UnionInput{},
		[]family.PartnerInput{{PersonID: p1}, {PersonID: foreign}})
	assertError(t, err, family.ErrValidation)

	// Дата должна существовать и принадлежать этому же дереву.
	foreignDate := f.date(otherTreeID, "1880")
	_, err = f.service.CreateUnion(ctx, owner, treeID, family.UnionInput{StartDateID: &foreignDate},
		[]family.PartnerInput{{PersonID: p1}, {PersonID: p2}})
	assertError(t, err, family.ErrValidation)

	missingDate := uuid.New()
	_, err = f.service.CreateUnion(ctx, owner, treeID, family.UnionInput{StartDateID: &missingDate},
		[]family.PartnerInput{{PersonID: p1}, {PersonID: p2}})
	assertError(t, err, family.ErrValidation)

	if after := f.unionCount(treeID); after != before {
		t.Errorf("после отказа союзов: получили %d, хотим %d (транзакция не откатилась)", after, before)
	}

	_, _, err = f.service.GetUnion(ctx, viewer, uuid.New())
	assertError(t, err, family.ErrNotFound)
}

func TestUnionDefaultsIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	treeID := f.tree(owner)
	p1, p2 := f.person(treeID), f.person(treeID)

	union, err := f.service.CreateUnion(f.t.Context(), owner, treeID, family.UnionInput{},
		[]family.PartnerInput{{PersonID: p1}, {PersonID: p2}})
	if err != nil {
		t.Fatalf("CreateUnion с пустым входом: %v", err)
	}
	if union.Kind != "unknown" || union.Status != "unknown" {
		t.Errorf("умолчания союза: получили kind=%q status=%q", union.Kind, union.Status)
	}

	_, partners, err := f.service.GetUnion(f.t.Context(), owner, union.ID)
	if err != nil {
		t.Fatalf("GetUnion: %v", err)
	}
	if len(partners) != 2 || partners[0].Role != "partner" ||
		partners[0].Position != 1 || partners[1].Position != 2 {
		t.Errorf("умолчания партнёров: получили %+v", partners)
	}
}

func TestUnionUpdateDeleteIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	treeID := f.tree(owner)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, viewer, authz.RoleViewer)
	p1, p2 := f.person(treeID), f.person(treeID)
	ctx := f.t.Context()

	union := f.union(owner, treeID, p1, p2)
	dateID := f.date(treeID, "1900")
	otherTreeID := f.tree(stranger)

	updated, err := f.service.UpdateUnion(ctx, editor, union.ID, family.UnionInput{
		Kind:        "partnership",
		Status:      "ended",
		StartDateID: &dateID,
		PlaceText:   "  Москва  ",
		Notes:       "  разошлись  ",
		Version:     union.Version,
	})
	if err != nil {
		t.Fatalf("UpdateUnion редактором: %v", err)
	}
	if updated.Kind != "partnership" || updated.Status != "ended" {
		t.Errorf("поля после правки: получили %+v", updated)
	}
	if updated.StartDateID == nil || *updated.StartDateID != dateID {
		t.Errorf("дата начала: получили %v, хотим %v", updated.StartDateID, dateID)
	}
	if updated.EndDateID != nil {
		t.Errorf("дата окончания без входа: получили %v", updated.EndDateID)
	}
	if updated.PlaceText != "Москва" || updated.Notes != "разошлись" {
		t.Errorf("текст после правки: место %q, заметки %q", updated.PlaceText, updated.Notes)
	}
	if updated.Version != union.Version+1 {
		t.Errorf("версия: получили %d, хотим %d", updated.Version, union.Version+1)
	}

	// Устаревшая версия — конфликт, а не молчаливая перезапись.
	_, err = f.service.UpdateUnion(ctx, owner, union.ID, family.UnionInput{
		Kind:    "marriage",
		Version: union.Version,
	})
	assertError(t, err, family.ErrVersionConflict)

	// Чужая и несуществующая дата отклоняются до записи.
	foreignDate := f.date(otherTreeID, "1880")
	_, err = f.service.UpdateUnion(ctx, owner, union.ID, family.UnionInput{
		StartDateID: &foreignDate,
		Version:     updated.Version,
	})
	assertError(t, err, family.ErrValidation)
	missingDate := uuid.New()
	_, err = f.service.UpdateUnion(ctx, owner, union.ID, family.UnionInput{
		StartDateID: &missingDate,
		Version:     updated.Version,
	})
	assertError(t, err, family.ErrValidation)

	// Без версии проверки нет, поля заменяются целиком: дата очищается.
	updated, err = f.service.UpdateUnion(ctx, owner, union.ID, family.UnionInput{
		Kind:   "marriage",
		Status: "current",
	})
	if err != nil {
		t.Fatalf("UpdateUnion без версии: %v", err)
	}
	if updated.StartDateID != nil || updated.EndDateID != nil {
		t.Errorf("даты после полной замены: получили %v/%v", updated.StartDateID, updated.EndDateID)
	}
	if updated.Version != union.Version+2 {
		t.Errorf("версия после второй правки: получили %d, хотим %d", updated.Version, union.Version+2)
	}

	_, err = f.service.UpdateUnion(ctx, viewer, union.ID, family.UnionInput{Version: updated.Version})
	assertError(t, err, family.ErrForbidden)
	_, err = f.service.UpdateUnion(ctx, stranger, union.ID, family.UnionInput{Version: updated.Version})
	assertError(t, err, family.ErrNotFound)

	// Удаление мягкое: из API союз исчезает, но строка остаётся в базе.
	if err := f.service.DeleteUnion(ctx, editor, union.ID); err != nil {
		t.Fatalf("DeleteUnion редактором: %v", err)
	}
	_, _, err = f.service.GetUnion(ctx, owner, union.ID)
	assertError(t, err, family.ErrNotFound)

	list, err := f.service.ListUnions(ctx, owner, treeID)
	if err != nil {
		t.Fatalf("ListUnions после удаления: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("удалённый союз остался в списке: %+v", list)
	}
	assertError(t, f.service.DeleteUnion(ctx, editor, union.ID), family.ErrNotFound)

	var deleted bool
	if err := f.pool.QueryRow(ctx,
		`SELECT deleted_at IS NOT NULL FROM family_union WHERE id = $1`, union.ID).Scan(&deleted); err != nil {
		t.Fatalf("прочитать удалённый союз: %v", err)
	}
	if !deleted {
		t.Error("мягкое удаление не выставило deleted_at")
	}
}

func TestPartnerAddRemoveIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	treeID := f.tree(owner)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, viewer, authz.RoleViewer)
	otherTreeID := f.tree(stranger)
	p1, p2, p3 := f.person(treeID), f.person(treeID), f.person(treeID)
	foreign := f.person(otherTreeID)
	ctx := f.t.Context()

	union := f.union(owner, treeID, p1, p2)

	if err := f.service.AddPartner(ctx, editor, union.ID, p3); err != nil {
		t.Fatalf("AddPartner редактором: %v", err)
	}
	_, partners, err := f.service.GetUnion(ctx, viewer, union.ID)
	if err != nil {
		t.Fatalf("GetUnion после добавления: %v", err)
	}
	if len(partners) != 3 {
		t.Fatalf("партнёров: получили %d, хотим 3", len(partners))
	}
	last := partners[2]
	if last.PersonID != p3 || last.Role != "partner" || last.Position != 3 {
		t.Errorf("добавленный партнёр: получили %+v", last)
	}

	assertError(t, f.service.AddPartner(ctx, owner, union.ID, p3), family.ErrConflict)
	assertError(t, f.service.AddPartner(ctx, owner, union.ID, foreign), family.ErrValidation)
	assertError(t, f.service.AddPartner(ctx, viewer, union.ID, p1), family.ErrForbidden)
	assertError(t, f.service.AddPartner(ctx, stranger, union.ID, p1), family.ErrNotFound)

	if err := f.service.RemovePartner(ctx, editor, union.ID, p3); err != nil {
		t.Fatalf("RemovePartner редактором: %v", err)
	}
	_, partners, err = f.service.GetUnion(ctx, owner, union.ID)
	if err != nil {
		t.Fatalf("GetUnion после удаления партнёра: %v", err)
	}
	if len(partners) != 2 {
		t.Errorf("партнёров после удаления: получили %d, хотим 2", len(partners))
	}
	assertError(t, f.service.RemovePartner(ctx, editor, union.ID, p3), family.ErrNotFound)
	assertError(t, f.service.RemovePartner(ctx, viewer, union.ID, p1), family.ErrForbidden)
	assertError(t, f.service.RemovePartner(ctx, stranger, union.ID, p1), family.ErrNotFound)

	// Добавление в удалённый союз невозможно.
	if err := f.service.DeleteUnion(ctx, owner, union.ID); err != nil {
		t.Fatalf("DeleteUnion: %v", err)
	}
	assertError(t, f.service.AddPartner(ctx, owner, union.ID, p3), family.ErrNotFound)
	assertError(t, f.service.RemovePartner(ctx, owner, union.ID, p1), family.ErrNotFound)
}

func TestLinkCreateListDeleteIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	viewer := f.user()
	stranger := f.user()

	treeID := f.tree(owner)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, viewer, authz.RoleViewer)
	otherTreeID := f.tree(stranger)
	parent, child, other := f.person(treeID), f.person(treeID), f.person(treeID)
	foreign := f.person(otherTreeID)
	ctx := f.t.Context()

	link, err := f.service.CreateLink(ctx, editor, treeID, family.LinkInput{
		ParentID:  parent,
		ChildID:   child,
		Kind:      "biological",
		Certainty: "confirmed",
		Notes:     "  метрика  ",
	})
	if err != nil {
		t.Fatalf("CreateLink редактором: %v", err)
	}
	if link.ID == uuid.Nil || link.TreeID != treeID || link.ParentID != parent || link.ChildID != child {
		t.Errorf("связь: получили %+v", link)
	}
	if link.Kind != "biological" || link.Certainty != "confirmed" || link.Notes != "метрика" {
		t.Errorf("поля связи: получили %+v", link)
	}

	// Дубликат по (tree, parent, child, kind) отклоняется.
	_, err = f.service.CreateLink(ctx, owner, treeID, family.LinkInput{
		ParentID: parent, ChildID: child, Kind: "biological",
	})
	assertError(t, err, family.ErrConflict)

	// Та же пара с другим видом связи допустима.
	if _, err := f.service.CreateLink(ctx, owner, treeID, family.LinkInput{
		ParentID: parent, ChildID: child, Kind: "adoptive",
	}); err != nil {
		t.Fatalf("связь с другим видом: %v", err)
	}

	_, err = f.service.CreateLink(ctx, owner, treeID, family.LinkInput{
		ParentID: parent, ChildID: parent, Kind: "biological",
	})
	assertError(t, err, family.ErrValidation)

	_, err = f.service.CreateLink(ctx, owner, treeID, family.LinkInput{
		ParentID: parent, ChildID: foreign, Kind: "biological",
	})
	assertError(t, err, family.ErrValidation)

	_, err = f.service.CreateLink(ctx, owner, treeID, family.LinkInput{
		ParentID: other, ChildID: child, Kind: "unknown", Certainty: "maybe",
	})
	assertError(t, err, family.ErrValidation)

	_, err = f.service.CreateLink(ctx, viewer, treeID, family.LinkInput{
		ParentID: other, ChildID: child, Kind: "biological",
	})
	assertError(t, err, family.ErrForbidden)

	_, err = f.service.CreateLink(ctx, stranger, treeID, family.LinkInput{
		ParentID: other, ChildID: child, Kind: "biological",
	})
	assertError(t, err, family.ErrNotFound)

	links, err := f.service.ListLinks(ctx, viewer, treeID)
	if err != nil {
		t.Fatalf("ListLinks viewer: %v", err)
	}
	if len(links) != 2 {
		t.Errorf("связей: получили %d, хотим 2", len(links))
	}
	_, err = f.service.ListLinks(ctx, stranger, treeID)
	assertError(t, err, family.ErrNotFound)

	assertError(t, f.service.DeleteLink(ctx, viewer, link.ID), family.ErrForbidden)
	assertError(t, f.service.DeleteLink(ctx, stranger, link.ID), family.ErrNotFound)
	if err := f.service.DeleteLink(ctx, editor, link.ID); err != nil {
		t.Fatalf("DeleteLink редактором: %v", err)
	}
	links, err = f.service.ListLinks(ctx, owner, treeID)
	if err != nil {
		t.Fatalf("ListLinks после удаления: %v", err)
	}
	if len(links) != 1 {
		t.Errorf("связей после удаления: получили %d, хотим 1", len(links))
	}
	assertError(t, f.service.DeleteLink(ctx, editor, link.ID), family.ErrNotFound)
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

// TestRevisionHistoryIntegration проверяет, что каждое изменение союза,
// партнёров и связи пишет строку revision с актором и before/after, а
// отклонённая операция истории не оставляет.
func TestRevisionHistoryIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	treeID := f.tree(owner)
	p1, p2, p3 := f.person(treeID), f.person(treeID), f.person(treeID)
	ctx := f.t.Context()

	union, err := f.service.CreateUnion(ctx, owner, treeID,
		family.UnionInput{Kind: "marriage", Status: "current", PlaceText: "Москва"},
		[]family.PartnerInput{{PersonID: p1}, {PersonID: p2}})
	if err != nil {
		t.Fatalf("CreateUnion: %v", err)
	}
	updated, err := f.service.UpdateUnion(ctx, owner, union.ID, family.UnionInput{
		Kind: "marriage", Status: "divorced", Version: union.Version,
	})
	if err != nil {
		t.Fatalf("UpdateUnion: %v", err)
	}
	if err := f.service.AddPartner(ctx, owner, union.ID, p3); err != nil {
		t.Fatalf("AddPartner: %v", err)
	}
	if err := f.service.RemovePartner(ctx, owner, union.ID, p3); err != nil {
		t.Fatalf("RemovePartner: %v", err)
	}
	parent, child := f.person(treeID), f.person(treeID)
	link, err := f.service.CreateLink(ctx, owner, treeID, family.LinkInput{
		ParentID: parent, ChildID: child, Kind: "biological", Certainty: "probable",
	})
	if err != nil {
		t.Fatalf("CreateLink: %v", err)
	}
	if err := f.service.DeleteLink(ctx, owner, link.ID); err != nil {
		t.Fatalf("DeleteLink: %v", err)
	}
	if err := f.service.DeleteUnion(ctx, owner, union.ID); err != nil {
		t.Fatalf("DeleteUnion: %v", err)
	}

	rows := f.revisions(treeID)
	want := []struct {
		entityType string
		entityID   uuid.UUID
		action     string
	}{
		{family.EntityTypeUnion, union.ID, revision.ActionCreate},
		{family.EntityTypePartner, union.ID, revision.ActionCreate},
		{family.EntityTypePartner, union.ID, revision.ActionCreate},
		{family.EntityTypeUnion, union.ID, revision.ActionUpdate},
		{family.EntityTypePartner, union.ID, revision.ActionCreate},
		{family.EntityTypePartner, union.ID, revision.ActionDelete},
		{family.EntityTypeLink, link.ID, revision.ActionCreate},
		{family.EntityTypeLink, link.ID, revision.ActionDelete},
		{family.EntityTypeUnion, union.ID, revision.ActionDelete},
	}
	if len(rows) != len(want) {
		t.Fatalf("строк истории: получили %d, хотим %d: %+v", len(rows), len(want), rows)
	}
	for i, w := range want {
		got := rows[i]
		if got.EntityType != w.entityType || got.EntityID != w.entityID || got.Action != w.action {
			t.Errorf("строка %d: получили %s/%v/%s, хотим %s/%v/%s",
				i, got.EntityType, got.EntityID, got.Action, w.entityType, w.entityID, w.action)
		}
		if got.ActorID != owner {
			t.Errorf("строка %d: актор = %v, хотим %v", i, got.ActorID, owner)
		}
	}

	// Создание: before пуст, after заполнен.
	if string(rows[0].Before) != "null" {
		t.Errorf("before создания = %s, хотим null", rows[0].Before)
	}
	var created map[string]any
	if err := json.Unmarshal(rows[0].After, &created); err != nil {
		t.Fatalf("after создания не JSON: %v", err)
	}
	if created["kind"] != "marriage" || created["placeText"] != "Москва" {
		t.Errorf("after создания: получили %v", created)
	}

	// Правка: before — прежний статус, after — новый.
	var before, after map[string]any
	if err := json.Unmarshal(rows[3].Before, &before); err != nil {
		t.Fatalf("before правки не JSON: %v", err)
	}
	if err := json.Unmarshal(rows[3].After, &after); err != nil {
		t.Fatalf("after правки не JSON: %v", err)
	}
	if before["status"] != "current" || after["status"] != "divorced" {
		t.Errorf("история правки: before=%v after=%v", before["status"], after["status"])
	}
	if after["version"].(float64) != float64(updated.Version) {
		t.Errorf("версия в истории: получили %v, хотим %d", after["version"], updated.Version)
	}

	// Партнёры: в after создания — personId, в before удаления — p3.
	var partnerAfter map[string]any
	if err := json.Unmarshal(rows[1].After, &partnerAfter); err != nil {
		t.Fatalf("after партнёра не JSON: %v", err)
	}
	if partnerAfter["personId"] != p1.String() {
		t.Errorf("personId первого партнёра: получили %v, хотим %v", partnerAfter["personId"], p1)
	}
	var removed map[string]any
	if err := json.Unmarshal(rows[5].Before, &removed); err != nil {
		t.Fatalf("before удаления партнёра не JSON: %v", err)
	}
	if removed["personId"] != p3.String() {
		t.Errorf("personId удалённого партнёра: получили %v, хотим %v", removed["personId"], p3)
	}

	// Удаление союза: before заполнен, after пуст.
	var deletedUnion map[string]any
	if err := json.Unmarshal(rows[8].Before, &deletedUnion); err != nil {
		t.Fatalf("before удаления союза не JSON: %v", err)
	}
	if deletedUnion["id"] != union.ID.String() {
		t.Errorf("id удалённого союза: получили %v", deletedUnion["id"])
	}
	if string(rows[8].After) != "null" {
		t.Errorf("after удаления = %s, хотим null", rows[8].After)
	}

	// Отклонённая операция (дубликат связи) историю не пополняет.
	beforeCount := len(rows)
	_, err = f.service.CreateLink(ctx, owner, treeID, family.LinkInput{
		ParentID: parent, ChildID: child, Kind: "biological",
	})
	assertError(t, err, family.ErrConflict)
	if afterCount := len(f.revisions(treeID)); afterCount != beforeCount {
		t.Errorf("история после отказа: получили %d строк, хотим %d", afterCount, beforeCount)
	}
}
