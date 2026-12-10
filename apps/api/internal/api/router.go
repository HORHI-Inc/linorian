// Package api собирает HTTP-контур LINORIAN: маршруты версии /api/v1,
// middleware сессии и общие middleware запроса.
//
// Роутер — единственное место, где доменные модули встречаются друг с другом:
// identity отвечает за вход и текущего пользователя, trees — за деревья и
// участие, person/family/event — за ядро генеалогии, source — за архивы,
// источники и цитаты, assertion — за утверждения и доказательства, media — за
// медиаобъекты и Storage Adapter, place — за места, их названия и карту,
// treeview — за поиск и срез графа, archive — за резервное копирование дерева
// (JSON-архив), export — за SVG/PDF сцену дерева, платформенные пакеты — за
// конфигурацию, здоровье, ошибки, историю изменений и аудит.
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
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/archive"
	"github.com/HORHI-Inc/linorian/apps/api/internal/assertion"
	"github.com/HORHI-Inc/linorian/apps/api/internal/event"
	"github.com/HORHI-Inc/linorian/apps/api/internal/export"
	"github.com/HORHI-Inc/linorian/apps/api/internal/family"
	"github.com/HORHI-Inc/linorian/apps/api/internal/identity"
	"github.com/HORHI-Inc/linorian/apps/api/internal/invitations"
	"github.com/HORHI-Inc/linorian/apps/api/internal/media"
	"github.com/HORHI-Inc/linorian/apps/api/internal/person"
	"github.com/HORHI-Inc/linorian/apps/api/internal/place"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/audit"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/config"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/healthz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/storage"
	"github.com/HORHI-Inc/linorian/apps/api/internal/source"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/HORHI-Inc/linorian/apps/api/internal/treeview"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// APIPrefix — префикс версии HTTP API, под которым живут доменные маршруты.
const APIPrefix = "/api/v1"

// Коды ошибок уровня роутера. Совпадают с кодами identity и trees: клиент
// различает ситуации по коду, а не по тексту сообщения.
const (
	codeUnauthorized = "unauthorized"
	codeForbidden    = "forbidden"
	codeNotFound     = "not_found"
	codeValidation   = "validation_error"
	codeInternal     = "internal_error"
)

// Deps — зависимости HTTP-контура, которые собирает main.
type Deps struct {
	Cfg     *config.Config
	Pool    *pgxpool.Pool
	Media   storage.Storage
	Version string
	Logger  *slog.Logger
}

// NewRouter собирает HTTP-обработчик API: сервисы, журнал аудита, маршруты и
// общие middleware. Pool — боевой пул PostgreSQL; nil допускается только для
// сборки без базы (тесты и служебные проверки): тогда /healthz не проверяет
// базу, а журнал аудита не подключается, чтобы не писать в никуда.
//
// Media — Storage Adapter медиафайлов (локальный том или S3 позже). nil тоже
// допустим только без базы: сервис медиа собирается, но загрузка и выдача
// оригинала отвечают internal_error, а не паникуют.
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
	history := revision.New(deps.Pool)
	var auditLogger *audit.Logger
	if deps.Pool != nil {
		auditLogger = audit.New(deps.Pool)
		treeService.SetAudit(auditLogger)
	}
	invitationService := invitations.NewService(deps.Pool, treeService, auditLogger)

	// Доменные сервисы M2 собираются и при nil-пуле: конструкторы только
	// сохраняют зависимости, а в базу ходят обработчики под сессией. Без базы
	// сессию не проверить, поэтому такие запросы до них не доходят — как и у
	// trees. История — общий журнал платформы, его же получают три сервиса.
	personService := person.NewService(deps.Pool, treeService, history)
	familyService := family.NewService(deps.Pool, treeService, history)
	eventService := event.NewService(deps.Pool, treeService, history)
	treeviewService := treeview.NewService(deps.Pool, treeService)

	// Исследовательский слой Phase 2: архивы/источники/цитаты, утверждения с
	// доказательствами, медиа и места. Все четыре сервиса получают общий
	// treeService как RoleLookup и общий журнал истории; медиа ещё и Storage
	// Adapter из Deps. nil-хранилище не мешает сборке без базы: загрузка и
	// выдача оригинала вернут internal_error на уровне обработчика.
	sourceService := source.NewService(deps.Pool, treeService, history)
	assertionService := assertion.NewService(deps.Pool, treeService, history)
	placeService := place.NewService(deps.Pool, treeService, history)
	mediaService := media.NewService(deps.Pool, treeService, deps.Media, history)

	// Резервное копирование и экспорт сцены собираются по тем же правилам, что
	// и остальные доменные сервисы: при nil-пуле конструкторы только сохраняют
	// зависимости, а в хранилище ходят обработчики под сессией. Архив проверяет
	// участие сам (archive.RoleLookup), экспорт сцены дополнительно берёт граф
	// из treeview, поэтому оба получают уже собранный treeService.
	archiveService := archive.NewService(deps.Pool, treeService)
	exportService := export.NewService(treeviewService, treeService)

	// nil-пул передаётся healthz как отсутствие зависимости, а не как
	// типизированный nil внутри интерфейса: иначе healthz принял бы его за
	// живой пул и упал на Ping.
	var pinger healthz.Pinger
	if deps.Pool != nil {
		pinger = deps.Pool
	}

	return newRouter(deps.Cfg, logger, deps.Version, pinger, identityService, treeService,
		invitationService, personService, familyService, eventService, sourceService,
		assertionService, mediaService, placeService, treeviewService,
		archiveService, exportService, history), nil
}

