// Package config собирает конфигурацию LINORIAN из переменных окружения.
//
// Источник значений — файл .env (если он лежит в рабочем каталоге) и
// переменные окружения; переменные окружения приоритетнее файла. Секретов в
// репозитории нет: без SESSION_SECRET и пароля базы приложение не стартует, а
// печатает список недостающих значений вместо паники.
package config

import (
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const (
	// MinSessionSecretLen — минимальная длина секрета сессий.
	MinSessionSecretLen = 16
	// dotEnvPath — файл локальной конфигурации, в git не попадает.
	dotEnvPath = ".env"
)

// Config — полная конфигурация процесса API.
type Config struct {
	Env           string // dev | test | prod
	Port          int
	BaseURL       string
	SessionSecret string
	LogLevel      string // debug | info | warn | error
	LogFormat     string // text | json

	Database Database
	Media    Media
	LLM      LLM
	Telegram Telegram
	Immich   Immich
}

// Database — параметры подключения к PostgreSQL.
type Database struct {
	URL      string
	MaxConns int32
}

// Media — локальное хранилище файлов MVP.
type Media struct {
	Root        string
	MaxUploadMB int
}

// LLM — внешний или локальный провайдер модели.
type LLM struct {
	Enabled bool
	BaseURL string
	APIKey  string
}

// Telegram — адаптер уведомлений и Mini App.
type Telegram struct {
	Enabled  bool
	BotToken string
}

// Immich — опциональный внешний фотопровайдер.
type Immich struct {
	Enabled bool
	BaseURL string
	APIKey  string
}

// Load читает .env и переменные окружения, проверяет значения и возвращает
// конфигурацию. Все найденные ошибки перечисляются в одном сообщении.
func Load() (*Config, error) {
	if err := loadDotEnv(dotEnvPath); err != nil {
		return nil, err
	}

	cfg := &Config{}
	var p problems

	cfg.Env = envDefault("APP_ENV", "dev")
	switch cfg.Env {
	case "dev", "test", "prod":
	default:
		p.add("APP_ENV must be one of dev, test, prod (got %q)", cfg.Env)
	}

	port, err := envInt("APP_PORT", 8080)
	if err != nil {
		p.add("APP_PORT: %v", err)
	} else if port < 1 || port > 65535 {
		p.add("APP_PORT must be between 1 and 65535 (got %d)", port)
	} else {
		cfg.Port = port
	}

	baseURL := env("APP_BASE_URL")
	if baseURL == "" {
		baseURL = fmt.Sprintf("http://localhost:%d", cfg.Port)
	}
	if !isHTTPURL(baseURL) {
		p.add("APP_BASE_URL must be an absolute http(s) URL (got %q)", baseURL)
	} else {
		cfg.BaseURL = baseURL
	}

	cfg.SessionSecret = env("SESSION_SECRET")
	switch {
	case cfg.SessionSecret == "":
		p.add("SESSION_SECRET is required")
	case len(cfg.SessionSecret) < MinSessionSecretLen:
		p.add("SESSION_SECRET must be at least %d characters", MinSessionSecretLen)
	case cfg.Env == "prod" && strings.Contains(strings.ToLower(cfg.SessionSecret), "change-me"):
		p.add("SESSION_SECRET must not keep the example value in production")
	}

	cfg.LogLevel = envDefault("LOG_LEVEL", "info")
	if !oneOf(cfg.LogLevel, "debug", "info", "warn", "error") {
		p.add("LOG_LEVEL must be one of debug, info, warn, error (got %q)", cfg.LogLevel)
	}
	cfg.LogFormat = envDefault("LOG_FORMAT", "text")
	if !oneOf(cfg.LogFormat, "text", "json") {
		p.add("LOG_FORMAT must be text or json (got %q)", cfg.LogFormat)
	}

	cfg.Database = parseDatabase(&p)

	cfg.Media.Root = envDefault("MEDIA_ROOT", "./data/media")
	if cfg.Media.Root == "" {
		p.add("MEDIA_ROOT must not be empty")
	}
	cfg.Media.MaxUploadMB, err = envInt("MEDIA_MAX_UPLOAD_MB", 50)
	if err != nil {
		p.add("MEDIA_MAX_UPLOAD_MB: %v", err)
	} else if cfg.Media.MaxUploadMB < 1 {
		p.add("MEDIA_MAX_UPLOAD_MB must be positive (got %d)", cfg.Media.MaxUploadMB)
	}

	cfg.LLM.Enabled = envBool("LLM_ENABLED", false, &p)
	cfg.LLM.BaseURL = env("LLM_BASE_URL")
	cfg.LLM.APIKey = env("LLM_API_KEY")
	if cfg.LLM.Enabled && !isHTTPURL(cfg.LLM.BaseURL) {
		p.add("LLM_BASE_URL must be an absolute http(s) URL when LLM_ENABLED=true")
	}

	cfg.Telegram.Enabled = envBool("TELEGRAM_ENABLED", false, &p)
	cfg.Telegram.BotToken = env("TELEGRAM_BOT_TOKEN")
	if cfg.Telegram.Enabled && cfg.Telegram.BotToken == "" {
		p.add("TELEGRAM_BOT_TOKEN is required when TELEGRAM_ENABLED=true")
	}

	cfg.Immich.Enabled = envBool("IMMICH_ENABLED", false, &p)
	cfg.Immich.BaseURL = env("IMMICH_BASE_URL")
	cfg.Immich.APIKey = env("IMMICH_API_KEY")
	if cfg.Immich.Enabled {
		if !isHTTPURL(cfg.Immich.BaseURL) {
			p.add("IMMICH_BASE_URL must be an absolute http(s) URL when IMMICH_ENABLED=true")
		}
		if cfg.Immich.APIKey == "" {
			p.add("IMMICH_API_KEY is required when IMMICH_ENABLED=true")
		}
	}

	if err := p.err(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// LoadDatabase читает только параметры базы. Нужен служебным командам
// (например, миграциям), которым не требуется остальная конфигурация API.
func LoadDatabase() (Database, error) {
	if err := loadDotEnv(dotEnvPath); err != nil {
		return Database{}, err
	}
	var p problems
	database := parseDatabase(&p)
	if err := p.err(); err != nil {
		return Database{}, err
	}
	return database, nil
}

func parseDatabase(p *problems) Database {
	var database Database

	if raw := env("DATABASE_URL"); raw != "" {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") || u.Host == "" {
			p.add("DATABASE_URL must be a postgres:// URL")
			return database
		}
		database.URL = raw
	} else {
		name := envDefault("POSTGRES_DB", "linorian")
		user := envDefault("POSTGRES_USER", "linorian")
		password := env("POSTGRES_PASSWORD")
		host := envDefault("POSTGRES_HOST", "localhost")
		sslmode := envDefault("POSTGRES_SSLMODE", "disable")

		port, err := envInt("POSTGRES_PORT", 5432)
		switch {
		case err != nil:
			p.add("POSTGRES_PORT: %v", err)
		case port < 1 || port > 65535:
			p.add("POSTGRES_PORT must be between 1 and 65535 (got %d)", port)
		}
		if password == "" {
			p.add("POSTGRES_PASSWORD is required (or set DATABASE_URL)")
		}
		if !oneOf(sslmode, "disable", "allow", "prefer", "require", "verify-ca", "verify-full") {
			p.add("POSTGRES_SSLMODE must be a libpq sslmode (got %q)", sslmode)
		}
		if password != "" && host != "" && name != "" && user != "" {
			database.URL = postgresURL(user, password, host, port, name, sslmode)
		}
	}

	maxConns, err := envInt("POSTGRES_MAX_CONNS", 10)
	switch {
	case err != nil:
		p.add("POSTGRES_MAX_CONNS: %v", err)
	case maxConns < 1 || maxConns > 1000:
		p.add("POSTGRES_MAX_CONNS must be between 1 and 1000 (got %d)", maxConns)
	default:
		database.MaxConns = int32(maxConns)
	}

	return database
}

// postgresURL собирает строку подключения, экранируя логин и пароль.
func postgresURL(user, password, host string, port int, name, sslmode string) string {
	u := url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(user, password),
		Host:     net.JoinHostPort(host, strconv.Itoa(port)),
		Path:     "/" + name,
		RawQuery: "sslmode=" + url.QueryEscape(sslmode),
	}
	return u.String()
}

// problems накапливает ошибки конфигурации, чтобы показать их все сразу.
type problems []string

func (p *problems) add(format string, args ...any) {
	*p = append(*p, fmt.Sprintf(format, args...))
}

func (p problems) err() error {
	if len(p) == 0 {
		return nil
	}
	return fmt.Errorf("config: %s", strings.Join(p, "; "))
}

func env(key string) string {
	return strings.TrimSpace(os.Getenv(key))
}

func envDefault(key, fallback string) string {
	if v := env(key); v != "" {
		return v
	}
	return fallback
}

func envInt(key string, fallback int) (int, error) {
	raw := env(key)
	if raw == "" {
		return fallback, nil
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		return fallback, fmt.Errorf("must be an integer (got %q)", raw)
	}
	return v, nil
}

func envBool(key string, fallback bool, p *problems) bool {
	raw := env(key)
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		p.add("%s must be true or false (got %q)", key, raw)
		return fallback
	}
	return v
}

func isHTTPURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}

func oneOf(value string, allowed ...string) bool {
	for _, a := range allowed {
		if value == a {
			return true
		}
	}
	return false
}
