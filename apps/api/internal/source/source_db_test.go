package source_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/source"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// dbFixture готовит пул и сервис на реальной PostgreSQL. Без DATABASE_URL
// тесты пропускаются: гейт не требует базы, а интеграционная проверка не
// выдаёт себя за выполненную. Если база есть, но миграции 00010–00013 ещё не
// применены, тесты тоже пропускаются с явной пометкой.
type dbFixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	trees   *trees.Service
	service *source.Service
	users   []uuid.UUID
	treeIDs []uuid.UUID
}

func newDBFixture(t *testing.T) *dbFixture {
	t.Helper()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — интеграционные тесты источников пропущены")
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
		t.Fatalf("проверить схему источников: %v", err)
	}
	if len(missing) > 0 {
		pool.Close()
		t.Skipf("нет таблиц %s — миграции 00010–00013 не применены, интеграционные тесты источников пропущены",
			strings.Join(missing, ", "))
	}

	treeService := trees.NewService(pool)
	f := &dbFixture{
		t:       t,
		pool:    pool,
		trees:   treeService,
		service: source.NewService(pool, treeService, revision.New(pool)),
	}
	t.Cleanup(f.cleanup)
	return f
}

// missingTables перечисляет таблицы схемы источников, которых нет в базе.
func missingTables(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	required := []string{
		"app_user", "tree", "tree_member", "revision",
		"repository", "source", "citation", "place",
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
		id, "source-test-"+id.String()+"@example.invalid", "Тест")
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
	created, err := f.trees.Create(f.t.Context(), owner, "Семья "+uuid.NewString()[:8])
	if err != nil {
		f.t.Fatalf("создать дерево: %v", err)
	}
	f.treeIDs = append(f.treeIDs, created.ID)
	return created.ID
}

// member добавляет участника с ролью; повторное добавление владельца — no-op.
func (f *dbFixture) member(treeID, userID uuid.UUID, role authz.Role) {
	f.t.Helper()
	if err := f.trees.AddMember(f.t.Context(), treeID, userID, role); err != nil {
		f.t.Fatalf("добавить участника %v с ролью %q: %v", userID, role, err)
	}
}

// place создаёт место дерева напрямую: пакет источников только ссылается на
// справочник мест, а пакет мест пишется отдельной частью.
func (f *dbFixture) place(treeID uuid.UUID) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO place (id, tree_id, kind) VALUES ($1, $2, 'other')`, id, treeID)
	if err != nil {
		f.t.Fatalf("создать место: %v", err)
	}
	return id
}

// repository создаёт единицу хранения через сервис.
func (f *dbFixture) repository(actorID, treeID uuid.UUID, in source.RepositoryInput) source.Repository {
	f.t.Helper()
	created, err := f.service.CreateRepository(f.t.Context(), actorID, treeID, in)
	if err != nil {
		f.t.Fatalf("создать единицу хранения: %v", err)
	}
	return created
}

// sourceItem создаёт источник через сервис.
func (f *dbFixture) sourceItem(actorID, treeID uuid.UUID, in source.SourceInput) source.Source {
	f.t.Helper()
	created, err := f.service.CreateSource(f.t.Context(), actorID, treeID, in)
	if err != nil {
		f.t.Fatalf("создать источник: %v", err)
	}
	return created
}

// citation создаёт цитату через сервис.
func (f *dbFixture) citation(actorID, sourceID uuid.UUID, in source.CitationInput) source.Citation {
	f.t.Helper()
	created, err := f.service.CreateCitation(f.t.Context(), actorID, sourceID, in)
	if err != nil {
		f.t.Fatalf("создать цитату: %v", err)
	}
	return created
}

// ptrID возвращает указатель на идентификатор для необязательных ссылок.
func ptrID(id uuid.UUID) *uuid.UUID { return &id }

// intPtr возвращает указатель на год для необязательного поля источника.
func intPtr(value int) *int { return &value }

// softDeleted сообщает, выставлен ли у строки deleted_at.
func (f *dbFixture) softDeleted(table string, id uuid.UUID) bool {
	f.t.Helper()
	var deleted bool
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT deleted_at IS NOT NULL FROM `+table+` WHERE id = $1`, id).Scan(&deleted); err != nil {
		f.t.Fatalf("прочитать deleted_at таблицы %s: %v", table, err)
	}
	return deleted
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

// jsonObject разбирает before/after истории в объект для проверки полей.
func jsonObject(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("история не JSON-объект: %v; тело: %s", err, raw)
	}
	return value
}

// fragmentObject разбирает fragment в объект для сравнения без учёта порядка
// ключей jsonb.
func fragmentObject(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("fragment не JSON-объект: %v; тело: %s", err, raw)
	}
	return value
}

func TestRepositoryCreateGetListIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	researcher := f.user()
	viewer := f.user()
	stranger := f.user()

	treeID := f.tree(owner)
	f.member(treeID, researcher, authz.RoleResearcher)
	f.member(treeID, viewer, authz.RoleViewer)
	otherTreeID := f.tree(stranger)
	placeID := f.place(treeID)
	foreignPlace := f.place(otherTreeID)
	ctx := f.t.Context()

	archive := f.repository(researcher, treeID, source.RepositoryInput{
		Kind:          "archive",
		Name:          "  ЦГИА СПб  ",
		ReferenceCode: "  ф. 19  ",
		PlaceID:       &placeID,
		Notes:         "  архив  ",
	})
	if archive.ID == uuid.Nil || archive.TreeID != treeID {
		t.Errorf("архив: получили id=%v tree=%v", archive.ID, archive.TreeID)
	}
	if archive.Kind != "archive" || archive.Name != "ЦГИА СПб" ||
		archive.ReferenceCode != "ф. 19" || archive.Notes != "архив" {
		t.Errorf("поля архива: получили %+v", archive)
	}
	if archive.ParentID != nil {
		t.Errorf("родитель верхнего уровня: получили %v", archive.ParentID)
	}
	if archive.PlaceID == nil || *archive.PlaceID != placeID {
		t.Errorf("место хранения: получили %v, хотим %v", archive.PlaceID, placeID)
	}
	if archive.PlaceID != nil && *archive.PlaceID == foreignPlace {
		t.Error("место из чужого дерева попало в архив")
	}

	fond := f.repository(owner, treeID, source.RepositoryInput{
		Kind: "fond", Name: "Фонд 19", ParentID: &archive.ID,
	})
	opis := f.repository(owner, treeID, source.RepositoryInput{
		Kind: "opis", Name: "Опись 1", ParentID: &fond.ID,
	})
	delo := f.repository(owner, treeID, source.RepositoryInput{
		Kind: "delo", Name: "Дело 5", ParentID: &opis.ID, ReferenceCode: "ф. 19, оп. 1, д. 5",
	})
	if fond.ParentID == nil || *fond.ParentID != archive.ID {
		t.Errorf("родитель фонда: получили %v", fond.ParentID)
	}
	if delo.ParentID == nil || *delo.ParentID != opis.ID {
		t.Errorf("родитель дела: получили %v", delo.ParentID)
	}

	// Пустой вид — «other», как DEFAULT схемы.
	other := f.repository(owner, treeID, source.RepositoryInput{Name: "Разное"})
	if other.Kind != "other" {
		t.Errorf("вид по умолчанию: получили %q, хотим other", other.Kind)
	}

	got, err := f.service.GetRepository(ctx, viewer, delo.ID)
	if err != nil {
		t.Fatalf("GetRepository viewer: %v", err)
	}
	if got.ID != delo.ID || got.Name != "Дело 5" {
		t.Errorf("GetRepository: получили %+v", got)
	}

	list, err := f.service.ListRepositories(ctx, viewer, treeID)
	if err != nil {
		t.Fatalf("ListRepositories viewer: %v", err)
	}
	if len(list) != 5 {
		t.Fatalf("единиц хранения: получили %d, хотим 5", len(list))
	}
	seen := make(map[uuid.UUID]bool, len(list))
	for _, repository := range list {
		seen[repository.ID] = true
	}
	for _, want := range []uuid.UUID{archive.ID, fond.ID, opis.ID, delo.ID, other.ID} {
		if !seen[want] {
			t.Errorf("в списке нет единицы хранения %v", want)
		}
	}

	_, err = f.service.GetRepository(ctx, stranger, delo.ID)
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.ListRepositories(ctx, stranger, treeID)
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.GetRepository(ctx, owner, uuid.New())
	assertError(t, err, source.ErrNotFound)

	// Viewer видит архивную иерархию, но не создаёт её.
	_, err = f.service.CreateRepository(ctx, viewer, treeID, source.RepositoryInput{Name: "Ещё архив"})
	assertError(t, err, source.ErrForbidden)
}

func TestRepositoryValidationIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	stranger := f.user()
	treeID := f.tree(owner)
	otherTreeID := f.tree(stranger)
	ctx := f.t.Context()

	foreignRepository := f.repository(stranger, otherTreeID, source.RepositoryInput{Name: "Чужой архив"})
	foreignPlace := f.place(otherTreeID)
	missingPlace := uuid.New()

	root := f.repository(owner, treeID, source.RepositoryInput{
		Kind: "archive", Name: "Архив", ReferenceCode: "Ф. 1",
	})

	// Непустой шифр уникален в границах дерева.
	_, err := f.service.CreateRepository(ctx, owner, treeID, source.RepositoryInput{
		Name: "Другой архив", ReferenceCode: "Ф. 1",
	})
	assertError(t, err, source.ErrConflict)

	// Пустой шифр не участвует в проверке: единиц без шифра сколько угодно.
	f.repository(owner, treeID, source.RepositoryInput{Name: "Без шифра"})
	f.repository(owner, treeID, source.RepositoryInput{Name: "Тоже без шифра"})

	// Родитель и место обязаны быть в этом же дереве и не быть удалёнными.
	_, err = f.service.CreateRepository(ctx, owner, treeID, source.RepositoryInput{
		Name: "Фонд", ParentID: &foreignRepository.ID,
	})
	assertError(t, err, source.ErrValidation)

	missingParent := uuid.New()
	_, err = f.service.CreateRepository(ctx, owner, treeID, source.RepositoryInput{
		Name: "Фонд", ParentID: &missingParent,
	})
	assertError(t, err, source.ErrValidation)

	_, err = f.service.CreateRepository(ctx, owner, treeID, source.RepositoryInput{
		Name: "Архив с чужим местом", PlaceID: &foreignPlace,
	})
	assertError(t, err, source.ErrValidation)

	_, err = f.service.CreateRepository(ctx, owner, treeID, source.RepositoryInput{
		Name: "Архив с пропавшим местом", PlaceID: &missingPlace,
	})
	assertError(t, err, source.ErrValidation)

	// Циклы запрещены: архив нельзя вложить в собственное дело.
	fond := f.repository(owner, treeID, source.RepositoryInput{
		Kind: "fond", Name: "Фонд", ParentID: &root.ID,
	})
	delo := f.repository(owner, treeID, source.RepositoryInput{
		Kind: "delo", Name: "Дело", ParentID: &fond.ID,
	})
	_, err = f.service.UpdateRepository(ctx, owner, root.ID, source.RepositoryInput{
		Kind: "archive", Name: "Архив", ParentID: &delo.ID,
	})
	assertError(t, err, source.ErrValidation)

	_, err = f.service.UpdateRepository(ctx, owner, root.ID, source.RepositoryInput{
		Kind: "archive", Name: "Архив", ParentID: &root.ID,
	})
	assertError(t, err, source.ErrValidation)

	// Перенос без цикла разрешён: дело можно поднять прямо в архив.
	moved, err := f.service.UpdateRepository(ctx, owner, delo.ID, source.RepositoryInput{
		Kind: "delo", Name: "Дело", ParentID: &root.ID,
	})
	if err != nil {
		t.Fatalf("UpdateRepository без цикла: %v", err)
	}
	if moved.ParentID == nil || *moved.ParentID != root.ID {
		t.Errorf("родитель после переноса: получили %v", moved.ParentID)
	}

	// Правка не может сделать шифр дубликатом.
	_, err = f.service.UpdateRepository(ctx, owner, fond.ID, source.RepositoryInput{
		Kind: "fond", Name: "Фонд", ReferenceCode: "Ф. 1",
	})
	assertError(t, err, source.ErrConflict)

	// Неизвестный вид и пустое название отклоняются без обращения к базе.
	_, err = f.service.CreateRepository(ctx, owner, treeID, source.RepositoryInput{
		Kind: "archive_room", Name: "x",
	})
	assertValidation(t, err)
	_, err = f.service.CreateRepository(ctx, owner, treeID, source.RepositoryInput{Name: "   "})
	assertValidation(t, err)
}

func TestRepositoryDeleteIntegration(t *testing.T) {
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

	archive := f.repository(owner, treeID, source.RepositoryInput{Kind: "archive", Name: "Архив"})
	fond := f.repository(owner, treeID, source.RepositoryInput{
		Kind: "fond", Name: "Фонд", ParentID: &archive.ID,
	})

	// Иерархию сначала разбирают: ON DELETE RESTRICT в схеме, ErrConflict в API.
	err := f.service.DeleteRepository(ctx, editor, archive.ID)
	assertError(t, err, source.ErrConflict)
	assertError(t, f.service.DeleteRepository(ctx, researcher, fond.ID), source.ErrForbidden)
	assertError(t, f.service.DeleteRepository(ctx, viewer, fond.ID), source.ErrForbidden)
	assertError(t, f.service.DeleteRepository(ctx, stranger, fond.ID), source.ErrNotFound)

	// Источник переживает удаление учреждения: repository_id обнуляется.
	src := f.sourceItem(owner, treeID, source.SourceInput{
		Title: "Метрика", RepositoryID: &fond.ID,
	})
	if err := f.service.DeleteRepository(ctx, editor, fond.ID); err != nil {
		t.Fatalf("DeleteRepository редактором: %v", err)
	}

	detached, err := f.service.GetSource(ctx, owner, src.ID)
	if err != nil {
		t.Fatalf("источник после удаления архива: %v", err)
	}
	if detached.RepositoryID != nil {
		t.Errorf("repository_id должен обнулиться, получили %v", detached.RepositoryID)
	}
	if !f.softDeleted("repository", fond.ID) {
		t.Error("мягкое удаление не выставило deleted_at единицы хранения")
	}
	if f.softDeleted("source", src.ID) {
		t.Error("удаление архива не должно удалять источник")
	}

	// Отвязка источника — изменение источника и попадает в историю.
	var detachRowFound bool
	for _, row := range f.revisions(treeID) {
		if row.EntityType != source.EntityTypeSource || row.EntityID != src.ID ||
			row.Action != revision.ActionUpdate {
			continue
		}
		before := jsonObject(t, row.Before)
		after := jsonObject(t, row.After)
		if before["repositoryId"] != fond.ID.String() {
			t.Errorf("before отвязки: repositoryId = %v, хотим %v", before["repositoryId"], fond.ID)
		}
		if after["repositoryId"] != nil {
			t.Errorf("after отвязки: repositoryId = %v, хотим null", after["repositoryId"])
		}
		detachRowFound = true
	}
	if !detachRowFound {
		t.Error("в истории нет строки отвязки источника от удалённой единицы хранения")
	}

	_, err = f.service.GetRepository(ctx, owner, fond.ID)
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.ListRepositories(ctx, owner, treeID)
	if err != nil {
		t.Fatalf("ListRepositories после удаления: %v", err)
	}
	assertError(t, f.service.DeleteRepository(ctx, editor, fond.ID), source.ErrNotFound)

	// После удаления фонда архив можно удалить: неудалённых детей не осталось.
	if err := f.service.DeleteRepository(ctx, editor, archive.ID); err != nil {
		t.Fatalf("DeleteRepository архива после фонда: %v", err)
	}
}

