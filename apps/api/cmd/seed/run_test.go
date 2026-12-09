package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/archive"
	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// fakeUsers — подменяемые учётные записи. Поведение задаётся функциями: так
// один фейк описывает и «пользователя нет», и гонку поиска с регистрацией.
type fakeUsers struct {
	findByEmail func(ctx context.Context, email string) (identity.User, error)
	register    func(ctx context.Context, email, password, displayName string) (identity.User, error)
}

func (f *fakeUsers) FindByEmail(ctx context.Context, email string) (identity.User, error) {
	if f.findByEmail == nil {
		return identity.User{}, errUserNotFound
	}
	return f.findByEmail(ctx, email)
}

func (f *fakeUsers) Register(ctx context.Context, email, password, displayName string) (identity.User, error) {
	if f.register == nil {
		return identity.User{}, errors.New("fakeUsers: Register не задан")
	}
	return f.register(ctx, email, password, displayName)
}

// fakeTrees запоминает, что именно спрашивали, и отвечает заранее заданным
// результатом.
type fakeTrees struct {
	id     uuid.UUID
	exists bool
	err    error

	calls  int
	userID uuid.UUID
	name   string
}

func (f *fakeTrees) FindByName(_ context.Context, userID uuid.UUID, name string) (uuid.UUID, bool, error) {
	f.calls++
	f.userID = userID
	f.name = name
	if f.err != nil {
		return uuid.Nil, false, f.err
	}
	return f.id, f.exists, nil
}

// fakeImporter запоминает архив и пользователя, чтобы тест проверил, что
// импорт получил именно преобразованный демо-набор.
type fakeImporter struct {
	calls   int
	userID  uuid.UUID
	archive archive.Archive
	tree    trees.Tree
	stats   archive.ImportStats
	err     error
}

func (f *fakeImporter) Import(_ context.Context, userID uuid.UUID, a archive.Archive) (trees.Tree, archive.ImportStats, error) {
	f.calls++
	f.userID = userID
	f.archive = a
	if f.err != nil {
		return trees.Tree{}, archive.ImportStats{}, f.err
	}
	return f.tree, f.stats, nil
}

// testOptions собирает параметры запуска с настоящим демо-набором: сценарий
// run проверяется на тех же данных, что и CLI.
func testOptions(t *testing.T) options {
	t.Helper()
	return options{
		archivePath: demoFixturePath(t),
		email:       "owner@example.test",
		password:    "correct horse battery",
		treeName:    "Романовы",
	}
}

