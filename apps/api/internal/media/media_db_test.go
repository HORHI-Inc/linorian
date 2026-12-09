package media_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/media"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/storage"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// testPNG — сигнатура PNG: DetectContentType довольно первых восьми байт,
// декодировать изображение сервис не обязан.
var testPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")

// testPDF — сигнатура PDF.
var testPDF = []byte("%PDF-1.7\n%\xe2\xe3\xcf\xd3\n")

// mediaFixture готовит пул, сервис и временное хранилище на реальной
// PostgreSQL. Без DATABASE_URL тесты пропускаются: гейт не требует базы, а
// интеграционная проверка не выдаёт себя за выполненную. Если база есть, но
// миграции 00011 (и её зависимости) не применены, тесты тоже пропускаются с
// явной пометкой — молча зелёными они не становятся.
type mediaFixture struct {
	t       *testing.T
	pool    *pgxpool.Pool
	trees   *trees.Service
	service *media.Service
	root    string
	users   []uuid.UUID
	treeIDs []uuid.UUID
}

func newMediaFixture(t *testing.T) *mediaFixture {
	t.Helper()

	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		t.Skip("DATABASE_URL не задан — интеграционные тесты медиа пропущены")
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
		t.Fatalf("проверить схему медиа: %v", err)
	}
	if len(missing) > 0 {
		pool.Close()
		t.Skipf("нет таблиц %s — миграции 00010–00012 не применены, интеграционные тесты медиа пропущены",
			strings.Join(missing, ", "))
	}

	root := t.TempDir()
	store, err := storage.NewLocal(root)
	if err != nil {
		pool.Close()
		t.Fatalf("локальное хранилище: %v", err)
	}
	treeService := trees.NewService(pool)
	f := &mediaFixture{
		t:       t,
		pool:    pool,
		trees:   treeService,
		service: media.NewService(pool, treeService, store, revision.New(pool)),
		root:    root,
	}
	t.Cleanup(f.cleanup)
	return f
}

// missingTables перечисляет таблицы, без которых интеграционный тест медиа
// бессмыслен: сам media_object/media_link, журнал, деревья и цели привязок.
func missingTables(ctx context.Context, pool *pgxpool.Pool) ([]string, error) {
	required := []string{
		"app_user", "tree", "tree_member", "person", "family_union",
		"genealogy_event", "source", "citation", "place", "revision",
		"media_object", "media_link",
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

// cleanup удаляет созданные тестом данные: историю, деревья (каскадом медиа) и
// учётные записи.
func (f *mediaFixture) cleanup() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	for _, id := range f.treeIDs {
		_, _ = f.pool.Exec(ctx, `DELETE FROM revision WHERE tree_id = $1`, id)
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
func (f *mediaFixture) user() uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO app_user (id, email, display_name) VALUES ($1, $2, $3)`,
		id, "media-test-"+id.String()+"@example.invalid", "Тест")
	if err != nil {
		f.t.Fatalf("создать пользователя: %v", err)
	}
	f.users = append(f.users, id)
	return id
}

// tree создаёт дерево через сервис деревьев (владелец сразу tree_admin).
func (f *mediaFixture) tree(owner uuid.UUID) uuid.UUID {
	f.t.Helper()
	tree, err := f.trees.Create(f.t.Context(), owner, "Семья "+uuid.NewString()[:8])
	if err != nil {
		f.t.Fatalf("создать дерево: %v", err)
	}
	f.treeIDs = append(f.treeIDs, tree.ID)
	return tree.ID
}

// member добавляет участника с ролью.
func (f *mediaFixture) member(treeID, userID uuid.UUID, role authz.Role) {
	f.t.Helper()
	if err := f.trees.AddMember(f.t.Context(), treeID, userID, role); err != nil {
		f.t.Fatalf("добавить участника %v с ролью %q: %v", userID, role, err)
	}
}

// person создаёт персону дерева напрямую: тесту медиа важна только привязка.
func (f *mediaFixture) person(treeID uuid.UUID) uuid.UUID {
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

// source создаёт источник дерева.
func (f *mediaFixture) source(treeID uuid.UUID, title string) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	_, err := f.pool.Exec(f.t.Context(), `
INSERT INTO source (id, tree_id, kind, title) VALUES ($1, $2, 'document', $3)`,
		id, treeID, title)
	if err != nil {
		f.t.Fatalf("создать источник: %v", err)
	}
	return id
}

// upload загружает файл через сервис.
func (f *mediaFixture) upload(actorID, treeID uuid.UUID, in media.UploadInput, data []byte) (media.Object, bool, error) {
	f.t.Helper()
	return f.service.Upload(f.t.Context(), actorID, treeID, in, bytes.NewReader(data))
}

// filePath возвращает путь оригинала на диске по storage_key.
func (f *mediaFixture) filePath(object media.Object) string {
	return filepath.Join(f.root, filepath.FromSlash(object.StorageKey))
}

// objectCount считает неудалённые объекты дерева напрямую в базе.
func (f *mediaFixture) objectCount(treeID uuid.UUID) int {
	f.t.Helper()
	var count int
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM media_object WHERE tree_id = $1 AND deleted_at IS NULL`, treeID).
		Scan(&count); err != nil {
		f.t.Fatalf("посчитать объекты: %v", err)
	}
	return count
}

// revisionCount считает строки истории по типу сущности и действию.
func (f *mediaFixture) revisionCount(treeID uuid.UUID, entityType, action string) int {
	f.t.Helper()
	var count int
	if err := f.pool.QueryRow(f.t.Context(), `
SELECT count(*) FROM revision
WHERE tree_id = $1 AND entity_type = $2 AND action = $3`, treeID, entityType, action).
		Scan(&count); err != nil {
		f.t.Fatalf("посчитать историю: %v", err)
	}
	return count
}

// countFiles считает файлы в хранилище.
func (f *mediaFixture) countFiles() int {
	f.t.Helper()
	count := 0
	err := filepath.WalkDir(f.root, func(_ string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			count++
		}
		return nil
	})
	if err != nil {
		f.t.Fatalf("обойти хранилище: %v", err)
	}
	return count
}