func TestSourceCreateGetListIntegration(t *testing.T) {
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
	ctx := f.t.Context()

	repository := f.repository(owner, treeID, source.RepositoryInput{Kind: "archive", Name: "Архив"})
	foreignRepository := f.repository(stranger, otherTreeID, source.RepositoryInput{Name: "Чужой архив"})
	missingRepository := uuid.New()
	year := 1900

	created := f.sourceItem(researcher, treeID, source.SourceInput{
		RepositoryID:     &repository.ID,
		Kind:             "document",
		Title:            "  Метрическая книга  ",
		Author:           "  Иван Петров  ",
		Publication:      "  Сборник  ",
		Year:             &year,
		URL:              "  https://example.org/record  ",
		ArchiveReference: "  ф. 19, д. 1  ",
		License:          "  CC0  ",
		AccessTerms:      "  свободно  ",
		Notes:            "  запись о рождении  ",
	})
	if created.ID == uuid.Nil || created.TreeID != treeID {
		t.Errorf("источник: получили id=%v tree=%v", created.ID, created.TreeID)
	}
	if created.RepositoryID == nil || *created.RepositoryID != repository.ID {
		t.Errorf("архив источника: получили %v", created.RepositoryID)
	}
	if created.Kind != "document" || created.Title != "Метрическая книга" ||
		created.Author != "Иван Петров" || created.Publication != "Сборник" ||
		created.URL != "https://example.org/record" ||
		created.ArchiveReference != "ф. 19, д. 1" ||
		created.License != "CC0" || created.AccessTerms != "свободно" ||
		created.Notes != "запись о рождении" {
		t.Errorf("поля источника: получили %+v", created)
	}
	if created.Year == nil || *created.Year != 1900 {
		t.Errorf("год: получили %v", created.Year)
	}

	// Умолчания: вид other, архив и год не заданы.
	other := f.sourceItem(owner, treeID, source.SourceInput{Title: "Без вида"})
	if other.Kind != "other" || other.RepositoryID != nil || other.Year != nil {
		t.Errorf("умолчания источника: получили %+v", other)
	}

	got, err := f.service.GetSource(ctx, viewer, created.ID)
	if err != nil {
		t.Fatalf("GetSource viewer: %v", err)
	}
	if got.ID != created.ID || got.Title != created.Title {
		t.Errorf("GetSource: получили %+v", got)
	}

	list, err := f.service.ListSources(ctx, viewer, treeID)
	if err != nil {
		t.Fatalf("ListSources viewer: %v", err)
	}
	if len(list) != 2 {
		t.Errorf("источников: получили %d, хотим 2", len(list))
	}

	// Фильтр ?q= ищет по названию внутри дерева.
	found, err := f.service.SearchSources(ctx, viewer, treeID, "метрич")
	if err != nil {
		t.Fatalf("SearchSources: %v", err)
	}
	if len(found) != 1 || found[0].ID != created.ID {
		t.Errorf("поиск источников: получили %+v", found)
	}
	empty, err := f.service.SearchSources(ctx, viewer, treeID, "   ")
	if err != nil {
		t.Fatalf("SearchSources с пустым запросом: %v", err)
	}
	if len(empty) != 2 {
		t.Errorf("пустой запрос: получили %d источников, хотим 2", len(empty))
	}

	_, err = f.service.GetSource(ctx, stranger, created.ID)
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.ListSources(ctx, stranger, treeID)
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.SearchSources(ctx, stranger, treeID, "метрич")
	assertError(t, err, source.ErrNotFound)

	// Ссылка на архив и обязательное название проверяются до записи.
	_, err = f.service.CreateSource(ctx, owner, treeID, source.SourceInput{
		Title: "Из чужого архива", RepositoryID: &foreignRepository.ID,
	})
	assertError(t, err, source.ErrValidation)
	_, err = f.service.CreateSource(ctx, owner, treeID, source.SourceInput{
		Title: "Из пропавшего архива", RepositoryID: &missingRepository,
	})
	assertError(t, err, source.ErrValidation)
	_, err = f.service.CreateSource(ctx, owner, treeID, source.SourceInput{Title: "   "})
	assertValidation(t, err)

	// Researcher правит, но не удаляет; viewer не создаёт.
	newYear := 1910
	updated, err := f.service.UpdateSource(ctx, researcher, created.ID, source.SourceInput{
		Kind:  "book",
		Title: "  Книга памяти  ",
		Year:  &newYear,
	})
	if err != nil {
		t.Fatalf("UpdateSource researcher: %v", err)
	}
	if updated.Kind != "book" || updated.Title != "Книга памяти" ||
		updated.RepositoryID != nil || updated.Year == nil || *updated.Year != 1910 {
		t.Errorf("поля после правки: получили %+v", updated)
	}
	if updated.Author != "" || updated.URL != "" {
		t.Errorf("PATCH должен заменять поля целиком, получили %+v", updated)
	}

	_, err = f.service.UpdateSource(ctx, viewer, created.ID, source.SourceInput{Title: "x"})
	assertError(t, err, source.ErrForbidden)
	_, err = f.service.CreateSource(ctx, viewer, treeID, source.SourceInput{Title: "x"})
	assertError(t, err, source.ErrForbidden)
	_, err = f.service.CreateSource(ctx, stranger, treeID, source.SourceInput{Title: "x"})
	assertError(t, err, source.ErrNotFound)

	assertError(t, f.service.DeleteSource(ctx, researcher, created.ID), source.ErrForbidden)
	if err := f.service.DeleteSource(ctx, editor, created.ID); err != nil {
		t.Fatalf("DeleteSource редактором: %v", err)
	}
	_, err = f.service.GetSource(ctx, owner, created.ID)
	assertError(t, err, source.ErrNotFound)
	assertError(t, f.service.DeleteSource(ctx, editor, created.ID), source.ErrNotFound)
}