// TestRunCreatesUserAndImports — первый запуск: пользователя нет, дерева нет.
// Создаётся учётная запись, импортируется полный демо-набор.
func TestRunCreatesUserAndImports(t *testing.T) {
	userID := uuid.New()
	registerCalls := 0
	users := &fakeUsers{
		findByEmail: func(context.Context, string) (identity.User, error) {
			return identity.User{}, errUserNotFound
		},
		register: func(_ context.Context, email, password, displayName string) (identity.User, error) {
			registerCalls++
			if email != "owner@example.test" {
				t.Errorf("Register: email = %q", email)
			}
			if password != "correct horse battery" {
				t.Errorf("Register: не тот пароль")
			}
			if displayName != "owner" {
				t.Errorf("Register: displayName = %q, хотим owner", displayName)
			}
			return identity.User{ID: userID, Email: email, DisplayName: displayName}, nil
		},
	}
	treesRepo := &fakeTrees{}
	importer := &fakeImporter{
		tree:  trees.Tree{ID: uuid.New(), Name: "Романовы"},
		stats: archive.ImportStats{Persons: 40, Unions: 15, Links: 46, Events: 80},
	}

	res, err := run(context.Background(), testOptions(t), dependencies{
		users: users, trees: treesRepo, importer: importer,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !res.UserCreated {
		t.Error("результат не отметил создание пользователя")
	}
	if res.User.ID != userID {
		t.Errorf("user.id = %s, хотим %s", res.User.ID, userID)
	}
	if registerCalls != 1 {
		t.Errorf("Register вызван %d раз, хотим один", registerCalls)
	}
	if treesRepo.calls != 1 || treesRepo.userID != userID || treesRepo.name != "Романовы" {
		t.Errorf("поиск дерева: calls=%d user=%s name=%q", treesRepo.calls, treesRepo.userID, treesRepo.name)
	}
	if importer.calls != 1 {
		t.Fatalf("Import вызван %d раз, хотим один", importer.calls)
	}
	if importer.userID != userID {
		t.Errorf("импорт от имени %s, хотим %s", importer.userID, userID)
	}
	if importer.archive.Tree.Name != "Романовы" {
		t.Errorf("имя дерева в архиве = %q", importer.archive.Tree.Name)
	}
	if got := len(importer.archive.Persons); got != 40 {
		t.Errorf("персон в архиве %d, хотим 40", got)
	}
	if res.Stats.Persons != 40 || res.Stats.Unions != 15 || res.Stats.Links != 46 || res.Stats.Events != 80 {
		t.Errorf("статистика импорта = %+v", res.Stats)
	}
}

// TestRunUsesExistingUser — существующий пользователь: пароль не нужен,
// повторная регистрация не выполняется.
func TestRunUsesExistingUser(t *testing.T) {
	existing := identity.User{ID: uuid.New(), Email: "owner@example.test"}
	registerCalls := 0
	users := &fakeUsers{
		findByEmail: func(context.Context, string) (identity.User, error) { return existing, nil },
		register: func(context.Context, string, string, string) (identity.User, error) {
			registerCalls++
			return identity.User{}, errors.New("Register не должен вызываться")
		},
	}
	importer := &fakeImporter{tree: trees.Tree{ID: uuid.New(), Name: "Романовы"}}

	opts := testOptions(t)
	opts.password = ""
	res, err := run(context.Background(), opts, dependencies{
		users: users, trees: &fakeTrees{}, importer: importer,
	})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.UserCreated {
		t.Error("существующий пользователь отмечен как созданный")
	}
	if registerCalls != 0 {
		t.Errorf("Register вызван %d раз для существующего пользователя", registerCalls)
	}
	if importer.calls != 1 {
		t.Errorf("Import вызван %d раз, хотим один", importer.calls)
	}
}

// TestRunRefusesDuplicateTree — повторный запуск без -force: понятная ошибка,
// импорта нет.
func TestRunRefusesDuplicateTree(t *testing.T) {
	existing := identity.User{ID: uuid.New(), Email: "owner@example.test"}
	existingTreeID := uuid.New()
	users := &fakeUsers{
		findByEmail: func(context.Context, string) (identity.User, error) { return existing, nil },
	}
	treesRepo := &fakeTrees{id: existingTreeID, exists: true}
	importer := &fakeImporter{}

	_, err := run(context.Background(), testOptions(t), dependencies{
		users: users, trees: treesRepo, importer: importer,
	})
	if err == nil {
		t.Fatal("ожидали отказ от повторного дерева, получили nil")
	}
	if !strings.Contains(err.Error(), "уже есть") || !strings.Contains(err.Error(), "-force") {
		t.Errorf("ошибка %q не объясняет причину и не подсказывает -force", err)
	}
	if !strings.Contains(err.Error(), existingTreeID.String()) {
		t.Errorf("ошибка %q не называет существующее дерево", err)
	}
	if importer.calls != 0 {
		t.Errorf("Import вызван %d раз при отказе, хотим 0", importer.calls)
	}
}

// TestRunForceCreatesAnotherTree — с -force создаётся ещё одно дерево, старые
// не трогаются.
func TestRunForceCreatesAnotherTree(t *testing.T) {
	existing := identity.User{ID: uuid.New(), Email: "owner@example.test"}
	users := &fakeUsers{
		findByEmail: func(context.Context, string) (identity.User, error) { return existing, nil },
	}
	importer := &fakeImporter{tree: trees.Tree{ID: uuid.New(), Name: "Романовы"}}

	opts := testOptions(t)
	opts.force = true
	res, err := run(context.Background(), opts, dependencies{
		users: users, trees: &fakeTrees{id: uuid.New(), exists: true}, importer: importer,
	})
	if err != nil {
		t.Fatalf("run с -force: %v", err)
	}
	if importer.calls != 1 {
		t.Errorf("Import вызван %d раз, хотим один", importer.calls)
	}
	if res.Tree.ID == uuid.Nil {
		t.Error("новое дерево не вернулось")
	}
}

// TestRunNewUserNeedsPassword — без пароля учётная запись не создаётся молча.
func TestRunNewUserNeedsPassword(t *testing.T) {
	registerCalls := 0
	users := &fakeUsers{
		findByEmail: func(context.Context, string) (identity.User, error) {
			return identity.User{}, errUserNotFound
		},
		register: func(context.Context, string, string, string) (identity.User, error) {
			registerCalls++
			return identity.User{}, nil
		},
	}
	importer := &fakeImporter{}

	opts := testOptions(t)
	opts.password = ""
	_, err := run(context.Background(), opts, dependencies{
		users: users, trees: &fakeTrees{}, importer: importer,
	})
	if err == nil {
		t.Fatal("ожидали ошибку об отсутствующем пароле, получили nil")
	}
	if !strings.Contains(err.Error(), "-password") {
		t.Errorf("ошибка %q не подсказывает -password", err)
	}
	if registerCalls != 0 || importer.calls != 0 {
		t.Errorf("при отсутствии пароля Register=%d Import=%d, хотим 0/0", registerCalls, importer.calls)
	}
}

// TestRunRegisterRace — пользователя создали между поиском и регистрацией:
// бережём существующую учётную запись, а не падаем на ErrEmailTaken.
func TestRunRegisterRace(t *testing.T) {
	existing := identity.User{ID: uuid.New(), Email: "owner@example.test"}
	findCalls := 0
	users := &fakeUsers{
		findByEmail: func(context.Context, string) (identity.User, error) {
			findCalls++
			if findCalls == 1 {
				return identity.User{}, errUserNotFound
			}
			return existing, nil
		},
		register: func(context.Context, string, string, string) (identity.User, error) {
			return identity.User{}, identity.ErrEmailTaken
		},
	}
	importer := &fakeImporter{tree: trees.Tree{ID: uuid.New(), Name: "Романовы"}}

	res, err := run(context.Background(), testOptions(t), dependencies{
		users: users, trees: &fakeTrees{}, importer: importer,
	})
	if err != nil {
		t.Fatalf("run при гонке регистрации: %v", err)
	}
	if res.User.ID != existing.ID {
		t.Errorf("вернулся пользователь %s, хотим существующего %s", res.User.ID, existing.ID)
	}
	if res.UserCreated {
		t.Error("существующий пользователь отмечен как созданный")
	}
	if importer.calls != 1 {
		t.Errorf("Import вызван %d раз, хотим один", importer.calls)
	}
}

// TestRunValidatesRequiredFlags — обязательные параметры проверяются до базы.
func TestRunValidatesRequiredFlags(t *testing.T) {
	tests := []struct {
		name string
		opts options
		want string
	}{
		{"без email", options{archivePath: "x", treeName: "Т"}, "-email"},
		{"без дерева", options{archivePath: "x", email: "a@b.c"}, "-tree"},
		{"без архива", options{email: "a@b.c", treeName: "Т"}, "-archive"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := run(context.Background(), tc.opts, dependencies{})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ошибка = %v, хотим упоминание %q", err, tc.want)
			}
		})
	}
}

// TestPrintResult проверяет итоговую печать: имя и id дерева, все четыре
// счётчика.
func TestPrintResult(t *testing.T) {
	var out strings.Builder
	treeID := uuid.New()
	printResult(&out, result{
		User:        identity.User{ID: uuid.New(), Email: "owner@example.test"},
		UserCreated: true,
		Tree:        trees.Tree{ID: treeID, Name: "Романовы"},
		Stats:       archive.ImportStats{Persons: 40, Unions: 15, Links: 46, Events: 80},
		ArchivePath: "fixtures/demo/romanovs.json",
	})

	for _, want := range []string{"owner@example.test", treeID.String(), "Романовы",
		"персон 40", "союзов 15", "связей 46", "событий 80"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("вывод не содержит %q:\n%s", want, out.String())
		}
	}
}