func TestUploadDeduplicationAndStorage(t *testing.T) {
	f := newMediaFixture(t)
	admin := f.user()
	treeID := f.tree(admin)

	first, created, err := f.upload(admin, treeID, media.UploadInput{OriginalName: "scan.png"}, testPNG)
	if err != nil {
		t.Fatalf("первая загрузка: %v", err)
	}
	if !created {
		t.Fatal("первая загрузка не создала объект")
	}
	if first.Kind != "photo" || first.Mime != "image/png" {
		t.Fatalf("kind/mime = %q/%q", first.Kind, first.Mime)
	}
	if first.SizeBytes != int64(len(testPNG)) {
		t.Fatalf("size = %d, хотим %d", first.SizeBytes, len(testPNG))
	}
	if len(first.SHA256) != 64 {
		t.Fatalf("sha256 = %q", first.SHA256)
	}
	wantKey := treeID.String() + "/" + first.SHA256[:2] + "/" + first.SHA256 + ".png"
	if first.StorageKey != wantKey {
		t.Fatalf("storageKey = %q, хотим %q", first.StorageKey, wantKey)
	}
	if first.UploadedBy == nil || *first.UploadedBy != admin {
		t.Fatalf("uploadedBy = %v", first.UploadedBy)
	}
	if first.SourceID != nil {
		t.Fatalf("sourceId = %v, хотим nil", first.SourceID)
	}
	if got := f.countFiles(); got != 1 {
		t.Fatalf("файлов в хранилище = %d, хотим 1", got)
	}
	onDisk, err := os.ReadFile(f.filePath(first))
	if err != nil {
		t.Fatalf("оригинал на диске: %v", err)
	}
	if !bytes.Equal(onDisk, testPNG) {
		t.Fatal("содержимое на диске не совпадает с загруженным")
	}

	// Повторная загрузка того же файла: тот же объект, второй файл не пишется.
	second, created, err := f.upload(admin, treeID, media.UploadInput{OriginalName: "копия.png"}, testPNG)
	if err != nil {
		t.Fatalf("повторная загрузка: %v", err)
	}
	if created {
		t.Fatal("дедупликация создала второй объект")
	}
	if second.ID != first.ID {
		t.Fatalf("дедупликация вернула %v, хотим %v", second.ID, first.ID)
	}
	if got := f.objectCount(treeID); got != 1 {
		t.Fatalf("объектов = %d, хотим 1", got)
	}
	if got := f.countFiles(); got != 1 {
		t.Fatalf("файлов после дедупликации = %d, хотим 1", got)
	}

	// То же содержимое в другом дереве — отдельный объект.
	otherAdmin := f.user()
	otherTree := f.tree(otherAdmin)
	foreign, created, err := f.upload(otherAdmin, otherTree, media.UploadInput{}, testPNG)
	if err != nil {
		t.Fatalf("загрузка в другое дерево: %v", err)
	}
	if !created || foreign.ID == first.ID {
		t.Fatal("в другом дереве ожидали новый объект")
	}

	// PDF получает kind document и отдельный ключ.
	pdf, created, err := f.upload(admin, treeID, media.UploadInput{OriginalName: "дело.pdf"}, testPDF)
	if err != nil || !created {
		t.Fatalf("загрузка PDF: %v, created=%v", err, created)
	}
	if pdf.Kind != "document" || pdf.Mime != "application/pdf" {
		t.Fatalf("PDF kind/mime = %q/%q", pdf.Kind, pdf.Mime)
	}
	if !strings.HasSuffix(pdf.StorageKey, ".pdf") {
		t.Fatalf("ключ PDF = %q", pdf.StorageKey)
	}

	// Чтение доступно участнику дерева, чужое дерево неотличимо от удалённого.
	viewer := f.user()
	f.member(treeID, viewer, authz.RoleViewer)
	got, err := f.service.Get(f.t.Context(), viewer, pdf.ID)
	if err != nil || got.ID != pdf.ID {
		t.Fatalf("Get участником: %v", err)
	}
	if _, err := f.service.Get(f.t.Context(), otherAdmin, pdf.ID); !errors.Is(err, media.ErrNotFound) {
		t.Fatalf("Get чужим деревом = %v, хотим ErrNotFound", err)
	}

	list, err := f.service.List(f.t.Context(), viewer, treeID, "document")
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 || list[0].ID != pdf.ID {
		t.Fatalf("List(document) = %v", list)
	}
	list, err = f.service.List(f.t.Context(), viewer, treeID, "")
	if err != nil || len(list) != 2 {
		t.Fatalf("List без фильтра: %v, len=%d", err, len(list))
	}
	if f.revisionCount(treeID, media.EntityTypeObject, revision.ActionCreate) != 2 {
		t.Fatal("в истории нет двух записей создания media_object")
	}
}

