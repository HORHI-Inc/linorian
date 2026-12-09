package place_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/place"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbFixture готовит пул и сервис на реальной PostgreSQL. Без DATABASE_URL
// тесты пропускаются: гейт не требует базы, а интеграционная проверка не
// выдаёт себя за выполненную. Если база есть, но миграции 00010/00012 ещё не
// применены (таблиц place/place_name нет), тесты тоже пропускаются с явной
// пометкой — молча зелёными они не становятся.
type dbFixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	trees   *trees.Service
	service *place.Service
	users   []uuid.UUID
	treeIDs []uuid.UUID
}

func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — интеграционные тесты мест пропущены")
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

	missing, err := missingPlaceTables(ctx, pool)
	if err != nil {
		pool.Close()
		t.Fatalf("проверить схему мест: %v", err)
	}
	if len(missing) > 0 {
		pool.Close()
		t.Skipf("нет таблиц %s — миграция 00012 не применена, интеграционные тесты мест пропущены",
			strings.Join(missing, ", "))
	}

	treeService := trees.NewService(pool)
	f := &dbFixture{
		t:       t,
		pool:    pool,
		trees:   treeService,
		service: place.NewService(pool, treeService, revision.New(pool)),
	}
	t.Cleanup(f.cleanup)
	return f
}

// missingPlaceTables перечисляет таблицы схемы мест, которых нет в базе.
func missingPlaceTables(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	required := []string{"app_user", "tree", "tree_member", "place", "place_name", "revision"}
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

// cleanup удаляет созданные тестом данные. Историю удаляем первой: у неё нет
// внешних ключей, но так не остаётся строк, переживающих дерево. Перед
// удалением дерева обнуляем parent_id: self-FK place ON DELETE RESTRICT не
// мешает каскаду, только если иерархия уже разобрана.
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
		_, _ = f.pool.Exec(ctx, `UPDATE place SET parent_id = NULL WHERE tree_id = $1`, id)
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
		id, "place-test-"+id.String()+"@example.invalid", "Тест")
	if err != nil {
		f.t.Fatalf("создать пользователя: %v", err)
	}
	f.users = append(f.users, id)
	return id
}

// tree создаёт дерево через сервис деревьев (владелец сразу tree_admin).
func (f *dbFixture) tree(owner uuid.UUID) uuid.UUID {
	f.t.Helper()
	tree, err := f.trees.Create(f.t.Context(), owner, "Места "+uuid.NewString()[:8])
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

// place создаёт место и падает, если сервис вернул ошибку.
func (f *dbFixture) place(actorID, treeID uuid.UUID, in place.PlaceInput) place.Place {
	f.t.Helper()
	created, err := f.service.Create(f.t.Context(), actorID, treeID, in)
	if err != nil {
		f.t.Fatalf("создать место %+v: %v", in, err)
	}
	return created
}

// name добавляет название места.
func (f *dbFixture) name(actorID, placeID uuid.UUID, in place.NameInput) place.Name {
	f.t.Helper()
	created, err := f.service.AddName(f.t.Context(), actorID, placeID, in)
	if err != nil {
		f.t.Fatalf("добавить название %+v: %v", in, err)
	}
	return created
}

// preferredCount считает предпочтительные названия места напрямую в базе.
func (f *dbFixture) preferredCount(placeID uuid.UUID) int {
	f.t.Helper()
	var count int
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM place_name WHERE place_id = $1 AND is_preferred`, placeID).Scan(&count); err != nil {
		f.t.Fatalf("посчитать предпочтительные названия: %v", err)
	}
	return count
}

// placeRow проверяет мягкое удаление и сохранённого родителя напрямую в базе.
// Колонки version в схеме 00012 нет: версию сервис считает по журналу.
func (f *dbFixture) placeRow(placeID uuid.UUID) (deleted bool, parentID *uuid.UUID) {
	f.t.Helper()
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT deleted_at IS NOT NULL, parent_id FROM place WHERE id = $1`, placeID).
		Scan(&deleted, &parentID); err != nil {
		f.t.Fatalf("прочитать место из базы: %v", err)
	}
	return deleted, parentID
}

