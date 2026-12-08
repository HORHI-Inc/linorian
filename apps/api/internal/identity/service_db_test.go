package identity_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Тесты с базой запускаются, только если задан DATABASE_URL; без него они
// пропускаются, чтобы `go test ./...` и гейт работали на машине без PostgreSQL.
//
//	DATABASE_URL='postgres://user:pass@localhost:5432/linorian?sslmode=disable' go test ./apps/api/internal/identity
//
// Каждый тест работает в собственной временной схеме: миграции уже применённой
// базы не нужны, параллельные прогоны и чужие данные не мешают друг другу.

// testSchemaDDL повторяет применимую часть миграций 00002 (app_user) и
// 00004 (session) в том виде, в каком её видит сервис. Копия намеренная: тест не
// зависит от того, применены ли миграции в этой базе, а расхождение с ними
// ловится приёмочным прогоном на настоящей схеме.
var testSchemaDDL = []string{
	`CREATE TABLE app_user (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		email text NOT NULL,
		display_name text NOT NULL DEFAULT '',
		password_hash text,
		is_platform_admin boolean NOT NULL DEFAULT false,
		created_at timestamptz NOT NULL DEFAULT now(),
		updated_at timestamptz NOT NULL DEFAULT now(),
		CONSTRAINT app_user_email_not_blank CHECK (btrim(email) <> '')
	)`,
	`CREATE UNIQUE INDEX app_user_email_lower_uidx ON app_user (lower(email))`,
	`CREATE TABLE session (
		id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
		user_id uuid NOT NULL REFERENCES app_user(id) ON DELETE CASCADE,
		token_hash bytea NOT NULL,
		created_at timestamptz NOT NULL DEFAULT now(),
		expires_at timestamptz NOT NULL,
		revoked_at timestamptz,
		user_agent text NOT NULL DEFAULT '',
		ip_hash text NOT NULL DEFAULT '',
		CONSTRAINT session_token_hash_unique UNIQUE (token_hash)
	)`,
}

// newTestService поднимает сервис поверх временной схемы и убирает её за собой.
func newTestService(t *testing.T) (*pgxpool.Pool, *identity.Service) {
	t.Helper()

	databaseURL := strings.TrimSpace(os.Getenv("DATABASE_URL"))
	if databaseURL == "" {
		t.Skip("DATABASE_URL пуст: тесты с базой пропущены")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)

	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		t.Fatalf("разобрать DATABASE_URL: %v", err)
	}
	schema := "identity_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")[:16]
	cfg.ConnConfig.RuntimeParams["search_path"] = schema

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		t.Fatalf("подключиться к базе: %v", err)
	}
	t.Cleanup(pool.Close)

	if _, err := pool.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatalf("создать временную схему %s (нужны права на CREATE в базе): %v", schema, err)
	}
	t.Cleanup(func() {
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer dropCancel()
		if _, err := pool.Exec(dropCtx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Logf("не удалось удалить схему %s: %v", schema, err)
		}
	})

	for _, statement := range testSchemaDDL {
		if _, err := pool.Exec(ctx, statement); err != nil {
			t.Fatalf("создать таблицы во временной схеме: %v", err)
		}
	}
	return pool, identity.NewService(pool)
}

// passwordHash читает сохранённый хэш пароля напрямую из базы.
func passwordHash(t *testing.T, pool *pgxpool.Pool, userID uuid.UUID) string {
	t.Helper()
	var hash string
	err := pool.QueryRow(context.Background(),
		`SELECT coalesce(password_hash, '') FROM app_user WHERE id = $1`, userID).Scan(&hash)
	if err != nil {
		t.Fatalf("прочитать password_hash: %v", err)
	}
	return hash
}