func TestCitationCreateGetListIntegration(t *testing.T) {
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
	ctx := f.t.Context()

	parent := f.sourceItem(owner, treeID, source.SourceInput{Title: "Метрика"})
	foreignSource := f.sourceItem(stranger, otherTreeID, source.SourceInput{Title: "Чужой источник"})

	created := f.citation(researcher, parent.ID, source.CitationInput{
		Page:           "  12  ",
		Sheet:          "  12 об.  ",
		Quote:          "  родился сын Иоанн  ",
		Interpretation: "  сын, родился в 1900  ",
		Fragment:       json.RawMessage(`{"x": 0.25, "y": 0.5, "page": 1}`),
	})
	if created.ID == uuid.Nil || created.TreeID != treeID || created.SourceID != parent.ID {
		t.Errorf("цитата: получили %+v", created)
	}
	if created.Page != "12" || created.Sheet != "12 об." ||
		created.Quote != "родился сын Иоанн" ||
		created.Interpretation != "сын, родился в 1900" {
		t.Errorf("поля цитаты не обрезаны: получили %+v", created)
	}
	fragment := fragmentObject(t, created.Fragment)
	if fragment["x"] != 0.25 || fragment["y"] != 0.5 || fragment["page"] != float64(1) {
		t.Errorf("fragment: получили %v", fragment)
	}

	// null и отсутствующий fragment означают «фрагмент не выделен».
	nullFragment := f.citation(owner, parent.ID, source.CitationInput{
		Page: "1", Fragment: json.RawMessage(`null`),
	})
	if nullFragment.Fragment != nil {
		t.Errorf("null fragment: получили %q, хотим nil", nullFragment.Fragment)
	}
	emptyFragment := f.citation(owner, parent.ID, source.CitationInput{Quote: "без фрагмента"})
	if emptyFragment.Fragment != nil {
		t.Errorf("пустой fragment: получили %q, хотим nil", emptyFragment.Fragment)
	}

	list, err := f.service.ListCitations(ctx, viewer, parent.ID)
	if err != nil {
		t.Fatalf("ListCitations viewer: %v", err)
	}
	if len(list) != 3 {
		t.Errorf("цитат: получили %d, хотим 3", len(list))
	}

	got, err := f.service.GetCitation(ctx, viewer, created.ID)
	if err != nil {
		t.Fatalf("GetCitation viewer: %v", err)
	}
	if got.ID != created.ID || got.Quote != created.Quote {
		t.Errorf("GetCitation: получили %+v", got)
	}

	_, err = f.service.GetCitation(ctx, stranger, created.ID)
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.ListCitations(ctx, stranger, parent.ID)
	assertError(t, err, source.ErrNotFound)
	// Чужой источник: owner состоит в другом дереве и не видит источник.
	_, err = f.service.ListCitations(ctx, owner, foreignSource.ID)
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.CreateCitation(ctx, owner, foreignSource.ID, source.CitationInput{Quote: "x"})
	assertError(t, err, source.ErrNotFound)

	// Reader не создаёт и не правит цитаты.
	_, err = f.service.CreateCitation(ctx, viewer, parent.ID, source.CitationInput{Quote: "x"})
	assertError(t, err, source.ErrForbidden)
	_, err = f.service.UpdateCitation(ctx, viewer, created.ID, source.CitationInput{Quote: "x"})
	assertError(t, err, source.ErrForbidden)

	updated, err := f.service.UpdateCitation(ctx, researcher, created.ID, source.CitationInput{
		Page:           "  13  ",
		Quote:          "  запись  ",
		Interpretation: "  уточнено  ",
		Fragment:       json.RawMessage(`{"x": 1}`),
	})
	if err != nil {
		t.Fatalf("UpdateCitation researcher: %v", err)
	}
	if updated.Page != "13" || updated.Quote != "запись" || updated.Sheet != "" {
		t.Errorf("поля после правки: получили %+v", updated)
	}
	if value := fragmentObject(t, updated.Fragment); value["x"] != float64(1) {
		t.Errorf("fragment после правки: получили %v", value)
	}

	cleared, err := f.service.UpdateCitation(ctx, owner, created.ID, source.CitationInput{Page: "13"})
	if err != nil {
		t.Fatalf("UpdateCitation с очисткой fragment: %v", err)
	}
	if cleared.Fragment != nil {
		t.Errorf("fragment после очистки: получили %q, хотим nil", cleared.Fragment)
	}

	_, err = f.service.UpdateCitation(ctx, owner, created.ID, source.CitationInput{
		Fragment: json.RawMessage(`{"x":`),
	})
	assertValidation(t, err)

	assertError(t, f.service.DeleteCitation(ctx, researcher, nullFragment.ID), source.ErrForbidden)
	assertError(t, f.service.DeleteCitation(ctx, viewer, nullFragment.ID), source.ErrForbidden)
	assertError(t, f.service.DeleteCitation(ctx, stranger, nullFragment.ID), source.ErrNotFound)
	if err := f.service.DeleteCitation(ctx, editor, nullFragment.ID); err != nil {
		t.Fatalf("DeleteCitation редактором: %v", err)
	}
	_, err = f.service.GetCitation(ctx, owner, nullFragment.ID)
	assertError(t, err, source.ErrNotFound)
	if !f.softDeleted("citation", nullFragment.ID) {
		t.Error("мягкое удаление цитаты не выставило deleted_at")
	}
}

func TestSourceDeleteCascadeIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	editor := f.user()
	researcher := f.user()

	treeID := f.tree(owner)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, researcher, authz.RoleResearcher)
	ctx := f.t.Context()

	parent := f.sourceItem(owner, treeID, source.SourceInput{Title: "Метрика"})
	first := f.citation(owner, parent.ID, source.CitationInput{Quote: "первая"})
	second := f.citation(owner, parent.ID, source.CitationInput{Quote: "вторая"})

	assertError(t, f.service.DeleteSource(ctx, researcher, parent.ID), source.ErrForbidden)
	if err := f.service.DeleteSource(ctx, editor, parent.ID); err != nil {
		t.Fatalf("DeleteSource редактором: %v", err)
	}

	_, err := f.service.GetSource(ctx, owner, parent.ID)
	assertError(t, err, source.ErrNotFound)
	for _, citation := range []source.Citation{first, second} {
		_, err := f.service.GetCitation(ctx, owner, citation.ID)
		assertError(t, err, source.ErrNotFound)
		if !f.softDeleted("citation", citation.ID) {
			t.Errorf("каскад не удалил цитату %v", citation.ID)
		}
	}
	_, err = f.service.ListCitations(ctx, owner, parent.ID)
	assertError(t, err, source.ErrNotFound)
	if !f.softDeleted("source", parent.ID) {
		t.Error("мягкое удаление источника не выставило deleted_at")
	}

	// История: две цитаты и сам источник.
	var citationDeletes, sourceDeletes int
	for _, row := range f.revisions(treeID) {
		switch {
		case row.EntityType == source.EntityTypeCitation && row.Action == revision.ActionDelete:
			citationDeletes++
		case row.EntityType == source.EntityTypeSource && row.Action == revision.ActionDelete:
			sourceDeletes++
		}
	}
	if citationDeletes != 2 {
		t.Errorf("удалений цитат в истории: получили %d, хотим 2", citationDeletes)
	}
	if sourceDeletes != 1 {
		t.Errorf("удалений источника в истории: получили %d, хотим 1", sourceDeletes)
	}
}