func TestUploadPermissionsAndSoftDelete(t *testing.T) {
	f := newMediaFixture(t)
	admin := f.user()
	editor := f.user()
	researcher := f.user()
	viewer := f.user()
	stranger := f.user()
	treeID := f.tree(admin)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, researcher, authz.RoleResearcher)
	f.member(treeID, viewer, authz.RoleViewer)

	// researcher загружает, viewer — нет.
	object, created, err := f.upload(researcher, treeID, media.UploadInput{OriginalName: "фото.png"}, testPNG)
	if err != nil || !created {
		t.Fatalf("загрузка researcher: %v, created=%v", err, created)
	}
	if _, _, err := f.upload(viewer, treeID, media.UploadInput{}, testPNG); !errors.Is(err, media.ErrForbidden) {
		t.Fatalf("загрузка viewer = %v, хотим ErrForbidden", err)
	}
	if _, _, err := f.upload(stranger, treeID, media.UploadInput{}, testPNG); !errors.Is(err, media.ErrNotFound) {
		t.Fatalf("загрузка посторонним = %v, хотим ErrNotFound", err)
	}

	// researcher правит подпись, но не удаляет.
	updated, err := f.service.Update(f.t.Context(), researcher, object.ID, media.UpdateInput{Caption: "  Портрет  "})
	if err != nil {
		t.Fatalf("Update researcher: %v", err)
	}
	if updated.Caption != "Портрет" {
		t.Fatalf("caption = %q", updated.Caption)
	}
	if err := f.service.Delete(f.t.Context(), researcher, object.ID); !errors.Is(err, media.ErrForbidden) {
		t.Fatalf("удаление researcher = %v, хотим ErrForbidden", err)
	}
	if err := f.service.Delete(f.t.Context(), viewer, object.ID); !errors.Is(err, media.ErrForbidden) {
		t.Fatalf("удаление viewer = %v, хотим ErrForbidden", err)
	}

	// editor мягко удаляет: из API объект исчез, файл остался на диске.
	if err := f.service.Delete(f.t.Context(), editor, object.ID); err != nil {
		t.Fatalf("удаление editor: %v", err)
	}
	if _, err := f.service.Get(f.t.Context(), admin, object.ID); !errors.Is(err, media.ErrNotFound) {
		t.Fatalf("Get удалённого = %v, хотим ErrNotFound", err)
	}
	if _, err := os.Stat(f.filePath(object)); err != nil {
		t.Fatalf("мягкое удаление убрало файл: %v", err)
	}
	if f.revisionCount(treeID, media.EntityTypeObject, revision.ActionDelete) != 1 {
		t.Fatal("в истории нет удаления media_object")
	}
	if f.revisionCount(treeID, media.EntityTypeObject, revision.ActionUpdate) != 1 {
		t.Fatal("в истории нет правки media_object")
	}

	// Повторная загрузка того же файла восстанавливает объект, а не создаёт дубль.
	restored, created, err := f.upload(admin, treeID, media.UploadInput{OriginalName: "снова.png"}, testPNG)
	if err != nil {
		t.Fatalf("восстановление: %v", err)
	}
	if created || restored.ID != object.ID {
		t.Fatalf("восстановление: created=%v, id=%v", created, restored.ID)
	}
	if _, err := f.service.Get(f.t.Context(), admin, object.ID); err != nil {
		t.Fatalf("Get восстановленного: %v", err)
	}
	if got := f.objectCount(treeID); got != 1 {
		t.Fatalf("объектов после восстановления = %d, хотим 1", got)
	}
}

