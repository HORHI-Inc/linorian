package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/archive"
	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// options — параметры запуска seed. Значения приходят из флагов CLI; здесь они
// в одном месте, чтобы сценарий можно было проверить тестами без разбора argv.
type options struct {
	archivePath string // путь к демо-набору JSON
	email       string // email владельца дерева
	password    string // пароль, если учётную запись нужно создать
	treeName    string // имя нового дерева
	force       bool   // создать дерево, даже если дерево с таким именем уже есть
}

// result — итог загрузки: кого нашли или создали, что импортировали.
type result struct {
	User        identity.User
	UserCreated bool
	Tree        trees.Tree
	Stats       archive.ImportStats
	ArchivePath string
}

// userRepository — учётные записи, нужные seed: поиск по email и регистрация.
// Интерфейс отделяет сценарий от pgx, поэтому идемпотентность проверяется на
// фейках без PostgreSQL.
type userRepository interface {
	// FindByEmail возвращает пользователя или errUserNotFound.
	FindByEmail(ctx context.Context, email string) (identity.User, error)
	// Register создаёт учётную запись.
	Register(ctx context.Context, email, password, displayName string) (identity.User, error)
}

// treeRepository — проверка, есть ли у пользователя дерево с таким именем.
type treeRepository interface {
	// FindByName возвращает id первого дерева владельца с именем name.
	FindByName(ctx context.Context, userID uuid.UUID, name string) (uuid.UUID, bool, error)
}

// archiveImporter — импорт архива. Ему соответствует archive.Service.Import.
type archiveImporter interface {
	Import(ctx context.Context, userID uuid.UUID, a archive.Archive) (trees.Tree, archive.ImportStats, error)
}

// dependencies — внешние операции seed. В main это PostgreSQL, в тестах — фейки.
type dependencies struct {
	users    userRepository
	trees    treeRepository
	importer archiveImporter
}

// run выполняет загрузку демо-набора: читает и преобразует архив, находит или
// создаёт пользователя, проверяет идемпотентность и импортирует дерево.
//
// Идемпотентность задаётся именем дерева: если у пользователя уже есть дерево с
// именем treeName, повторный запуск без force возвращает ошибку. С force
// создаётся ещё одно независимое дерево — старые не меняются и не удаляются.
func run(ctx context.Context, opts options, deps dependencies) (result, error) {
	var zero result

	email := strings.TrimSpace(opts.email)
	if email == "" {
		return zero, errors.New("не задан -email владельца дерева")
	}
	treeName := strings.TrimSpace(opts.treeName)
	if treeName == "" {
		return zero, errors.New("не задано имя дерева -tree")
	}
	archivePath := strings.TrimSpace(opts.archivePath)
	if archivePath == "" {
		return zero, errors.New("не задан путь к демо-набору -archive")
	}

	demo, err := loadDemoArchive(archivePath)
	if err != nil {
		return zero, err
	}
	// Архив собирается до первого обращения к базе: битый демо-набор не должен
	// создавать пользователя и дерево.
	a, err := convertDemo(demo, treeName)
	if err != nil {
		return zero, fmt.Errorf("демо-набор %s: %w", archivePath, err)
	}

	user, created, err := ensureUser(ctx, deps.users, email, opts.password)
	if err != nil {
		return zero, err
	}

	existingID, exists, err := deps.trees.FindByName(ctx, user.ID, treeName)
	if err != nil {
		return zero, err
	}
	if exists && !opts.force {
		return zero, fmt.Errorf(
			"у пользователя %s уже есть дерево %q (id %s); укажите -force, чтобы создать ещё одно",
			user.Email, treeName, existingID)
	}

	tree, stats, err := deps.importer.Import(ctx, user.ID, a)
	if err != nil {
		return zero, fmt.Errorf("импортировать демо-набор: %w", err)
	}

	return result{
		User:        user,
		UserCreated: created,
		Tree:        tree,
		Stats:       stats,
		ArchivePath: archivePath,
	}, nil
}

// ensureUser находит пользователя по email или создаёт его. Созданный признак
// нужен для отчёта и для README: пароль действует только при создании.
//
// Если пользователя не нашли, а пароль не задан, возвращается понятная ошибка:
// молча создавать учётную запись со случайным паролем нельзя.
func ensureUser(ctx context.Context, users userRepository, email, password string) (identity.User, bool, error) {
	user, err := users.FindByEmail(ctx, email)
	switch {
	case err == nil:
		return user, false, nil
	case !errors.Is(err, errUserNotFound):
		return identity.User{}, false, err
	}

	if strings.TrimSpace(password) == "" {
		return identity.User{}, false, fmt.Errorf(
			"пользователь %q не найден; укажите -password, чтобы создать учётную запись", email)
	}

	created, err := users.Register(ctx, email, password, displayName(email))
	if err == nil {
		return created, true, nil
	}
	if !errors.Is(err, identity.ErrEmailTaken) {
		return identity.User{}, false, fmt.Errorf("создать пользователя: %w", err)
	}

	// Между поиском и регистрацией учётную запись создал другой процесс: это
	// тот же пользователь, и повторять регистрацию не нужно.
	existing, findErr := users.FindByEmail(ctx, email)
	if findErr != nil {
		return identity.User{}, false, fmt.Errorf("email %q уже зарегистрирован, но найти учётную запись не удалось: %w",
			email, findErr)
	}
	return existing, false, nil
}

// displayName собирает имя учётной записи из локальной части email. Отдельного
// флага имени у seed нет: служебная демо-учётка не должна требовать лишнего
// ввода, а пустое имя домен и так допускает.
func displayName(email string) string {
	local, _, found := strings.Cut(strings.TrimSpace(email), "@")
	if !found {
		return ""
	}
	return strings.TrimSpace(local)
}
