// Command migrate применяет и откатывает миграции схемы LINORIAN.
//
// Миграции встроены в бинарник (infrastructure/migrations), поэтому для
// обновления схемы не нужен ни goose CLI, ни исходники рядом с процессом:
//
//	migrate up      — применить все неприменённые миграции
//	migrate down    — откатить последнюю применённую
//	migrate status  — показать состояние миграций
//	migrate version — напечатать текущую версию схемы
package main

import (
	"database/sql"
	"fmt"
	"log"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/config"
	"github.com/HORHI-Inc/linorian/infrastructure/migrations"
)

const usage = `migrate — миграции схемы LINORIAN

Использование:
  migrate up       применить все неприменённые миграции
  migrate down     откатить последнюю применённую
  migrate status   показать состояние миграций
  migrate version  напечатать текущую версию схемы
`

func main() {
	if len(os.Args) != 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		log.Fatalf("migrate: %v", err)
	}
}

func run(command string) error {
	database, err := config.LoadDatabase()
	if err != nil {
		return err
	}

	db, err := sql.Open("pgx", database.URL)
	if err != nil {
		return fmt.Errorf("открыть базу: %w", err)
	}
	defer func() { _ = db.Close() }()

	db.SetMaxOpenConns(1)
	db.SetConnMaxLifetime(time.Minute)

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return fmt.Errorf("диалект: %w", err)
	}

	switch command {
	case "up":
		return goose.Up(db, ".")
	case "down":
		return goose.Down(db, ".")
	case "status":
		return goose.Status(db, ".")
	case "version":
		version, err := goose.GetDBVersion(db)
		if err != nil {
			return err
		}
		fmt.Printf("версия схемы: %d\n", version)
		return nil
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("неизвестная команда %q", command)
	}
}