func TestRegisterStoresNormalizedUser(t *testing.T) {
	pool, service := newTestService(t)
	ctx := context.Background()

	before := time.Now().UTC()
	user, err := service.Register(ctx, "  Ivan.Petrov@Example.COM  ", "correct horse battery", "  Иван Петров  ")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	switch {
	case user.ID == uuid.Nil:
		t.Error("ID не заполнен")
	case user.Email != "ivan.petrov@example.com":
		t.Errorf("email: получили %q, хотим нормализованный %q", user.Email, "ivan.petrov@example.com")
	case user.DisplayName != "Иван Петров":
		t.Errorf("имя: получили %q, хотим с обрезанными пробелами", user.DisplayName)
	case user.IsPlatformAdmin:
		t.Error("новый пользователь не должен быть администратором платформы")
	case user.CreatedAt.Before(before.Add(-time.Minute)) || user.CreatedAt.After(time.Now().UTC().Add(time.Minute)):
		t.Errorf("created_at вне разумного окна: %s", user.CreatedAt)
	}

	hash := passwordHash(t, pool, user.ID)
	if !strings.HasPrefix(hash, "argon2id$v=19$m=65536,t=3,p=2$") {
		t.Errorf("пароль сохранён не в формате спеки: %q", hash)
	}
	if strings.Contains(hash, "correct horse battery") {
		t.Fatal("в базе лежит пароль открытым текстом")
	}
	if ok, err := identity.VerifyPassword("correct horse battery", hash); err != nil || !ok {
		t.Fatalf("сохранённый хэш не подтверждает пароль: ok=%v err=%v", ok, err)
	}
}

func TestRegisterDuplicateEmailCaseInsensitive(t *testing.T) {
	_, service := newTestService(t)
	ctx := context.Background()

	if _, err := service.Register(ctx, "ivan@example.com", "correct horse battery", "Иван"); err != nil {
		t.Fatalf("первая регистрация: %v", err)
	}
	_, err := service.Register(ctx, "IVAN@Example.com", "another good password", "Иван Второй")
	if !errors.Is(err, identity.ErrEmailTaken) {
		t.Fatalf("повторный email: получили %v, хотим ErrEmailTaken", err)
	}
}

// TestRegisterConcurrentDuplicate проверяет, что дубль ловится уникальным
// индексом, а не предварительным SELECT: две одновременные регистрации одного
// email дают ровно одну учётную запись.
func TestRegisterConcurrentDuplicate(t *testing.T) {
	_, service := newTestService(t)
	ctx := context.Background()

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		success int
		taken   int
	)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := service.Register(ctx, "race@example.com", "correct horse battery", "Гонка")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				success++
			case errors.Is(err, identity.ErrEmailTaken):
				taken++
			default:
				t.Errorf("неожиданная ошибка: %v", err)
			}
		}()
	}
	wg.Wait()

	if success != 1 || taken != 1 {
		t.Fatalf("успешных регистраций %d, отказов по дублю %d; хотим 1 и 1", success, taken)
	}
}

func TestRegisterBoundaryLengths(t *testing.T) {
	_, service := newTestService(t)
	ctx := context.Background()

	name100 := strings.Repeat("И", 100) // 200 байт, 100 символов
	user, err := service.Register(ctx, "boundary@example.com", "correct horse battery", name100)
	if err != nil {
		t.Fatalf("имя ровно из 100 символов должно приниматься: %v", err)
	}
	if user.DisplayName != name100 {
		t.Errorf("имя сохранено не полностью: %d символов", len([]rune(user.DisplayName)))
	}

	if _, err := service.Register(ctx, "boundary2@example.com", "correct horse battery", strings.Repeat("И", 101)); !errors.Is(err, identity.ErrValidation) {
		t.Fatalf("имя из 101 символа: получили %v, хотим ErrValidation", err)
	}
}

