package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/config"
)

// configKeys — все переменные, которые читает пакет config.
// Список используется и для очистки окружения между тестами, и для проверки
// того, что .env.example описывает всю конфигурацию.
var configKeys = []string{
	"APP_ENV", "APP_PORT", "APP_BASE_URL", "SESSION_SECRET", "LOG_LEVEL", "LOG_FORMAT",
	"POSTGRES_DB", "POSTGRES_USER", "POSTGRES_PASSWORD", "POSTGRES_HOST", "POSTGRES_PORT",
	"POSTGRES_SSLMODE", "POSTGRES_MAX_CONNS", "DATABASE_URL",
	"MEDIA_ROOT", "MEDIA_MAX_UPLOAD_MB",
	"LLM_ENABLED", "LLM_BASE_URL", "LLM_API_KEY",
	"TELEGRAM_ENABLED", "TELEGRAM_BOT_TOKEN",
	"IMMICH_ENABLED", "IMMICH_BASE_URL", "IMMICH_API_KEY",
}

const examplePath = "../../../../../.env.example"

// clearEnv обнуляет все переменные конфигурации на время теста.
func clearEnv(t *testing.T) {
	t.Helper()
	for _, key := range configKeys {
		t.Setenv(key, "")
	}
}

// minimalEnv — минимум, без которого конфигурация не собирается.
func minimalEnv(t *testing.T) {
	t.Helper()
	clearEnv(t)
	t.Setenv("SESSION_SECRET", "0123456789abcdef")
	t.Setenv("POSTGRES_PASSWORD", "secret")
}

// isolateFromDotEnv убирает переменные из процесса (не пустыми значениями, а
// совсем), чтобы проверить чтение файла .env; после теста значения вернутся.
func isolateFromDotEnv(t *testing.T) {
	t.Helper()
	for _, key := range configKeys {
		old, exists := os.LookupEnv(key)
		if !exists {
			continue
		}
		t.Cleanup(func() { _ = os.Setenv(key, old) })
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
	t.Cleanup(func() {
		for _, key := range configKeys {
			_ = os.Unsetenv(key)
		}
	})
}

func TestLoadDefaults(t *testing.T) {
	minimalEnv(t)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Env != "dev" {
		t.Errorf("Env: получили %q, хотим dev", cfg.Env)
	}
	if cfg.Port != 8080 {
		t.Errorf("Port: получили %d, хотим 8080", cfg.Port)
	}
	if cfg.BaseURL != "http://localhost:8080" {
		t.Errorf("BaseURL: получили %q", cfg.BaseURL)
	}
	if cfg.LogLevel != "info" || cfg.LogFormat != "text" {
		t.Errorf("логи: получили %q/%q, хотим info/text", cfg.LogLevel, cfg.LogFormat)
	}
	wantURL := "postgres://linorian:secret@localhost:5432/linorian?sslmode=disable"
	if cfg.Database.URL != wantURL {
		t.Errorf("Database.URL: получили %q, хотим %q", cfg.Database.URL, wantURL)
	}
	if cfg.Database.MaxConns != 10 {
		t.Errorf("Database.MaxConns: получили %d, хотим 10", cfg.Database.MaxConns)
	}
	if cfg.Media.Root != "./data/media" || cfg.Media.MaxUploadMB != 50 {
		t.Errorf("Media: получили %+v", cfg.Media)
	}
	if cfg.LLM.Enabled || cfg.Telegram.Enabled || cfg.Immich.Enabled {
		t.Errorf("внешние сервисы должны быть выключены по умолчанию: %+v", cfg)
	}
}

func TestLoadMissingRequiredSecrets(t *testing.T) {
	clearEnv(t)

	_, err := config.Load()
	if err == nil {
		t.Fatal("Load без секретов должен вернуть ошибку")
	}
	message := err.Error()
	for _, want := range []string{"SESSION_SECRET", "POSTGRES_PASSWORD"} {
		if !strings.Contains(message, want) {
			t.Errorf("ошибка должна называть %s: %v", want, err)
		}
	}
}

func TestLoadRejectsInvalidValues(t *testing.T) {
	cases := []struct {
		name  string
		env   map[string]string
		wants string
	}{
		{"порт не число", map[string]string{"APP_PORT": "восемь"}, "APP_PORT"},
		{"порт вне диапазона", map[string]string{"APP_PORT": "70000"}, "APP_PORT"},
		{"неизвестное окружение", map[string]string{"APP_ENV": "staging"}, "APP_ENV"},
		{"сломанный url приложения", map[string]string{"APP_BASE_URL": "localhost:8080"}, "APP_BASE_URL"},
		{"пример секрета в prod", map[string]string{"APP_ENV": "prod", "SESSION_SECRET": "change-me-32-bytes-minimum"}, "example value"},
		{"пул соединений", map[string]string{"POSTGRES_MAX_CONNS": "0"}, "POSTGRES_MAX_CONNS"},
		{"llm без url", map[string]string{"LLM_ENABLED": "true"}, "LLM_BASE_URL"},
		{"telegram без токена", map[string]string{"TELEGRAM_ENABLED": "true"}, "TELEGRAM_BOT_TOKEN"},
		{"immich без ключа", map[string]string{"IMMICH_ENABLED": "true", "IMMICH_BASE_URL": "http://immich.local"}, "IMMICH_API_KEY"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			minimalEnv(t)
			for key, value := range tc.env {
				t.Setenv(key, value)
			}
			_, err := config.Load()
			if err == nil {
				t.Fatal("ожидали ошибку конфигурации")
			}
			if !strings.Contains(err.Error(), tc.wants) {
				t.Errorf("ошибка должна упоминать %q: %v", tc.wants, err)
			}
		})
	}
}