// placeRevisionCount считает записи журнала об этом месте — это и есть версия.
func (f *dbFixture) placeRevisionCount(placeID uuid.UUID) int64 {
	f.t.Helper()
	var count int64
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM revision WHERE entity_type = 'place' AND entity_id = $1`, placeID).
		Scan(&count); err != nil {
		f.t.Fatalf("посчитать записи истории места: %v", err)
	}
	return count
}

func TestPlaceCRUDIntegration(t *testing.T) {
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
	ctx := f.t.Context()

	country, err := f.service.Create(ctx, researcher, treeID, place.PlaceInput{
		Kind:  " country ",
		Notes: "  историческая область  ",
	})
	if err != nil {
		t.Fatalf("Create страны исследователем: %v", err)
	}
	if country.ID == uuid.Nil || country.TreeID != treeID || country.Kind != "country" {
		t.Errorf("страна: получили %+v", country)
	}
	if country.ParentID != nil || country.Latitude != nil || country.Longitude != nil {
		t.Errorf("необязательные поля страны не пусты: %+v", country)
	}
	if country.Notes != "историческая область" {
		t.Errorf("notes не обрезаны: %q", country.Notes)
	}
	if country.Version != 1 {
		t.Errorf("версия новой страны: получили %d, хотим 1", country.Version)
	}

	latitude, longitude := 59.94, 30.31
	city, err := f.service.Create(ctx, editor, treeID, place.PlaceInput{
		ParentID:    &country.ID,
		Kind:        "city",
		Latitude:    &latitude,
		Longitude:   &longitude,
		CoordSource: " manual ",
		License:     " CC0 ",
		Notes:       "  центр  ",
	})
	if err != nil {
		t.Fatalf("Create города: %v", err)
	}
	if city.ParentID == nil || *city.ParentID != country.ID {
		t.Errorf("родитель города: получили %v, хотим %v", city.ParentID, country.ID)
	}
	if city.Latitude == nil || *city.Latitude != latitude ||
		city.Longitude == nil || *city.Longitude != longitude {
		t.Errorf("координаты города: получили %v/%v", city.Latitude, city.Longitude)
	}
	if city.CoordSource != "manual" || city.License != "CC0" || city.Notes != "центр" {
		t.Errorf("поля города: получили %+v", city)
	}

	got, err := f.service.Get(ctx, viewer, city.ID)
	if err != nil {
		t.Fatalf("Get viewer: %v", err)
	}
	if got.ID != city.ID || got.Kind != "city" || got.ParentID == nil || *got.ParentID != country.ID {
		t.Errorf("Get: получили %+v", got)
	}
	if got.Version != city.Version {
		t.Errorf("версия в Get: получили %d, хотим %d", got.Version, city.Version)
	}

	list, err := f.service.List(ctx, viewer, treeID, "")
	if err != nil {
		t.Fatalf("List viewer: %v", err)
	}
	if len(list) != 2 {
		t.Errorf("мест в списке: получили %d, хотим 2", len(list))
	}

	// Поиск по названию и транслитерации — регистр не важен.
	f.name(editor, city.ID, place.NameInput{
		Name: "Санкт-Петербург", Language: "ru", Transliteration: "Sankt-Peterburg", Preferred: true,
	})
	found, err := f.service.List(ctx, viewer, treeID, "петер")
	if err != nil {
		t.Fatalf("List с поиском: %v", err)
	}
	if len(found) != 1 || found[0].ID != city.ID {
		t.Errorf("поиск по названию: получили %+v", found)
	}
	found, err = f.service.List(ctx, viewer, treeID, "SANKT")
	if err != nil {
		t.Fatalf("List с поиском по транслитерации: %v", err)
	}
	if len(found) != 1 || found[0].ID != city.ID {
		t.Errorf("поиск по транслитерации: получили %+v", found)
	}
	found, err = f.service.List(ctx, viewer, treeID, "Москва")
	if err != nil {
		t.Fatalf("List с поиском без совпадений: %v", err)
	}
	if len(found) != 0 {
		t.Errorf("поиск без совпадений: получили %+v", found)
	}

	// Правка исследователем: тип, координаты, источник и лицензия.
	newLatitude, newLongitude := 60.0, 31.0
	updated, err := f.service.Update(ctx, researcher, city.ID, place.PlaceInput{
		ParentID:    &country.ID,
		Kind:        "town",
		Latitude:    &newLatitude,
		Longitude:   &newLongitude,
		CoordSource: "osm",
		License:     "ODbL",
		Version:     city.Version,
	})
	if err != nil {
		t.Fatalf("Update исследователем: %v", err)
	}
	if updated.Kind != "town" || updated.Latitude == nil || *updated.Latitude != newLatitude ||
		updated.CoordSource != "osm" || updated.License != "ODbL" {
		t.Errorf("поля после правки: получили %+v", updated)
	}
	if updated.Version != city.Version+1 {
		t.Errorf("версия: получили %d, хотим %d", updated.Version, city.Version+1)
	}
	// Версия читается так же, как её вернул Update: она считается по журналу.
	stored, err := f.service.Get(ctx, viewer, city.ID)
	if err != nil {
		t.Fatalf("Get после правки: %v", err)
	}
	if stored.Version != updated.Version {
		t.Errorf("версия в Get после правки: получили %d, хотим %d", stored.Version, updated.Version)
	}

	// Устаревшая версия — конфликт, а не молчаливая перезапись.
	_, err = f.service.Update(ctx, owner, city.ID, place.PlaceInput{
		Kind: "town", Version: city.Version,
	})
	assertError(t, err, place.ErrVersionConflict)

	// Полная замена без координат очищает их.
	updated, err = f.service.Update(ctx, owner, city.ID, place.PlaceInput{
		ParentID: &country.ID, Kind: "town", Version: updated.Version,
	})
	if err != nil {
		t.Fatalf("Update с очисткой координат: %v", err)
	}
	if updated.Latitude != nil || updated.Longitude != nil {
		t.Errorf("координаты после очистки: получили %v/%v", updated.Latitude, updated.Longitude)
	}

	// viewer читает, но не создаёт и не правит; researcher не удаляет.
	_, err = f.service.Create(ctx, viewer, treeID, place.PlaceInput{Kind: "village"})
	assertError(t, err, place.ErrForbidden)
	_, err = f.service.Update(ctx, viewer, city.ID, place.PlaceInput{Kind: "town", Version: updated.Version})
	assertError(t, err, place.ErrForbidden)
	assertError(t, f.service.Delete(ctx, researcher, country.ID), place.ErrForbidden)
	assertError(t, f.service.Delete(ctx, viewer, country.ID), place.ErrForbidden)

	// Посторонний не видит ни дерево, ни место.
	_, err = f.service.Create(ctx, stranger, treeID, place.PlaceInput{Kind: "village"})
	assertError(t, err, place.ErrNotFound)
	_, err = f.service.Get(ctx, stranger, city.ID)
	assertError(t, err, place.ErrNotFound)
	_, err = f.service.List(ctx, stranger, treeID, "")
	assertError(t, err, place.ErrNotFound)

	// Страну с живым городом удалить нельзя; удаление идёт снизу вверх.
	assertError(t, f.service.Delete(ctx, owner, country.ID), place.ErrConflict)
	if err := f.service.Delete(ctx, editor, city.ID); err != nil {
		t.Fatalf("Delete города редактором: %v", err)
	}
	_, err = f.service.Get(ctx, owner, city.ID)
	assertError(t, err, place.ErrNotFound)
	assertError(t, f.service.Delete(ctx, editor, city.ID), place.ErrNotFound)

	deleted, _ := f.placeRow(city.ID)
	if !deleted {
		t.Error("мягкое удаление не выставило deleted_at")
	}
	if count := f.placeRevisionCount(city.ID); count != updated.Version+1 {
		t.Errorf("записей истории места: получили %d, хотим %d", count, updated.Version+1)
	}

	list, err = f.service.List(ctx, owner, treeID, "")
	if err != nil {
		t.Fatalf("List после удаления: %v", err)
	}
	if len(list) != 1 || list[0].ID != country.ID {
		t.Errorf("список после удаления: получили %+v", list)
	}

	// Родитель из чужого дерева и несуществующий родитель отклоняются.
	foreign := f.place(stranger, otherTreeID, place.PlaceInput{Kind: "city"})
	_, err = f.service.Create(ctx, owner, treeID, place.PlaceInput{
		ParentID: &foreign.ID, Kind: "village",
	})
	assertError(t, err, place.ErrValidation)
	_, err = f.service.Create(ctx, owner, treeID, place.PlaceInput{
		ParentID: uuidPtr(uuid.New()), Kind: "village",
	})
	assertError(t, err, place.ErrValidation)

	if err := f.service.Delete(ctx, owner, country.ID); err != nil {
		t.Fatalf("Delete страны после удаления города: %v", err)
	}
}

func TestPlaceHierarchyIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	stranger := f.user()
	treeID := f.tree(owner)
	otherTreeID := f.tree(stranger)
	ctx := f.t.Context()

	country := f.place(owner, treeID, place.PlaceInput{Kind: "country"})
	region := f.place(owner, treeID, place.PlaceInput{ParentID: &country.ID, Kind: "region"})
	city := f.place(owner, treeID, place.PlaceInput{ParentID: &region.ID, Kind: "city"})
	otherCountry := f.place(owner, treeID, place.PlaceInput{Kind: "country"})

	// Иерархия сохранена и читается.
	got, err := f.service.Get(ctx, owner, city.ID)
	if err != nil {
		t.Fatalf("Get города: %v", err)
	}
	if got.ParentID == nil || *got.ParentID != region.ID {
		t.Errorf("родитель города: получили %v, хотим %v", got.ParentID, region.ID)
	}

	// Циклы запрещены: страна не может стать потомком своего города.
	_, err = f.service.Update(ctx, owner, country.ID, place.PlaceInput{
		ParentID: &city.ID, Kind: "country", Version: country.Version,
	})
	assertError(t, err, place.ErrValidation)

	// Регион не может стать потомком города внутри той же ветки.
	_, err = f.service.Update(ctx, owner, region.ID, place.PlaceInput{
		ParentID: &city.ID, Kind: "region", Version: region.Version,
	})
	assertError(t, err, place.ErrValidation)

	// Место не может быть родителем само себе — без обращения к базе.
	_, err = f.service.Update(ctx, owner, city.ID, place.PlaceInput{
		ParentID: &city.ID, Kind: "city", Version: city.Version,
	})
	assertError(t, err, place.ErrValidation)

	// Родитель из чужого дерева и несуществующий родитель отклоняются.
	foreign := f.place(stranger, otherTreeID, place.PlaceInput{Kind: "city"})
	_, err = f.service.Update(ctx, owner, city.ID, place.PlaceInput{
		ParentID: &foreign.ID, Kind: "city", Version: city.Version,
	})
	assertError(t, err, place.ErrValidation)
	_, err = f.service.Update(ctx, owner, city.ID, place.PlaceInput{
		ParentID: uuidPtr(uuid.New()), Kind: "city", Version: city.Version,
	})
	assertError(t, err, place.ErrValidation)

	// Удалённое место родителем быть не может.
	temporary := f.place(owner, treeID, place.PlaceInput{Kind: "other"})
	if err := f.service.Delete(ctx, owner, temporary.ID); err != nil {
		t.Fatalf("Delete временного места: %v", err)
	}
	_, err = f.service.Update(ctx, owner, city.ID, place.PlaceInput{
		ParentID: &temporary.ID, Kind: "city", Version: city.Version,
	})
	assertError(t, err, place.ErrValidation)

	// Перенос в другую ветку того же дерева допустим и не создаёт цикл.
	updated, err := f.service.Update(ctx, owner, city.ID, place.PlaceInput{
		ParentID: &otherCountry.ID, Kind: "city", Version: city.Version,
	})
	if err != nil {
		t.Fatalf("перенос города в другую ветку: %v", err)
	}
	if updated.ParentID == nil || *updated.ParentID != otherCountry.ID {
		t.Errorf("родитель после переноса: получили %v, хотим %v", updated.ParentID, otherCountry.ID)
	}

	// Удаление места с живыми детьми запрещено на любом уровне.
	assertError(t, f.service.Delete(ctx, owner, country.ID), place.ErrConflict)
	assertError(t, f.service.Delete(ctx, owner, otherCountry.ID), place.ErrConflict)

	// Удаление снизу вверх проходит.
	if err := f.service.Delete(ctx, owner, city.ID); err != nil {
		t.Fatalf("Delete города: %v", err)
	}
	if err := f.service.Delete(ctx, owner, region.ID); err != nil {
		t.Fatalf("Delete региона: %v", err)
	}
	if err := f.service.Delete(ctx, owner, country.ID); err != nil {
		t.Fatalf("Delete страны: %v", err)
	}
	if err := f.service.Delete(ctx, owner, otherCountry.ID); err != nil {
		t.Fatalf("Delete второй страны: %v", err)
	}
}

func TestPlaceNamesIntegration(t *testing.T) {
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
	ctx := f.t.Context()

	city := f.place(owner, treeID, place.PlaceInput{Kind: "city"})

	names, err := f.service.Names(ctx, viewer, city.ID)
	if err != nil {
		t.Fatalf("Names пустого места: %v", err)
	}
	if len(names) != 0 {
		t.Errorf("названий у нового места: получили %d, хотим 0", len(names))
	}

	petrine := f.name(researcher, city.ID, place.NameInput{
		Name: "Санкт-Петербург", Language: "ru", Transliteration: "Sankt-Peterburg",
		PeriodStart: intPtr(1703), PeriodEnd: intPtr(1914), Preferred: true,
	})
	if petrine.ID == uuid.Nil || petrine.TreeID != treeID || petrine.PlaceID != city.ID {
		t.Errorf("название: получили %+v", petrine)
	}
	if !petrine.Preferred || petrine.Language != "ru" || petrine.Transliteration != "Sankt-Peterburg" {
		t.Errorf("поля названия: получили %+v", petrine)
	}
	if petrine.PeriodStart == nil || *petrine.PeriodStart != 1703 ||
		petrine.PeriodEnd == nil || *petrine.PeriodEnd != 1914 {
		t.Errorf("период названия: получили %+v", petrine)
	}

	petrograd := f.name(editor, city.ID, place.NameInput{
		Name: "Петроград", Language: "ru", PeriodStart: intPtr(1914), PeriodEnd: intPtr(1924),
	})
	leningrad := f.name(editor, city.ID, place.NameInput{
		Name: "Ленинград", Language: "ru", PeriodStart: intPtr(1924), PeriodEnd: intPtr(1991),
	})

	names, err = f.service.Names(ctx, viewer, city.ID)
	if err != nil {
		t.Fatalf("Names: %v", err)
	}
	if len(names) != 3 {
		t.Fatalf("названий: получили %d, хотим 3", len(names))
	}
	if names[0].ID != petrine.ID || !names[0].Preferred {
		t.Errorf("предпочтительное название не первое: %+v", names[0])
	}

	// Установка предпочтительного названия снимает флаг с остальных.
	if _, err := f.service.UpdateName(ctx, researcher, leningrad.ID, place.NameInput{
		Name: "Ленинград", Language: "ru", PeriodStart: intPtr(1924), PeriodEnd: intPtr(1991),
		Preferred: true,
	}); err != nil {
		t.Fatalf("UpdateName до предпочтительного: %v", err)
	}
	if count := f.preferredCount(city.ID); count != 1 {
		t.Errorf("предпочтительных названий: получили %d, хотим 1", count)
	}
	names, err = f.service.Names(ctx, viewer, city.ID)
	if err != nil {
		t.Fatalf("Names после смены предпочтительного: %v", err)
	}
	if names[0].ID != leningrad.ID || !names[0].Preferred {
		t.Errorf("новое предпочтительное название не первое: %+v", names[0])
	}
	for _, name := range names {
		if name.ID == petrine.ID && name.Preferred {
			t.Errorf("старое предпочтительное название не потеряло флаг: %+v", name)
		}
	}

	// Добавление ещё одного предпочтительного тоже оставляет ровно одно.
	if _, err := f.service.AddName(ctx, editor, city.ID, place.NameInput{
		Name: "Санкт-Петербург", Language: "ru", Transliteration: "Sankt-Peterburg",
		PeriodStart: intPtr(1991), Preferred: true,
	}); err != nil {
		t.Fatalf("AddName предпочтительного: %v", err)
	}
	if count := f.preferredCount(city.ID); count != 1 {
		t.Errorf("предпочтительных названий после добавления: получили %d, хотим 1", count)
	}

	// Правка полей названия и снятие признака предпочтительного допустимы:
	// у места может не остаться предпочтительного названия.
	updated, err := f.service.UpdateName(ctx, researcher, petrograd.ID, place.NameInput{
		Name: "  Петроград  ", Language: "ru", Transliteration: " Petrograd ",
		PeriodStart: intPtr(1914), PeriodEnd: intPtr(1924), Preferred: false,
	})
	if err != nil {
		t.Fatalf("UpdateName: %v", err)
	}
	if updated.Name != "Петроград" || updated.Transliteration != "Petrograd" || updated.Preferred {
		t.Errorf("поля после правки названия: получили %+v", updated)
	}

	// Ошибки валидации и прав.
	_, err = f.service.AddName(ctx, owner, city.ID, place.NameInput{Name: "   "})
	assertError(t, err, place.ErrValidation)
	_, err = f.service.AddName(ctx, owner, city.ID, place.NameInput{
		Name: "Петербург", PeriodStart: intPtr(1991), PeriodEnd: intPtr(1914),
	})
	assertError(t, err, place.ErrValidation)
	_, err = f.service.AddName(ctx, viewer, city.ID, place.NameInput{Name: "Питер"})
	assertError(t, err, place.ErrForbidden)
	_, err = f.service.AddName(ctx, stranger, city.ID, place.NameInput{Name: "Питер"})
	assertError(t, err, place.ErrNotFound)
	_, err = f.service.UpdateName(ctx, viewer, petrograd.ID, place.NameInput{Name: "Питер"})
	assertError(t, err, place.ErrForbidden)
	_, err = f.service.UpdateName(ctx, stranger, petrograd.ID, place.NameInput{Name: "Питер"})
	assertError(t, err, place.ErrNotFound)
	_, err = f.service.Names(ctx, stranger, city.ID)
	assertError(t, err, place.ErrNotFound)

	// Постороннее место из другого дерева не даёт добавить к нему название.
	foreign := f.place(stranger, otherTreeID, place.PlaceInput{Kind: "city"})
	_, err = f.service.AddName(ctx, owner, foreign.ID, place.NameInput{Name: "Чужое"})
	assertError(t, err, place.ErrNotFound)

	// Удаление названия: физическое, история остаётся в revision.
	if err := f.service.DeleteName(ctx, researcher, leningrad.ID); err != nil {
		t.Fatalf("DeleteName: %v", err)
	}
	assertError(t, f.service.DeleteName(ctx, researcher, leningrad.ID), place.ErrNotFound)
	names, err = f.service.Names(ctx, viewer, city.ID)
	if err != nil {
		t.Fatalf("Names после удаления названия: %v", err)
	}
	for _, name := range names {
		if name.ID == leningrad.ID {
			t.Errorf("удалённое название осталось в списке: %+v", name)
		}
	}
	assertError(t, f.service.DeleteName(ctx, viewer, petrine.ID), place.ErrForbidden)
	assertError(t, f.service.DeleteName(ctx, stranger, petrine.ID), place.ErrNotFound)

	// Удалённое место не отдаёт названия.
	if err := f.service.Delete(ctx, owner, city.ID); err != nil {
		t.Fatalf("Delete места с названиями: %v", err)
	}
	_, err = f.service.Names(ctx, owner, city.ID)
	assertError(t, err, place.ErrNotFound)
	_, err = f.service.AddName(ctx, owner, city.ID, place.NameInput{Name: "Питер"})
	assertError(t, err, place.ErrNotFound)
}

func TestPlaceMapPointsIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	viewer := f.user()
	stranger := f.user()

	treeID := f.tree(owner)
	f.member(treeID, viewer, authz.RoleViewer)
	ctx := f.t.Context()

	latitude, longitude := 59.94, 30.31
	city := f.place(owner, treeID, place.PlaceInput{
		Kind: "city", Latitude: &latitude, Longitude: &longitude, CoordSource: "manual",
	})
	f.name(owner, city.ID, place.NameInput{
		Name: "Санкт-Петербург", Language: "ru", Preferred: true,
	})
	f.name(owner, city.ID, place.NameInput{Name: "Петроград", Language: "ru"})

	// Место с координатами и одним названием без флага preferred.
	church := f.place(owner, treeID, place.PlaceInput{
		Kind: "church", Latitude: floatPtr(55.75), Longitude: floatPtr(37.61),
	})
	f.name(owner, church.ID, place.NameInput{Name: "Церковь"})

	// Место без координат на карту не попадает.
	f.place(owner, treeID, place.PlaceInput{Kind: "estate"})

	// Место с координатами и без названий: точка остаётся, подпись пустая.
	nameless := f.place(owner, treeID, place.PlaceInput{
		Kind: "other", Latitude: floatPtr(60.0), Longitude: floatPtr(30.0),
	})

	// Место с координатами, но удалённое, на карту не попадает.
	deletedLat, deletedLon := 48.0, 44.0
	deleted := f.place(owner, treeID, place.PlaceInput{
		Kind: "cemetery", Latitude: &deletedLat, Longitude: &deletedLon,
	})
	if err := f.service.Delete(ctx, owner, deleted.ID); err != nil {
		t.Fatalf("Delete удалённого места: %v", err)
	}

	// Название без предпочтительного: карта берёт первое по порядку создания.
	firstLat, firstLon := 50.0, 50.0
	first := f.place(owner, treeID, place.PlaceInput{
		Kind: "village", Latitude: &firstLat, Longitude: &firstLon,
	})
	f.name(owner, first.ID, place.NameInput{Name: "Первое имя"})
	time.Sleep(2 * time.Millisecond) // порядок создания названий должен быть различим
	f.name(owner, first.ID, place.NameInput{Name: "Второе имя"})

	points, err := f.service.MapPoints(ctx, viewer, treeID)
	if err != nil {
		t.Fatalf("MapPoints viewer: %v", err)
	}
	if len(points) != 4 {
		t.Fatalf("точек карты: получили %d, хотим 4: %+v", len(points), points)
	}
	byID := make(map[uuid.UUID]place.MapPoint, len(points))
	for _, point := range points {
		byID[point.ID] = point
	}
	cityPoint, ok := byID[city.ID]
	if !ok {
		t.Fatalf("точки города нет на карте: %+v", points)
	}
	if cityPoint.Display != "Санкт-Петербург" || cityPoint.Kind != "city" ||
		cityPoint.Latitude != latitude || cityPoint.Longitude != longitude {
		t.Errorf("точка города: получили %+v", cityPoint)
	}
	churchPoint, ok := byID[church.ID]
	if !ok {
		t.Fatalf("точки церкви нет на карте: %+v", points)
	}
	if churchPoint.Display != "Церковь" || churchPoint.Kind != "church" {
		t.Errorf("точка с одним названием: получили %+v", churchPoint)
	}
	namelessPoint, ok := byID[nameless.ID]
	if !ok {
		t.Fatalf("точки без названий нет на карте: %+v", points)
	}
	if namelessPoint.Display != "" || namelessPoint.Kind != "other" {
		t.Errorf("точка без названий: получили %+v", namelessPoint)
	}
	firstPoint, ok := byID[first.ID]
	if !ok {
		t.Fatalf("точки с именами без предпочтительного нет: %+v", points)
	}
	if firstPoint.Display != "Первое имя" {
		t.Errorf("подпись без предпочтительного имени: получили %q, хотим %q",
			firstPoint.Display, "Первое имя")
	}
	if _, ok := byID[deleted.ID]; ok {
		t.Error("удалённое место попало на карту")
	}

	// Чужое дерево неотличимо от несуществующего.
	_, err = f.service.MapPoints(ctx, stranger, treeID)
	assertError(t, err, place.ErrNotFound)

	// Пустая карта — пустой срез, а не nil.
	emptyOwner := f.user()
	emptyTree := f.tree(emptyOwner)
	points, err = f.service.MapPoints(ctx, emptyOwner, emptyTree)
	if err != nil {
		t.Fatalf("MapPoints пустого дерева: %v", err)
	}
	if points == nil {
		t.Error("пустая карта вернула nil, хотим пустой срез")
	}
	if len(points) != 0 {
		t.Errorf("точек в пустом дереве: получили %d, хотим 0", len(points))
	}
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

func TestPlaceHistoryIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	treeID := f.tree(owner)
	ctx := f.t.Context()

	country := f.place(owner, treeID, place.PlaceInput{Kind: "country", Notes: "страна"})
	latitude, longitude := 59.94, 30.31
	city := f.place(owner, treeID, place.PlaceInput{
		ParentID: &country.ID, Kind: "city",
		Latitude: &latitude, Longitude: &longitude, CoordSource: "manual",
	})
	name := f.name(owner, city.ID, place.NameInput{
		Name: "Санкт-Петербург", Language: "ru", Preferred: true,
	})
	updatedName, err := f.service.UpdateName(ctx, owner, name.ID, place.NameInput{
		Name: "Петроград", Language: "ru", Preferred: true,
	})
	if err != nil {
		t.Fatalf("UpdateName: %v", err)
	}
	updated, err := f.service.Update(ctx, owner, city.ID, place.PlaceInput{
		ParentID: &country.ID, Kind: "town", Version: city.Version,
	})
	if err != nil {
		t.Fatalf("Update места: %v", err)
	}
	if err := f.service.DeleteName(ctx, owner, updatedName.ID); err != nil {
		t.Fatalf("DeleteName: %v", err)
	}
	if err := f.service.Delete(ctx, owner, city.ID); err != nil {
		t.Fatalf("Delete города: %v", err)
	}
	if err := f.service.Delete(ctx, owner, country.ID); err != nil {
		t.Fatalf("Delete страны: %v", err)
	}

	rows := f.revisions(treeID)
	want := []struct {
		entityType string
		entityID   uuid.UUID
		action     string
	}{
		{place.EntityTypePlace, country.ID, revision.ActionCreate},
		{place.EntityTypePlace, city.ID, revision.ActionCreate},
		{place.EntityTypePlaceName, name.ID, revision.ActionCreate},
		{place.EntityTypePlaceName, name.ID, revision.ActionUpdate},
		{place.EntityTypePlace, city.ID, revision.ActionUpdate},
		{place.EntityTypePlaceName, name.ID, revision.ActionDelete},
		{place.EntityTypePlace, city.ID, revision.ActionDelete},
		{place.EntityTypePlace, country.ID, revision.ActionDelete},
	}
	if len(rows) != len(want) {
		t.Fatalf("строк истории: получили %d, хотим %d: %+v", len(rows), len(want), rows)
	}
	for i, w := range want {
		got := rows[i]
		if got.EntityType != w.entityType || got.EntityID != w.entityID || got.Action != w.action {
			t.Errorf("строка %d: получили %s/%v/%s, хотим %s/%v/%s",
				i, got.EntityType, got.EntityID, got.Action,
				w.entityType, w.entityID, w.action)
		}
		if got.ActorID != owner {
			t.Errorf("строка %d: актор = %v, хотим %v", i, got.ActorID, owner)
		}
	}

	// Создание: before пуст, after с полями места.
	if string(rows[0].Before) != "null" {
		t.Errorf("before создания = %s, хотим null", rows[0].Before)
	}
	var created map[string]any
	if err := json.Unmarshal(rows[0].After, &created); err != nil {
		t.Fatalf("after создания не JSON: %v", err)
	}
	if created["kind"] != "country" || created["notes"] != "страна" || created["version"] != float64(1) {
		t.Errorf("after создания: получили %v", created)
	}

	// Правка места: before — старый тип, after — новый и версия + 1.
	var before, after map[string]any
	if err := json.Unmarshal(rows[4].Before, &before); err != nil {
		t.Fatalf("before правки не JSON: %v", err)
	}
	if err := json.Unmarshal(rows[4].After, &after); err != nil {
		t.Fatalf("after правки не JSON: %v", err)
	}
	if before["kind"] != "city" || after["kind"] != "town" {
		t.Errorf("история правки: before=%v after=%v", before["kind"], after["kind"])
	}
	if after["version"] != float64(updated.Version) {
		t.Errorf("версия в истории: получили %v, хотим %d", after["version"], updated.Version)
	}

	// Названия: создание и правка пишут поля названия, удаление — before.
	var nameCreated map[string]any
	if err := json.Unmarshal(rows[2].After, &nameCreated); err != nil {
		t.Fatalf("after создания названия не JSON: %v", err)
	}
	if nameCreated["name"] != "Санкт-Петербург" || nameCreated["placeId"] != city.ID.String() ||
		nameCreated["preferred"] != true {
		t.Errorf("after создания названия: получили %v", nameCreated)
	}
	var nameUpdated map[string]any
	if err := json.Unmarshal(rows[3].After, &nameUpdated); err != nil {
		t.Fatalf("after правки названия не JSON: %v", err)
	}
	if nameUpdated["name"] != "Петроград" {
		t.Errorf("after правки названия: получили %v", nameUpdated)
	}
	var nameDeleted map[string]any
	if err := json.Unmarshal(rows[5].Before, &nameDeleted); err != nil {
		t.Fatalf("before удаления названия не JSON: %v", err)
	}
	if nameDeleted["name"] != "Петроград" {
		t.Errorf("before удаления названия: получили %v", nameDeleted)
	}

	// Удаление места: before заполнен, after пуст.
	if string(rows[6].After) != "null" {
		t.Errorf("after удаления = %s, хотим null", rows[6].After)
	}
	var deletedPlace map[string]any
	if err := json.Unmarshal(rows[6].Before, &deletedPlace); err != nil {
		t.Fatalf("before удаления места не JSON: %v", err)
	}
	if deletedPlace["id"] != city.ID.String() || deletedPlace["kind"] != "town" {
		t.Errorf("before удаления места: получили %v", deletedPlace)
	}

	// Отклонённая операция историю не пополняет.
	beforeCount := len(rows)
	_, err = f.service.Create(ctx, owner, treeID, place.PlaceInput{
		ParentID: uuidPtr(uuid.New()), Kind: "village",
	})
	assertError(t, err, place.ErrValidation)
	if afterCount := len(f.revisions(treeID)); afterCount != beforeCount {
		t.Errorf("история после отказа: получили %d строк, хотим %d", afterCount, beforeCount)
	}
}

func TestPlaceRightsIntegration(t *testing.T) {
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
	ctx := f.t.Context()

	// researcher создаёт и правит.
	created, err := f.service.Create(ctx, researcher, treeID, place.PlaceInput{Kind: "city"})
	if err != nil {
		t.Fatalf("researcher Create: %v", err)
	}
	if _, err := f.service.Update(ctx, researcher, created.ID, place.PlaceInput{
		Kind: "town", Version: created.Version,
	}); err != nil {
		t.Fatalf("researcher Update: %v", err)
	}
	// researcher не удаляет.
	assertError(t, f.service.Delete(ctx, researcher, created.ID), place.ErrForbidden)

	// viewer только читает.
	if _, err := f.service.Get(ctx, viewer, created.ID); err != nil {
		t.Fatalf("viewer Get: %v", err)
	}
	if _, err := f.service.List(ctx, viewer, treeID, ""); err != nil {
		t.Fatalf("viewer List: %v", err)
	}
	_, err = f.service.AddName(ctx, viewer, created.ID, place.NameInput{Name: "Питер"})
	assertError(t, err, place.ErrForbidden)

	// editor удаляет созданное researcher.
	if err := f.service.Delete(ctx, editor, created.ID); err != nil {
		t.Fatalf("editor Delete: %v", err)
	}

	// owner (tree_admin) делает всё: создаёт, правит, удаляет.
	adminPlace, err := f.service.Create(ctx, owner, treeID, place.PlaceInput{Kind: "village"})
	if err != nil {
		t.Fatalf("owner Create: %v", err)
	}
	if err := f.service.Delete(ctx, owner, adminPlace.ID); err != nil {
		t.Fatalf("owner Delete: %v", err)
	}

	// Посторонний получает ErrNotFound на любую операцию.
	otherTreeID := f.tree(stranger)
	foreign := f.place(stranger, otherTreeID, place.PlaceInput{Kind: "city"})
	_, err = f.service.Get(ctx, owner, foreign.ID)
	assertError(t, err, place.ErrNotFound)
	_, err = f.service.Update(ctx, owner, foreign.ID, place.PlaceInput{Kind: "town"})
	assertError(t, err, place.ErrNotFound)
	assertError(t, f.service.Delete(ctx, owner, foreign.ID), place.ErrNotFound)
	_, err = f.service.Names(ctx, owner, foreign.ID)
	assertError(t, err, place.ErrNotFound)
	_, err = f.service.MapPoints(ctx, owner, otherTreeID)
	assertError(t, err, place.ErrNotFound)
}
