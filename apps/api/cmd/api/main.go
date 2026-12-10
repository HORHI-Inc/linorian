// Command api — HTTP-сервер LINORIAN.
//
// Конфигурация приходит из переменных окружения (см. internal/platform/config),
// схема БД обновляется отдельной командой migrate, а не на старте API.
// Корень локального хранилища медиафайлов задаёт MEDIA_ROOT: каталог
// создаётся при старте, а ошибка хранилища останавливает процесс.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/api"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/config"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/db"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/storage"
)

// version подставляется при сборке: -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if err := run(); err != nil {
		slog.Error("api: остановлен с ошибкой", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	logger := newLogger(cfg)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.NewPool(ctx, cfg.Database.URL, cfg.Database.MaxConns)
	if err != nil {
		return err
	}
	defer pool.Close()

	// Хранилище медиа — локальный том по MEDIA_ROOT (по умолчанию ./media).
	// Каталог создаётся здесь, при старте: API не должен узнавать об
	// отсутствии хранилища на первой загрузке файла.
	store, err := storage.FromEnv()
	if err != nil {
		return fmt.Errorf("api: хранилище медиа: %w", err)
	}
	logger.Info("api: хранилище медиа", "root", store.Root())

	handler, err := api.NewRouter(api.Deps{
		Cfg:     cfg,
		Pool:    pool,
		Media:   store,
		Version: version,
		Logger:  logger,
	})
	if err != nil {
		return err
	}

	srv := &http.Server{
		Addr:              fmt.Sprintf(":%d", cfg.Port),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("api: сервер слушает",
			"addr", srv.Addr,
			"env", cfg.Env,
			"version", version,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("api: listen: %w", err)
	case <-ctx.Done():
		logger.Info("api: получен сигнал остановки")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("api: graceful shutdown: %w", err)
	}
	logger.Info("api: остановлен")
	return nil
}

func newLogger(cfg *config.Config) *slog.Logger {
	level := slog.LevelInfo
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	opts := &slog.HandlerOptions{Level: level}

	var handler slog.Handler
	if cfg.LogFormat == "json" {
		handler = slog.NewJSONHandler(os.Stdout, opts)
	} else {
		handler = slog.NewTextHandler(os.Stdout, opts)
	}
	return slog.New(handler)
}
