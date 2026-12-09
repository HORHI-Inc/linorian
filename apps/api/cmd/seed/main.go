// Command seed загружает демо-набор Романовых в новое дерево LINORIAN.
//
// Команда читает демо-JSON (по умолчанию fixtures/demo/romanovs.json),
// преобразует его в формат резервного архива linorian-archive/1, находит или
// создаёт пользователя по email и импортирует архив через archive.Service.
// Повторный запуск с тем же email и именем дерева отказывается создавать
// дубликат; флаг -force создаёт ещё одно независимое дерево.
//
// Пример:
//
//	go run ./apps/api/cmd/seed -email owner@example.test -password "correct horse battery"
//
// DATABASE_URL и остальные параметры базы берутся из .env и переменных
// окружения так же, как у cmd/migrate. Схема должна быть обновлена заранее.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/HORHI-Inc/linorian/apps/api/internal/archive"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/config"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/db"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
)

// defaultArchivePath — демо-набор из репозитория. Путь относительный: команду
// запускают из корня репозитория, как cmd/migrate.
const defaultArchivePath = "fixtures/demo/romanovs.json"

// usage — краткая справка. Полные описания флагов печатает flag.PrintDefaults.
const usage = `seed — загрузка демо-набора Романовых в новое дерево LINORIAN

Использование:
  seed [-archive fixtures/demo/romanovs.json] -email owner@example.test
       [-password "пароль"] [-tree "Романовы"] [-force]

Пример:
  go run ./apps/api/cmd/seed -email owner@example.test -password "correct horse battery"
`

func main() {
	if err := runCLI(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "seed: %v\n", err)
		os.Exit(1)
	}
}

// runCLI разбирает флаги, собирает зависимости поверх PostgreSQL и запускает
// загрузку. Вынесено из main, чтобы ошибки разбора и запуска печатались в одном
// формате, а не через log.Fatal.
func runCLI(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("seed", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() {
		fmt.Fprint(stderr, usage)
		fs.PrintDefaults()
	}

	var opts options
	fs.StringVar(&opts.archivePath, "archive", defaultArchivePath, "путь к демо-набору JSON")
	fs.StringVar(&opts.email, "email", "", "email владельца дерева; если учётной записи нет, она создаётся")
	fs.StringVar(&opts.password, "password", "",
		"пароль новой учётной записи (не короче 10 символов); для существующей игнорируется")
	fs.StringVar(&opts.treeName, "tree", "Романовы", "имя создаваемого дерева")
	fs.BoolVar(&opts.force, "force", false,
		"создать ещё одно дерево, даже если дерево с таким именем у пользователя уже есть")

	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("лишние аргументы: %s", strings.Join(fs.Args(), " "))
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	database, err := config.LoadDatabase()
	if err != nil {
		return err
	}

	pool, err := db.NewPool(ctx, database.URL, database.MaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	// Пул pgx ленивый: без Ping недоступная база проявилась бы посреди импорта.
	if err := pool.Ping(ctx); err != nil {
		return fmt.Errorf("подключиться к базе: %w", err)
	}

	treeService := trees.NewService(pool)
	res, err := run(ctx, opts, dependencies{
		users:    newPGUsers(pool),
		trees:    newPGTrees(pool),
		importer: archive.NewService(pool, treeService),
	})
	if err != nil {
		return err
	}

	printResult(stdout, res)
	return nil
}

// printResult печатает итог загрузки: пользователя, имя дерева и его id,
// количество перенесённых сущностей. Секретов и содержимого архива здесь нет.
func printResult(w io.Writer, res result) {
	userNote := "найден"
	if res.UserCreated {
		userNote = "создан"
	}
	fmt.Fprintf(w, "Пользователь: %s (%s, %s)\n", res.User.Email, res.User.ID, userNote)
	fmt.Fprintf(w, "Архив: %s\n", res.ArchivePath)
	fmt.Fprintf(w, "Дерево: %s (id %s)\n", res.Tree.Name, res.Tree.ID)
	fmt.Fprintf(w, "Импортировано: персон %d, союзов %d, связей %d, событий %d\n",
		res.Stats.Persons, res.Stats.Unions, res.Stats.Links, res.Stats.Events)
}
