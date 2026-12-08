package identity

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// User — учётная запись LINORIAN. Пароля и хэша в этом типе нет: наружу они не
// отдаются ни в JSON, ни в логах.
type User struct {
	ID              uuid.UUID
	Email           string
	DisplayName     string
	IsPlatformAdmin bool
	CreatedAt       time.Time
}

// Ошибки уровня сервиса. Вызывающий код различает их errors.Is, а не по тексту:
// текст ошибки может меняться, а код ответа — нет.
var (
	// ErrValidation — данные не прошли проверку. Конкретное поле и причина — в
	// *ValidationError.
	ErrValidation = errors.New("identity: данные не прошли проверку")
	// ErrEmailTaken — учётная запись с таким email уже есть (без учёта регистра).
	ErrEmailTaken = errors.New("identity: email уже зарегистрирован")
	// ErrInvalidCredentials — неверный email или пароль. Наружу причина не
	// раскрывается: «нет пользователя» и «не тот пароль» неразличимы.
	ErrInvalidCredentials = errors.New("identity: неверный email или пароль")
	// ErrUnauthorized — сессия недействительна: токена нет, он неизвестен,
	// истёк или отозван.
	ErrUnauthorized = errors.New("identity: сессия недействительна")
)

// Границы полей ввода. Пароль ограничен сверху не из вредности: argon2id
// хэширует всё, что дали, и тело на мегабайт — это отказ в обслуживании.
const (
	minPasswordLength    = 10
	maxPasswordLength    = 1024
	maxDisplayNameLength = 100
	maxEmailLength       = 254
)

// ValidationError — ошибка проверки конкретного поля. Оборачивает ErrValidation,
// поэтому errors.Is(err, ErrValidation) работает для любого поля.
type ValidationError struct {
	Field   string // имя поля как в JSON: email, password, displayName
	Message string // причина на русском: её можно показать пользователю
}

// Error описывает ошибку проверки.
func (e *ValidationError) Error() string {
	return "identity: " + e.Field + ": " + e.Message
}

// Unwrap связывает ошибку поля с ErrValidation.
func (e *ValidationError) Unwrap() error { return ErrValidation }

// Service — учётные записи и сессии. Все обращения к базе идут под контекстом
// запроса; пул приходит снаружи, чтобы сервис был обычным объектом, а не
// глобальным состоянием.
type Service struct {
	pool *pgxpool.Pool
}

// NewService собирает сервис поверх пула подключений.
func NewService(pool *pgxpool.Pool) *Service {
	return &Service{pool: pool}
}

// Register создаёт учётную запись и возвращает её. Email приводится к нижнему
// регистру и проверяется на формат, пароль — на минимальную длину, имя — на
// длину. Повторный email (без учёта регистра) даёт ErrEmailTaken: проверку
// делает уникальный индекс базы, а не предварительный SELECT, иначе два
// одновременных запроса создали бы дубль.
func (s *Service) Register(ctx context.Context, email, password, displayName string) (User, error) {
	normalized, err := normalizeEmail(email)
	if err != nil {
		return User{}, err
	}
	if err := validatePassword(password); err != nil {
		return User{}, err
	}
	name, err := normalizeDisplayName(displayName)
	if err != nil {
		return User{}, err
	}

	hash, err := HashPassword(password)
	if err != nil {
		return User{}, err
	}

	const query = `
		INSERT INTO app_user (email, display_name, password_hash)
		VALUES ($1, $2, $3)
		RETURNING id, email, display_name, is_platform_admin, created_at`

	var user User
	err = s.pool.QueryRow(ctx, query, normalized, name, hash).
		Scan(&user.ID, &user.Email, &user.DisplayName, &user.IsPlatformAdmin, &user.CreatedAt)
	if err != nil {
		if isUniqueViolation(err) {
			return User{}, ErrEmailTaken
		}
		return User{}, fmt.Errorf("identity: создать учётную запись: %w", err)
	}
	return user, nil
}

// Authenticate проверяет email и пароль. Любая неудача — ErrInvalidCredentials:
// вызывающий не должен уметь отличить отсутствующую учётную запись от неверного
// пароля ни по ошибке, ни по времени ответа (для отсутствующей учётной записи
// всё равно считается argon2id по фиктивному хэшу).
func (s *Service) Authenticate(ctx context.Context, email, password string) (User, error) {
	const query = `
		SELECT id, email, display_name, is_platform_admin, created_at, coalesce(password_hash, '')
		FROM app_user
		WHERE lower(email) = lower($1)`

	var user User
	var hash string
	err := s.pool.QueryRow(ctx, query, strings.TrimSpace(email)).
		Scan(&user.ID, &user.Email, &user.DisplayName, &user.IsPlatformAdmin, &user.CreatedAt, &hash)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		verifyDummyPassword(password)
		return User{}, ErrInvalidCredentials
	case err != nil:
		return User{}, fmt.Errorf("identity: найти учётную запись: %w", err)
	case hash == "":
		// Учётная запись без пароля: вход только через внешнего провайдера.
		verifyDummyPassword(password)
		return User{}, ErrInvalidCredentials
	}

	ok, err := VerifyPassword(password, hash)
	if err != nil || !ok {
		return User{}, ErrInvalidCredentials
	}
	return user, nil
}