func TestRevisionHistoryIntegration(t *testing.T) {
	f := newDBFixture(t)
	owner := f.user()
	treeID := f.tree(owner)
	ctx := f.t.Context()

	repository := f.repository(owner, treeID, source.RepositoryInput{
		Kind: "archive", Name: "Архив", ReferenceCode: "Ф. 1",
	})
	updatedRepository, err := f.service.UpdateRepository(ctx, owner, repository.ID,
		source.RepositoryInput{Kind: "library", Name: "Библиотека"})
	if err != nil {
		t.Fatalf("UpdateRepository: %v", err)
	}

	parent := f.sourceItem(owner, treeID, source.SourceInput{
		Title: "Метрика", RepositoryID: &repository.ID, Year: intPtr(1900),
	})
	updatedSource, err := f.service.UpdateSource(ctx, owner, parent.ID, source.SourceInput{
		Title: "Метрика, том 2", Year: intPtr(1901),
	})
	if err != nil {
		t.Fatalf("UpdateSource: %v", err)
	}

	citation := f.citation(owner, parent.ID, source.CitationInput{
		Page: "12", Quote: "родился", Fragment: json.RawMessage(`{"x":0.1}`),
	})
	updatedCitation, err := f.service.UpdateCitation(ctx, owner, citation.ID,
		source.CitationInput{Page: "13", Quote: "родился сын"})
	if err != nil {
		t.Fatalf("UpdateCitation: %v", err)
	}
	if err := f.service.DeleteCitation(ctx, owner, citation.ID); err != nil {
		t.Fatalf("DeleteCitation: %v", err)
	}
	if err := f.service.DeleteSource(ctx, owner, parent.ID); err != nil {
		t.Fatalf("DeleteSource: %v", err)
	}
	if err := f.service.DeleteRepository(ctx, owner, repository.ID); err != nil {
		t.Fatalf("DeleteRepository: %v", err)
	}

	rows := f.revisions(treeID)
	want := []struct {
		entityType string
		entityID   uuid.UUID
		action     string
	}{
		{source.EntityTypeRepository, repository.ID, revision.ActionCreate},
		{source.EntityTypeRepository, repository.ID, revision.ActionUpdate},
		{source.EntityTypeSource, parent.ID, revision.ActionCreate},
		{source.EntityTypeSource, parent.ID, revision.ActionUpdate},
		{source.EntityTypeCitation, citation.ID, revision.ActionCreate},
		{source.EntityTypeCitation, citation.ID, revision.ActionUpdate},
		{source.EntityTypeCitation, citation.ID, revision.ActionDelete},
		{source.EntityTypeSource, parent.ID, revision.ActionDelete},
		{source.EntityTypeRepository, repository.ID, revision.ActionDelete},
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

	// Создание архива: before пуст, after заполнен.
	if string(rows[0].Before) != "null" {
		t.Errorf("before создания = %s, хотим null", rows[0].Before)
	}
	createdRepository := jsonObject(t, rows[0].After)
	if createdRepository["name"] != "Архив" || createdRepository["referenceCode"] != "Ф. 1" {
		t.Errorf("after создания архива: получили %v", createdRepository)
	}

	// Правка архива: before — прежние значения, after — новые.
	beforeRepository := jsonObject(t, rows[1].Before)
	afterRepository := jsonObject(t, rows[1].After)
	if beforeRepository["kind"] != "archive" || beforeRepository["name"] != "Архив" {
		t.Errorf("before правки архива: получили %v", beforeRepository)
	}
	if afterRepository["kind"] != "library" || afterRepository["name"] != "Библиотека" {
		t.Errorf("after правки архива: получили %v", afterRepository)
	}

	// Источник: before правки хранит старый год и архив, after — новый.
	beforeSource := jsonObject(t, rows[3].Before)
	afterSource := jsonObject(t, rows[3].After)
	if beforeSource["year"] != float64(1900) || beforeSource["repositoryId"] != repository.ID.String() {
		t.Errorf("before правки источника: получили %v", beforeSource)
	}
	if afterSource["year"] != float64(1901) || afterSource["repositoryId"] != nil {
		t.Errorf("after правки источника: получили %v", afterSource)
	}

	// Цитата: fragment виден в истории создания и правки.
	createdCitation := jsonObject(t, rows[4].After)
	if createdCitation["page"] != "12" || createdCitation["quote"] != "родился" {
		t.Errorf("after создания цитаты: получили %v", createdCitation)
	}
	fragment := jsonObject(t, rows[4].After)
	if _, ok := fragment["fragment"]; !ok {
		t.Errorf("в истории создания цитаты нет fragment: %v", fragment)
	}
	beforeCitation := jsonObject(t, rows[5].Before)
	afterCitation := jsonObject(t, rows[5].After)
	if beforeCitation["page"] != "12" || afterCitation["page"] != "13" {
		t.Errorf("история правки цитаты: before=%v after=%v",
			beforeCitation["page"], afterCitation["page"])
	}
	if updatedCitation.Page != "13" || updatedSource.Title != "Метрика, том 2" ||
		updatedRepository.Kind != "library" {
		t.Errorf("возвращённые значения не совпали: %+v %+v %+v",
			updatedRepository, updatedSource, updatedCitation)
	}

	// Удаление архива: after пуст.
	if string(rows[8].After) != "null" {
		t.Errorf("after удаления архива = %s, хотим null", rows[8].After)
	}

	// Отклонённая операция (дубликат шифра) историю не пополняет.
	other := f.repository(owner, treeID, source.RepositoryInput{Name: "Второй архив", ReferenceCode: "Ф. 2"})
	if other.ReferenceCode != "Ф. 2" {
		t.Fatalf("шифр второго архива: получили %q", other.ReferenceCode)
	}
	beforeCount := len(f.revisions(treeID))
	_, err = f.service.CreateRepository(ctx, owner, treeID, source.RepositoryInput{
		Name: "Дубль", ReferenceCode: "Ф. 2",
	})
	assertError(t, err, source.ErrConflict)
	if afterCount := len(f.revisions(treeID)); afterCount != beforeCount {
		t.Errorf("история после отказа: получили %d строк, хотим %d", afterCount, beforeCount)
	}
}

func TestAccessMatrixIntegration(t *testing.T) {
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
	ctx := f.t.Context()

	// Researcher создаёт и правит все три сущности.
	repository := f.repository(researcher, treeID, source.RepositoryInput{Name: "Архив"})
	parent := f.sourceItem(researcher, treeID, source.SourceInput{Title: "Источник"})
	citation := f.citation(researcher, parent.ID, source.CitationInput{Quote: "цитата"})

	if _, err := f.service.UpdateRepository(ctx, researcher, repository.ID,
		source.RepositoryInput{Name: "Архив, уточнено"}); err != nil {
		t.Fatalf("researcher UpdateRepository: %v", err)
	}
	if _, err := f.service.UpdateSource(ctx, researcher, parent.ID,
		source.SourceInput{Title: "Источник, уточнено"}); err != nil {
		t.Fatalf("researcher UpdateSource: %v", err)
	}
	if _, err := f.service.UpdateCitation(ctx, researcher, citation.ID,
		source.CitationInput{Quote: "цитата, уточнено"}); err != nil {
		t.Fatalf("researcher UpdateCitation: %v", err)
	}

	// Viewer читает, но не меняет и не удаляет.
	if _, err := f.service.GetRepository(ctx, viewer, repository.ID); err != nil {
		t.Errorf("viewer GetRepository: %v", err)
	}
	if _, err := f.service.GetSource(ctx, viewer, parent.ID); err != nil {
		t.Errorf("viewer GetSource: %v", err)
	}
	if _, err := f.service.GetCitation(ctx, viewer, citation.ID); err != nil {
		t.Errorf("viewer GetCitation: %v", err)
	}
	_, err := f.service.CreateRepository(ctx, viewer, treeID, source.RepositoryInput{Name: "x"})
	assertError(t, err, source.ErrForbidden)
	_, err = f.service.CreateSource(ctx, viewer, treeID, source.SourceInput{Title: "x"})
	assertError(t, err, source.ErrForbidden)
	_, err = f.service.CreateCitation(ctx, viewer, parent.ID, source.CitationInput{Quote: "x"})
	assertError(t, err, source.ErrForbidden)
	_, err = f.service.UpdateRepository(ctx, viewer, repository.ID, source.RepositoryInput{Name: "x"})
	assertError(t, err, source.ErrForbidden)
	_, err = f.service.UpdateSource(ctx, viewer, parent.ID, source.SourceInput{Title: "x"})
	assertError(t, err, source.ErrForbidden)
	_, err = f.service.UpdateCitation(ctx, viewer, citation.ID, source.CitationInput{Quote: "x"})
	assertError(t, err, source.ErrForbidden)
	assertError(t, f.service.DeleteRepository(ctx, viewer, repository.ID), source.ErrForbidden)
	assertError(t, f.service.DeleteSource(ctx, viewer, parent.ID), source.ErrForbidden)
	assertError(t, f.service.DeleteCitation(ctx, viewer, citation.ID), source.ErrForbidden)

	// Researcher не удаляет: это право editor и tree_admin.
	assertError(t, f.service.DeleteRepository(ctx, researcher, repository.ID), source.ErrForbidden)
	assertError(t, f.service.DeleteSource(ctx, researcher, parent.ID), source.ErrForbidden)
	assertError(t, f.service.DeleteCitation(ctx, researcher, citation.ID), source.ErrForbidden)

	// Посторонний не видит ни дерева, ни сущностей.
	_, err = f.service.GetRepository(ctx, stranger, repository.ID)
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.GetSource(ctx, stranger, parent.ID)
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.GetCitation(ctx, stranger, citation.ID)
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.CreateRepository(ctx, stranger, treeID, source.RepositoryInput{Name: "x"})
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.CreateSource(ctx, stranger, treeID, source.SourceInput{Title: "x"})
	assertError(t, err, source.ErrNotFound)
	_, err = f.service.UpdateRepository(ctx, stranger, repository.ID, source.RepositoryInput{Name: "x"})
	assertError(t, err, source.ErrNotFound)
	assertError(t, f.service.DeleteCitation(ctx, stranger, citation.ID), source.ErrNotFound)

	// Editor удаляет всё три сущности.
	if err := f.service.DeleteCitation(ctx, editor, citation.ID); err != nil {
		t.Fatalf("editor DeleteCitation: %v", err)
	}
	if err := f.service.DeleteSource(ctx, editor, parent.ID); err != nil {
		t.Fatalf("editor DeleteSource: %v", err)
	}
	if err := f.service.DeleteRepository(ctx, editor, repository.ID); err != nil {
		t.Fatalf("editor DeleteRepository: %v", err)
	}
}