func TestUpdateSourceAndPermissions(t *testing.T) {
	f := newMediaFixture(t)
	admin := f.user()
	editor := f.user()
	viewer := f.user()
	other := f.user()
	treeID := f.tree(admin)
	otherTree := f.tree(other)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, viewer, authz.RoleViewer)

	object, _, err := f.upload(editor, treeID, media.UploadInput{}, testPNG)
	if err != nil {
		t.Fatalf("загрузка: %v", err)
	}
	sourceID := f.source(treeID, "Метрическая книга")
	foreignSource := f.source(otherTree, "Чужой источник")

	updated, err := f.service.Update(f.t.Context(), editor, object.ID, media.UpdateInput{
		Caption: "Скан записи", SourceID: &sourceID,
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.SourceID == nil || *updated.SourceID != sourceID {
		t.Fatalf("sourceId = %v", updated.SourceID)
	}
	if _, err := f.service.Update(f.t.Context(), viewer, object.ID, media.UpdateInput{}); !errors.Is(err, media.ErrForbidden) {
		t.Fatalf("Update viewer = %v, хотим ErrForbidden", err)
	}
	if _, err := f.service.Update(f.t.Context(), editor, object.ID, media.UpdateInput{SourceID: &foreignSource}); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("Update с чужим источником = %v, хотим ErrValidation", err)
	}
	cleared, err := f.service.Update(f.t.Context(), editor, object.ID, media.UpdateInput{Caption: "Без источника"})
	if err != nil {
		t.Fatalf("очистка источника: %v", err)
	}
	if cleared.SourceID != nil {
		t.Fatalf("sourceId после очистки = %v", cleared.SourceID)
	}
}