// treeAccess — сервис деревьев для сборки: маршруты деревьев и доменных
// сущностей плюс проверка роли, нужная истории и графу. trees.ServiceAPI
// намеренно не расширяется: контракт доменного пакета принадлежит ему.
type treeAccess interface {
	trees.ServiceAPI
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// revisionLister — чтение журнала изменений, нужное маршруту истории.
// Интерфейс объявлен здесь, а не в revision: журналу не нужно знать о HTTP.
type revisionLister interface {
	List(ctx context.Context, treeID uuid.UUID, entityType string, entityID uuid.UUID, limit int) ([]revision.Row, error)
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
	treeService treeAccess,
	invitationService invitations.ServiceAPI,
	personService person.ServiceAPI,
	familyService family.ServiceAPI,
	eventService event.ServiceAPI,
	sourceService source.ServiceAPI,
	assertionService assertion.ServiceAPI,
	mediaService media.ServiceAPI,
	placeService place.ServiceAPI,
	treeviewService treeview.ServiceAPI,
	archiveService archive.ServiceAPI,
	exportService export.ServiceAPI,
	history revisionLister,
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
	person.NewHandler(personService).Register(protected, APIPrefix)
	family.NewHandler(familyService).Register(protected, APIPrefix)
	event.NewHandler(eventService).Register(protected, APIPrefix)
	// Исследовательский слой Phase 2: источники, утверждения, медиа и места.
	// Каждый модуль вешает свои маршруты сам под защищённым префиксом.
	source.NewHandler(sourceService).Register(protected, APIPrefix)
	assertion.NewHandler(assertionService).Register(protected, APIPrefix)
	media.NewHandler(mediaService).Register(protected, APIPrefix)
	place.NewHandler(placeService).Register(protected, APIPrefix)
	treeview.NewHandler(treeviewService).Register(protected, APIPrefix)
	// Экспорт дерева — два модуля на одном префиксе: archive отдаёт JSON-архив
	// по /trees/{treeId}/export, export — SVG и PDF по /export.svg и /export.pdf.
	// Шаблоны не конфликтуют: суффикс формата — литеральный сегмент.
	archiveHandler := archive.NewHandler(archiveService)
	archiveHandler.Logger = logger
	archiveHandler.Register(protected, APIPrefix)
	export.NewHandler(exportService).Register(protected, APIPrefix)
	(&revisionsHandler{trees: treeService, history: history, logger: logger}).Register(protected, APIPrefix)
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

// revisionsHandler — история изменений сущности дерева. Журнал платформенный,
// поэтому проверку участия делает роутер через trees: чужое дерево
// неотличимо от несуществующего, а роль ниже участника не читает историю.
type revisionsHandler struct {
	trees   treeAccess
	history revisionLister
	logger  *slog.Logger
}

// Register вешает маршрут истории на mux под префиксом prefix. Префикс
// задаётся без завершающего слэша, например "/api/v1"; пустая строка — корень.
//
//	GET {prefix}/trees/{treeId}/revisions?entityType=&entityId=
func (h *revisionsHandler) Register(mux *http.ServeMux, prefix string) {
	base := strings.TrimSuffix(prefix, "/")
	mux.HandleFunc("GET "+base+"/trees/{treeId}/revisions", h.List)
}

// revisionJSON — строка истории в ответе API. before и after отдаются как
// есть: это снимки сущности, которые записал доменный сервис.
type revisionJSON struct {
	ID         int64           `json:"id"`
	EntityType string          `json:"entityType"`
	EntityID   uuid.UUID       `json:"entityId"`
	Action     string          `json:"action"`
	Before     json.RawMessage `json:"before"`
	After      json.RawMessage `json:"after"`
	CreatedAt  time.Time       `json:"createdAt"`
	ActorID    *uuid.UUID      `json:"actorId"`
}

type revisionListJSON struct {
	Revisions []revisionJSON `json:"revisions"`
}

// List обрабатывает GET /trees/{treeId}/revisions. Оба параметра запроса
// обязательны: история читается для конкретной сущности, а не для дерева
// целиком.
func (h *revisionsHandler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := authz.UserIDFrom(r.Context())
	if !ok {
		httpx.WriteError(w, http.StatusUnauthorized, codeUnauthorized, "требуется аутентификация")
		return
	}

	treeID, err := uuid.Parse(strings.TrimSpace(r.PathValue("treeId")))
	if err != nil || treeID == uuid.Nil {
		httpx.WriteError(w, http.StatusBadRequest, codeValidation, "некорректный идентификатор дерева")
		return
	}

	query := r.URL.Query()
	entityType := strings.TrimSpace(query.Get("entityType"))
	if entityType == "" {
		httpx.WriteError(w, http.StatusBadRequest, codeValidation, "параметр entityType обязателен")
		return
	}
	entityID, err := uuid.Parse(strings.TrimSpace(query.Get("entityId")))
	if err != nil || entityID == uuid.Nil {
		httpx.WriteError(w, http.StatusBadRequest, codeValidation, "параметр entityId должен быть UUID")
		return
	}

	role, err := h.trees.RoleOf(r.Context(), userID, treeID)
	if err != nil {
		switch {
		case errors.Is(err, trees.ErrNotFound):
			httpx.WriteError(w, http.StatusNotFound, codeNotFound, "дерево не найдено")
		case errors.Is(err, trees.ErrValidation):
			httpx.WriteError(w, http.StatusBadRequest, codeValidation, "некорректный идентификатор дерева")
		default:
			h.logInternal(r, "проверить участие для истории", err)
			httpx.WriteError(w, http.StatusInternalServerError, codeInternal, "внутренняя ошибка сервера")
		}
		return
	}
	if !authz.Can(role, authz.ActionTreeRead) {
		httpx.WriteError(w, http.StatusForbidden, codeForbidden, "недостаточно прав")
		return
	}

	if h.history == nil {
		h.logInternal(r, "журнал истории не подключён", errors.New("history == nil"))
		httpx.WriteError(w, http.StatusInternalServerError, codeInternal, "внутренняя ошибка сервера")
		return
	}
	rows, err := h.history.List(r.Context(), treeID, entityType, entityID, 0)
	if err != nil {
		h.logInternal(r, "прочитать историю", err)
		httpx.WriteError(w, http.StatusInternalServerError, codeInternal, "внутренняя ошибка сервера")
		return
	}

	body := revisionListJSON{Revisions: make([]revisionJSON, 0, len(rows))}
	for _, row := range rows {
		body.Revisions = append(body.Revisions, revisionJSON{
			ID:         row.ID,
			EntityType: row.EntityType,
			EntityID:   row.EntityID,
			Action:     row.Action,
			Before:     row.Before,
			After:      row.After,
			CreatedAt:  row.CreatedAt,
			ActorID:    row.ActorID,
		})
	}
	httpx.WriteJSON(w, http.StatusOK, body)
}

// logInternal пишет сбой истории в лог с request ID, не раскрывая детали
// клиенту.
func (h *revisionsHandler) logInternal(r *http.Request, what string, err error) {
	logger := h.logger
	if logger == nil {
		logger = slog.Default()
	}
	logger.Error("api: история изменений: "+what,
		"error", err,
		"method", r.Method,
		"path", r.URL.Path,
		"request_id", httpx.RequestIDFromContext(r.Context()),
	)
}