// CreateSession открывает сессию пользователя. Возвращается открытый токен —
// его видят только клиент и вызывающий код; в базе остаётся SHA-256 токена.
// Срок — SessionTTL (30 дней) от текущего момента.
func (s *Service) CreateSession(ctx context.Context, userID uuid.UUID) (token string, expires time.Time, err error) {
	token, err = NewSessionToken()
	if err != nil {
		return "", time.Time{}, err
	}
	// timestamptz хранит микросекунды: усечение делает срок в базе и в ответе
	// одним и тем же значением.
	expires = time.Now().UTC().Add(SessionTTL).Truncate(time.Microsecond)

	const query = `INSERT INTO session (user_id, token_hash, expires_at) VALUES ($1, $2, $3)`
	if _, err := s.pool.Exec(ctx, query, userID, HashSessionToken(token), expires); err != nil {
		return "", time.Time{}, fmt.Errorf("identity: создать сессию: %w", err)
	}
	return token, expires, nil
}

// UserByToken возвращает владельца действующей сессии. Пустой, неизвестный,
// истёкший или отозванный токен даёт ErrUnauthorized — без подробностей.
func (s *Service) UserByToken(ctx context.Context, token string) (User, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return User{}, ErrUnauthorized
	}

	const query = `
		SELECT u.id, u.email, u.display_name, u.is_platform_admin, u.created_at
		FROM session s
		JOIN app_user u ON u.id = s.user_id
		WHERE s.token_hash = $1 AND s.revoked_at IS NULL AND s.expires_at > now()`

	var user User
	err := s.pool.QueryRow(ctx, query, HashSessionToken(token)).
		Scan(&user.ID, &user.Email, &user.DisplayName, &user.IsPlatformAdmin, &user.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrUnauthorized
	}
	if err != nil {
		return User{}, fmt.Errorf("identity: проверить сессию: %w", err)
	}
	return user, nil
}

// RevokeSession отзывает сессию: после этого её токен не принимается. Отзыв
// идемпотентен — повторный выход с тем же токеном не ошибка. Пустой токен —
// ErrUnauthorized: отзывать нечего.
func (s *Service) RevokeSession(ctx context.Context, token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return ErrUnauthorized
	}

	const query = `UPDATE session SET revoked_at = now() WHERE token_hash = $1 AND revoked_at IS NULL`
	if _, err := s.pool.Exec(ctx, query, HashSessionToken(token)); err != nil {
		return fmt.Errorf("identity: отозвать сессию: %w", err)
	}
	return nil
}

// normalizeEmail приводит email к виду хранения и проверяет формат: локальная
// часть, «@», домен с точкой. Полноценную проверку адреса делает только письмо;
// здесь важно отсечь заведомую опечатку до запроса в базу.
func normalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	switch {
	case email == "":
		return "", &ValidationError{Field: "email", Message: "email обязателен"}
	case len(email) > maxEmailLength:
		return "", &ValidationError{Field: "email", Message: fmt.Sprintf("email длиннее %d символов", maxEmailLength)}
	case strings.ContainsAny(email, " \t\r\n"):
		return "", &ValidationError{Field: "email", Message: "email не должен содержать пробелов"}
	}

	local, domain, found := strings.Cut(email, "@")
	if !found || local == "" || domain == "" {
		return "", &ValidationError{Field: "email", Message: "email должен содержать локальную часть и домен"}
	}
	if strings.Contains(domain, "@") {
		return "", &ValidationError{Field: "email", Message: "в email не может быть двух «@»"}
	}
	if !strings.Contains(domain, ".") || strings.HasPrefix(domain, ".") ||
		strings.HasSuffix(domain, ".") || strings.Contains(domain, "..") {
		return "", &ValidationError{Field: "email", Message: "домен email должен содержать точку"}
	}
	return email, nil
}

// validatePassword проверяет длину пароля. Минимум — 10 символов, а не байт:
// кириллица в UTF-8 занимает два байта, и «10 байт» отсекали бы короткие, но
// допустимые пароли.
func validatePassword(password string) error {
	length := utf8.RuneCountInString(password)
	switch {
	case length < minPasswordLength:
		return &ValidationError{
			Field:   "password",
			Message: fmt.Sprintf("пароль должен быть не короче %d символов", minPasswordLength),
		}
	case length > maxPasswordLength:
		return &ValidationError{
			Field:   "password",
			Message: fmt.Sprintf("пароль должен быть не длиннее %d символов", maxPasswordLength),
		}
	}
	return nil
}

// normalizeDisplayName обрезает пробелы по краям и проверяет длину. Пустое имя
// допустимо: интерфейс подставит email, а модель данных не требует имени.
func normalizeDisplayName(raw string) (string, error) {
	name := strings.TrimSpace(raw)
	if utf8.RuneCountInString(name) > maxDisplayNameLength {
		return "", &ValidationError{
			Field:   "displayName",
			Message: fmt.Sprintf("имя должно быть не длиннее %d символов", maxDisplayNameLength),
		}
	}
	return name, nil
}

// uniqueViolationCode — SQLSTATE нарушения уникальности.
const uniqueViolationCode = "23505"

// isUniqueViolation отличает дубль email от прочих ошибок базы.
func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == uniqueViolationCode
}

// dummyPasswordHash — хэш для выравнивания времени ответа при отсутствующей
// учётной записи. Считается один раз на процесс, лениво: тесты, которым вход не
// нужен, не платят за 64 МиБ.
var dummyPasswordHash = sync.OnceValue(func() string {
	hash, err := HashPassword("linorian-dummy-password-for-timing")
	if err != nil {
		return ""
	}
	return hash
})

// verifyDummyPassword считает argon2id вхолостую, чтобы «нет пользователя» и
// «неверный пароль» отвечали за одинаковое время.
func verifyDummyPassword(password string) {
	if hash := dummyPasswordHash(); hash != "" {
		_, _ = VerifyPassword(password, hash)
	}
}