func TestLinksLifecycle(t *testing.T) {
	f := newMediaFixture(t)
	admin := f.user()
	editor := f.user()
	researcher := f.user()
	viewer := f.user()
	other := f.user()
	treeID := f.tree(admin)
	otherTree := f.tree(other)
	f.member(treeID, editor, authz.RoleEditor)
	f.member(treeID, researcher, authz.RoleResearcher)
	f.member(treeID, viewer, authz.RoleViewer)

	object, _, err := f.upload(researcher, treeID, media.UploadInput{}, testPNG)
	if err != nil {
		t.Fatalf("загрузка: %v", err)
	}
	personID := f.person(treeID)
	foreignPerson := f.person(otherTree)

	link, err := f.service.Link(f.t.Context(), researcher, object.ID, media.LinkInput{
		TargetType: "person", TargetID: personID, Role: "portrait",
	})
	if err != nil {
		t.Fatalf("Link: %v", err)
	}
	if link.Role != "portrait" || link.TargetID != personID {
		t.Fatalf("привязка = %+v", link)
	}
	if _, err := f.service.Link(f.t.Context(), researcher, object.ID, media.LinkInput{
		TargetType: "person", TargetID: personID, Role: "portrait",
	}); !errors.Is(err, media.ErrConflict) {
		t.Fatalf("повторная привязка = %v, хотим ErrConflict", err)
	}
	if _, err := f.service.Link(f.t.Context(), researcher, object.ID, media.LinkInput{
		TargetType: "person", TargetID: foreignPerson,
	}); !errors.Is(err, media.ErrValidation) {
		t.Fatalf("привязка к чужой персоне = %v, хотим ErrValidation", err)
	}
	if _, err := f.service.Link(f.t.Context(), viewer, object.ID, media.LinkInput{
		TargetType: "person", TargetID: personID, Role: "other",
	}); !errors.Is(err, media.ErrForbidden) {
		t.Fatalf("Link viewer = %v, хотим ErrForbidden", err)
	}
	if f.revisionCount(treeID, media.EntityTypeLink, revision.ActionCreate) != 1 {
		t.Fatal("в истории нет создания media_link")
	}

	links, err := f.service.Links(f.t.Context(), viewer, object.ID)
	if err != nil {
		t.Fatalf("Links: %v", err)
	}
	if len(links) != 1 || links[0].MediaID != object.ID {
		t.Fatalf("Links = %v", links)
	}

	if err := f.service.Unlink(f.t.Context(), researcher, object.ID, "person", personID, "portrait"); err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	if err := f.service.Unlink(f.t.Context(), researcher, object.ID, "person", personID, "portrait"); !errors.Is(err, media.ErrNotFound) {
		t.Fatalf("повторный Unlink = %v, хотим ErrNotFound", err)
	}
	if f.revisionCount(treeID, media.EntityTypeLink, revision.ActionDelete) != 1 {
		t.Fatal("в истории нет удаления media_link")
	}
	var count int
	if err := f.pool.QueryRow(f.t.Context(), `SELECT count(*) FROM media_link WHERE media_id = $1`, object.ID).Scan(&count); err != nil {
		t.Fatalf("посчитать привязки: %v", err)
	}
	if count != 0 {
		t.Fatalf("строк media_link после Unlink = %d, хотим 0", count)
	}
}

func TestContentAndHistory(t *testing.T) {
	f := newMediaFixture(t)
	admin := f.user()
	viewer := f.user()
	stranger := f.user()
	treeID := f.tree(admin)
	f.member(treeID, viewer, authz.RoleViewer)

	object, _, err := f.upload(admin, treeID, media.UploadInput{OriginalName: "дело.pdf"}, testPDF)
	if err != nil {
		t.Fatalf("загрузка: %v", err)
	}

	reader, got, err := f.service.Content(f.t.Context(), viewer, object.ID)
	if err != nil {
		t.Fatalf("Content: %v", err)
	}
	body, err := io.ReadAll(reader)
	_ = reader.Close()
	if err != nil {
		t.Fatalf("прочитать содержимое: %v", err)
	}
	if !bytes.Equal(body, testPDF) {
		t.Fatal("Content вернул не оригинал")
	}
	if got.SHA256 != object.SHA256 {
		t.Fatalf("sha256 Content = %q", got.SHA256)
	}
	if _, _, err := f.service.Content(f.t.Context(), stranger, object.ID); !errors.Is(err, media.ErrNotFound) {
		t.Fatalf("Content посторонним = %v, хотим ErrNotFound", err)
	}

	var after, before []byte
	err = f.pool.QueryRow(f.t.Context(), `
SELECT after, before FROM revision
WHERE tree_id = $1 AND entity_type = $2 AND entity_id = $3 AND action = 'create'`,
		treeID, media.EntityTypeObject, object.ID).Scan(&after, &before)
	if err != nil {
		t.Fatalf("история создания: %v", err)
	}
	if before != nil && string(before) != "null" {
		t.Fatalf("before создания = %s, хотим null", before)
	}
	if !strings.Contains(string(after), object.SHA256) {
		t.Fatalf("after создания не содержит sha256: %s", after)
	}
}
