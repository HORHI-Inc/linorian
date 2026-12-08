// Package api собирает HTTP-контур LINORIAN: маршруты версии /api/v1,
// middleware сессии и общие middleware запроса.
//
// Роутер — единственное место, где доменные модули встречаются друг с другом:
// identity отвечает за вход и текущего пользователя, trees — за деревья и
// участие, платформенные пакеты — за конфигурацию, здоровье, ошибки и аудит.
// Сами модули о маршрутах друг друга не знают, поэтому сборка живёт здесь.
//
// Публичные маршруты — только те, где сессии ещё нет или она не нужна:
//
//	GET  /healthz                    — живость процесса и доступность БД
//	POST /api/v1/auth/register       — создание учётной записи
//	POST /api/v1/auth/login          — вход и выдача cookie сессии
//	POST /api/v1/auth/logout         — выход; без сессии тоже 204 (см. ниже)
//
// Всё остальное под /api/v1 требует действующей сессии. Выход оставлен
// публичным намеренно: обработчик identity.Logout сам терпит отсутствие cookie
// и в любом случае удаляет её, а повторный выход не должен быть ошибкой.
// Приём приглашения (internal/invitations, отдельная часть EP-004) — не
// публичный маршрут: принимающий уже вошёл, поэтому он вешается на защищённую
// часть роутера, когда пакет появится в ветке.
package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
	"github.com/HORHI-Inc/linorian/apps/api/internal/invitations"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/audit"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/config"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/healthz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// APIPrefix — префикс версии HTTP API, под которым живут доменные маршруты.
const APIPrefix = "/api/v1"

// Коды ошибок уровня роутера. Совпадают с кодами identity и trees: клиент
// различает ситуации по коду, а не по тексту сообщения.
const (
	codeUnauthorized = "unauthorized"
	codeInternal     = "internal_error"
)

// Deps — зависимости HTTP-контура, которые собирает main.
type Deps struct {
	Cfg     *config.Config
	Pool    *pgxpool.Pool
	Version string
	Logger  *slog.Logger
}

// NewRouter собирает HTTP-обработчик API: сервисы, журнал аудита, маршруты и
// общие middleware. Pool — боевой пул PostgreSQL; nil допускается только для
// сборки без базы (тесты и служебные проверки): тогда /healthz не проверяет
// базу, а журнал аудита не подключается, чтобы не писать в никуда.
//
// Cfg обязателен: из него берётся APP_ENV для флага Secure у cookie сессии.
func NewRouter(deps Deps) (http.Handler, error) {
	if deps.Cfg == nil {
		return nil, errors.New("api: не передана конфигурация")
	}

	logger := deps.Logger
	if logger == nil {
		logger = slog.Default()
	}

	identityService := identity.NewService(deps.Pool)
	treeService := trees.NewService(deps.Pool)
	var auditLogger *audit.Logger
	if deps.Pool != nil {
		auditLogger = audit.New(deps.Pool)
		treeService.SetAudit(auditLogger)
	}
	invitationService := invitations.NewService(deps.Pool, treeService, auditLogger)

	// nil-пул передаётся healthz как отсутствие зависимости, а не как
	// типизированный nil внутри интерфейса: иначе healthz принял бы его за
	// живой пул и упал на Ping.
	var pinger healthz.Pinger
	if deps.Pool != nil {
		pinger = deps.Pool
	}

	return newRouter(deps.Cfg, logger, deps.Version, pinger, identityService, treeService, invitationService), nil
}

// newRouter вешает маршруты поверх готовых сервисов. Отделён от NewRouter,
// чтобы HTTP-контур можно было проверить без PostgreSQL и подменить сервисы
// фейками в тестах.
func newRouter(
	cfg *config.Config,
	logger *slog.Logger,
	version string,
	pinger healthz.Pinger,
	auth identity.AuthService,
	treeService trees.ServiceAPI,
	invitationService invitations.ServiceAPI,
) http.Handler {
	getUser := func(ctx context.Context, token string) (identity.User, error) {
		return auth.UserByToken(ctx, token)
	}
	authHandler := identity.NewHandler(auth, cfg.Env == "prod")

	mux := http.NewServeMux()

	health := healthz.New(version, pinger)
	health.Log = logger
	mux.Handle("GET /healthz", health)

	// Публичная часть: сессии ещё нет или она не обязательна.
	mux.HandleFunc("POST "+APIPrefix+"/auth/register", authHandler.Register)
	mux.HandleFunc("POST "+APIPrefix+"/auth/login", authHandler.Login)
	mux.HandleFunc("POST "+APIPrefix+"/auth/logout", authHandler.Logout)

	// Текущий пользователь — уже защищённый маршрут.
	mux.Handle("GET "+APIPrefix+"/users/me", authMiddleware(http.HandlerFunc(authHandler.Me), getUser))

	// Доменные маршруты регистрируют себя сами; middleware сессии надевается
	// на всю защищённую часть целиком, поэтому новый модуль подхватывает
	// проверку сессии без правки роутера.
	protected := http.NewServeMux()
	trees.NewHandler(treeService).Register(protected, APIPrefix)
	invitations.NewHandler(invitationService).Register(protected, APIPrefix)
	mux.Handle(APIPrefix+"/", authMiddleware(protected, getUser))

	return httpx.Chain(mux,
		httpx.RequestID(),
		httpx.Recoverer(logger),
		httpx.AccessLog(logger),
	)
}

// authMiddleware проверяет cookie сессии и кладёт идентификатор пользователя в
// контекст через authz.WithUserID. Нет cookie, токен неизвестен, истёк или
// отозван — 401 в едином формате ошибки; сбой проверки (например, база
// недоступна) — 500 без подробностей наружу.
//
// getUser вынесен параметром, чтобы middleware проверялся тестами без
// PostgreSQL и без подделки cookie.
func authMiddleware(next http.Handler, getUser func(ctx context.Context, token string) (identity.User, error)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := identity.SessionTokenFromRequest(r)
		if token == "" {
			httpx.WriteError(w, http.StatusUnauthorized, codeUnauthorized, "требуется вход")
			return
		}

		user, err := getUser(r.Context(), token)
		if errors.Is(err, identity.ErrUnauthorized) {
			httpx.WriteError(w, http.StatusUnauthorized, codeUnauthorized, "требуется вход")
			return
		}
		if err != nil {
			slog.Default().Error("api: проверить сессию",
				"error", err,
				"method", r.Method,
				"path", r.URL.Path,
				"request_id", httpx.RequestIDFromContext(r.Context()),
			)
			httpx.WriteError(w, http.StatusInternalServerError, codeInternal, "внутренняя ошибка сервера")
			return
		}
		if user.ID == uuid.Nil {
			httpx.WriteError(w, http.StatusUnauthorized, codeUnauthorized, "требуется вход")
			return
		}

		next.ServeHTTP(w, r.WithContext(authz.WithUserID(r.Context(), user.ID)))
	})
}