func TestAuthenticate(t *testing.T) {
	pool, service := newTestService(t)
	ctx := context.Background()

	const password = "correct horse battery"
	registered, err := service.Register(ctx, "Olga@Example.com", password, "Ольга")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	t.Run("верный пароль и любой регистр email", func(t *testing.T) {
		for _, email := range []string{"Olga@Example.com", "olga@example.com", "  OLGA@EXAMPLE.COM  "} {
			user, err := service.Authenticate(ctx, email, password)
			if err != nil {
				t.Fatalf("%q: Authenticate: %v", email, err)
			}
			if user.ID != registered.ID {
				t.Errorf("%q: получили ID %s, хотим %s", email, user.ID, registered.ID)
			}
		}
	})

	t.Run("неверный пароль", func(t *testing.T) {
		_, err := service.Authenticate(ctx, "olga@example.com", "wrong horse battery")
		if !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatalf("получили %v, хотим ErrInvalidCredentials", err)
		}
	})

	t.Run("неизвестный email", func(t *testing.T) {
		_, err := service.Authenticate(ctx, "nobody@example.com", password)
		if !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatalf("получили %v, хотим ErrInvalidCredentials", err)
		}
	})

	t.Run("учётная запись без пароля", func(t *testing.T) {
		external := uuid.New()
		if _, err := pool.Exec(ctx,
			`INSERT INTO app_user (id, email, display_name) VALUES ($1, $2, $3)`,
			external, "external@example.com", "Внешний вход"); err != nil {
			t.Fatalf("подготовить учётную запись без пароля: %v", err)
		}
		_, err := service.Authenticate(ctx, "external@example.com", password)
		if !errors.Is(err, identity.ErrInvalidCredentials) {
			t.Fatalf("получили %v, хотим ErrInvalidCredentials", err)
		}
	})
}

// TestAuthenticateDoesNotDistinguishErrors фиксирует одинаковый ответ на
// «нет такого email» и «неверный пароль»: по ошибке нельзя понять, существует
// ли учётная запись.
func TestAuthenticateDoesNotDistinguishErrors(t *testing.T) {
	_, service := newTestService(t)
	ctx := context.Background()

	if _, err := service.Register(ctx, "secret@example.com", "correct horse battery", "Секрет"); err != nil {
		t.Fatalf("Register: %v", err)
	}

	_, missingErr := service.Authenticate(ctx, "nobody@example.com", "correct horse battery")
	_, wrongPassErr := service.Authenticate(ctx, "secret@example.com", "incorrect horse battery")

	if missingErr == nil || wrongPassErr == nil {
		t.Fatalf("ожидали две ошибки, получили %v и %v", missingErr, wrongPassErr)
	}
	if missingErr.Error() != wrongPassErr.Error() {
		t.Errorf("ошибки различаются: %q и %q", missingErr, wrongPassErr)
	}
	if missingErr.Error() != identity.ErrInvalidCredentials.Error() {
		t.Errorf("текст ошибки изменился: %q", missingErr)
	}
}