func TestLoadDatabaseURLOverride(t *testing.T) {
	clearEnv(t)
	t.Setenv("SESSION_SECRET", "0123456789abcdef")
	t.Setenv("DATABASE_URL", "postgresql://user:pass@db.example:6543/tree?sslmode=require")

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Database.URL != "postgresql://user:pass@db.example:6543/tree?sslmode=require" {
		t.Errorf("DATABASE_URL не применён: %q", cfg.Database.URL)
	}
}

func TestLoadDotEnvAndEnvPriority(t *testing.T) {
	dir := t.TempDir()
	dotEnv := strings.Join([]string{
		"# комментарий",
		"SESSION_SECRET=from-dotenv-0123456789",
		"POSTGRES_PASSWORD=from-dotenv",
		"APP_PORT=9090",
		"LOG_LEVEL=debug",
		`APP_BASE_URL="http://localhost:9090"`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(dotEnv), 0o600); err != nil {
		t.Fatalf("запись .env: %v", err)
	}

	isolateFromDotEnv(t)
	t.Chdir(dir)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load с .env: %v", err)
	}
	if cfg.Port != 9090 || cfg.LogLevel != "debug" {
		t.Errorf("значения из .env не применились: port=%d level=%q", cfg.Port, cfg.LogLevel)
	}
	if cfg.SessionSecret != "from-dotenv-0123456789" {
		t.Errorf("SESSION_SECRET из .env: %q", cfg.SessionSecret)
	}
	if cfg.BaseURL != "http://localhost:9090" {
		t.Errorf("кавычки в .env не сняты: %q", cfg.BaseURL)
	}

	// Переменная окружения важнее файла.
	t.Setenv("APP_PORT", "7070")
	cfg, err = config.Load()
	if err != nil {
		t.Fatalf("Load с переменной окружения: %v", err)
	}
	if cfg.Port != 7070 {
		t.Errorf("переменная окружения не переопределила .env: port=%d", cfg.Port)
	}
}

func TestEnvExampleIsCompleteAndValid(t *testing.T) {
	data, err := os.ReadFile(examplePath)
	if err != nil {
		t.Fatalf("не прочитан .env.example: %v", err)
	}
	text := string(data)
	for _, key := range configKeys {
		if !strings.Contains(text, key+"=") {
			t.Errorf(".env.example не описывает %s", key)
		}
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ".env"), data, 0o600); err != nil {
		t.Fatalf("запись .env: %v", err)
	}
	isolateFromDotEnv(t)
	t.Chdir(dir)

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf(".env.example должен давать валидную конфигурацию: %v", err)
	}
	if cfg.Port != 8080 || cfg.Database.MaxConns != 10 {
		t.Errorf("значения из .env.example: port=%d max_conns=%d", cfg.Port, cfg.Database.MaxConns)
	}
}

func TestLoadDatabase(t *testing.T) {
	t.Run("без пароля ошибка", func(t *testing.T) {
		clearEnv(t)
		if _, err := config.LoadDatabase(); err == nil || !strings.Contains(err.Error(), "POSTGRES_PASSWORD") {
			t.Fatalf("ожидали ошибку про POSTGRES_PASSWORD, получили %v", err)
		}
	})

	t.Run("только DATABASE_URL", func(t *testing.T) {
		clearEnv(t)
		t.Setenv("DATABASE_URL", "postgres://u:p@localhost:5433/linorian?sslmode=disable")
		database, err := config.LoadDatabase()
		if err != nil {
			t.Fatalf("LoadDatabase: %v", err)
		}
		if database.URL != "postgres://u:p@localhost:5433/linorian?sslmode=disable" {
			t.Errorf("URL: %q", database.URL)
		}
	})
}