func TestSessionLifecycle(t *testing.T) {
	pool, service := newTestService(t)
	ctx := context.Background()

	user, err := service.Register(ctx, "session@example.com", "correct horse battery", "Сессия")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	before := time.Now().UTC()
	token, expires, err := service.CreateSession(ctx, user.ID)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if len(token) != 43 {
		t.Fatalf("длина токена: получили %d, хотим 43", len(token))
	}
	ttl := expires.Sub(before)
	if ttl < identity.SessionTTL-time.Minute || ttl > identity.SessionTTL+time.Minute {
		t.Fatalf("срок сессии %s, хотим около %s", ttl, identity.SessionTTL)
	}

	// В базе — SHA-256 токена, не сам токен.
	var storedHash []byte
	var storedExpires time.Time
	err = pool.QueryRow(ctx, `SELECT token_hash, expires_at FROM session WHERE user_id = $1`, user.ID).
		Scan(&storedHash, &storedExpires)
	if err != nil {
		t.Fatalf("прочитать сессию: %v", err)
	}
	if !bytes.Equal(storedHash, identity.HashSessionToken(token)) {
		t.Fatal("в базе не SHA-256 токена")
	}
	if !storedExpires.Equal(expires) {
		t.Errorf("expires_at: в базе %s, в ответе %s", storedExpires, expires)
	}
	var plain int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM session WHERE token_hash = $1`, []byte(token)).Scan(&plain); err != nil {
		t.Fatalf("проверить отсутствие открытого токена: %v", err)
	}
	if plain != 0 {
		t.Fatal("открытый токен найден в базе")
	}

	owner, err := service.UserByToken(ctx, token)
	if err != nil {
		t.Fatalf("UserByToken: %v", err)
	}
	if owner.ID != user.ID || owner.Email != user.Email {
		t.Errorf("владелец сессии: получили %+v, хотим %+v", owner, user)
	}

	if err := service.RevokeSession(ctx, token); err != nil {
		t.Fatalf("RevokeSession: %v", err)
	}
	if _, err := service.UserByToken(ctx, token); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("после отзыва: получили %v, хотим ErrUnauthorized", err)
	}
	var revokedAt *time.Time
	if err := pool.QueryRow(ctx, `SELECT revoked_at FROM session WHERE user_id = $1`, user.ID).Scan(&revokedAt); err != nil {
		t.Fatalf("прочитать revoked_at: %v", err)
	}
	if revokedAt == nil {
		t.Error("revoked_at не выставлен")
	}

	// Повторный отзыв — не ошибка: выход идемпотентен.
	if err := service.RevokeSession(ctx, token); err != nil {
		t.Fatalf("повторный RevokeSession: %v", err)
	}
}

func TestUserByTokenRejectsInvalid(t *testing.T) {
	pool, service := newTestService(t)
	ctx := context.Background()

	user, err := service.Register(ctx, "invalid@example.com", "correct horse battery", "Сессия")
	if err != nil {
		t.Fatalf("Register: %v", err)
	}

	t.Run("пустой токен", func(t *testing.T) {
		if _, err := service.UserByToken(ctx, ""); !errors.Is(err, identity.ErrUnauthorized) {
			t.Fatalf("получили %v, хотим ErrUnauthorized", err)
		}
	})

	t.Run("неизвестный токен", func(t *testing.T) {
		if _, err := service.UserByToken(ctx, "never-issued-token"); !errors.Is(err, identity.ErrUnauthorized) {
			t.Fatalf("получили %v, хотим ErrUnauthorized", err)
		}
	})

	t.Run("истёкшая сессия", func(t *testing.T) {
		token, _, err := service.CreateSession(ctx, user.ID)
		if err != nil {
			t.Fatalf("CreateSession: %v", err)
		}
		if _, err := pool.Exec(ctx,
			`UPDATE session SET expires_at = now() - interval '1 second' WHERE token_hash = $1`,
			identity.HashSessionToken(token)); err != nil {
			t.Fatalf("сдвинуть срок: %v", err)
		}
		if _, err := service.UserByToken(ctx, token); !errors.Is(err, identity.ErrUnauthorized) {
			t.Fatalf("получили %v, хотим ErrUnauthorized", err)
		}
	})

	t.Run("отозванная сессия", func(t *testing.T) {
		token, err := identity.NewSessionToken()
		if err != nil {
			t.Fatalf("NewSessionToken: %v", err)
		}
		if _, err := pool.Exec(ctx,
			`INSERT INTO session (user_id, token_hash, expires_at, revoked_at)
			 VALUES ($1, $2, now() + interval '1 day', now())`,
			user.ID, identity.HashSessionToken(token)); err != nil {
			t.Fatalf("подготовить отозванную сессию: %v", err)
		}
		if _, err := service.UserByToken(ctx, token); !errors.Is(err, identity.ErrUnauthorized) {
			t.Fatalf("получили %v, хотим ErrUnauthorized", err)
		}
	})
}

func TestRevokeSessionEmptyToken(t *testing.T) {
	_, service := newTestService(t)

	if err := service.RevokeSession(context.Background(), ""); !errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("получили %v, хотим ErrUnauthorized", err)
	}
}

func TestCreateSessionUnknownUser(t *testing.T) {
	_, service := newTestService(t)

	// Внешний ключ не даёт открыть сессию несуществующей учётной записи.
	_, _, err := service.CreateSession(context.Background(), uuid.New())
	if err == nil {
		t.Fatal("сессия для несуществующего пользователя создалась")
	}
	if errors.Is(err, identity.ErrUnauthorized) {
		t.Fatalf("это ошибка базы, а не авторизации: %v", err)
	}
	if !strings.Contains(fmt.Sprint(err), "identity:") {
		t.Errorf("ошибка не помечена пакетом: %v", err)
	}
}
