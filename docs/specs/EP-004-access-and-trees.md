# EP-004 — Личность, деревья и доступ (M1)

Статус: в работе · Автор: lead · Дата: 2026-12-08 · Связанные требования: FR-001…FR-004, NFR-004, NFR-009 (SRS v0.3)

## 1. Цель и границы

Дать платформе учётные записи, сессии, деревья, участие с ролями, приглашения и аудит доступа — так, чтобы каждое чтение и изменение в границах дерева проверялось на сервере, а чужие деревья были неотличимы от несуществующих.

**Вне границ:** MFA/TOTP (отдельная задача), OAuth и внешние провайдеры, веб-интерфейс, персоны и родственные связи (M2), квоты на файлы, восстановление пароля по почте, rate limiting, платформенная админ-панель.

## 2. Решения опроса

Решения владельца от 2026-12-08 (см. [SPEC.md §9](../../SPEC.md), [доску](../../BOARD.md)):

- `TREE_ADMIN` — владелец дерева плюс администраторы, всего **не больше 3** на дерево; Editor правит данные, но не удаляет персон и не утверждает merge; Researcher создаёт гипотезы и предложения; Viewer читает и предлагает материалы на модерацию.
- Платформенный администратор не получает обычного доступа к содержимому деревьев; аварийный доступ — отдельным механизмом с причиной и аудитом (в этой задаче не реализуется).
- Пользователь может состоять в нескольких деревьях с разными ролями.
- Публикация — только умерших с явным одобрением; в этой задаче не затрагивается.

## 3. Модель и контракты

### 3.1 База (миграции `00004`, `00005`)

- `session`: `id uuid pk`, `user_id uuid fk app_user on delete cascade`, `token_hash bytea not null unique`, `created_at`, `expires_at`, `revoked_at timestamptz null`, `user_agent text not null default ''`, `ip_hash text not null default ''`. Индексы: по `token_hash`, по `user_id`, по `expires_at`.
- `tree_invitation`: `id uuid pk`, `tree_id uuid fk tree on delete cascade`, `email text not null default ''`, `role text not null`, `token_hash bytea not null unique`, `created_by uuid fk app_user`, `created_at`, `expires_at`, `accepted_at null`, `accepted_by uuid null`, `revoked_at null`. Индексы: `token_hash`, `(tree_id, created_at)`.
- `security_audit_event`: `id bigserial pk`, `tree_id uuid null`, `actor_user_id uuid null`, `action text not null`, `subject_type text not null default ''`, `subject_id text not null default ''`, `result text not null default 'ok'`, `metadata jsonb not null default '{}'`, `created_at`. Индекс `(tree_id, created_at desc)`.
- `tree_member.role` — CHECK `('tree_admin', 'editor', 'researcher', 'viewer')`; существующие `owner` и `admin` переводятся в `tree_admin`, `viewer` остаётся. Владелец по-прежнему в `tree.owner_user_id`; удалить владельца из участников нельзя.

### 3.2 Пакет `internal/platform/authz`

```go
type Role string
const (
    RoleTreeAdmin  Role = "tree_admin"
    RoleEditor     Role = "editor"
    RoleResearcher Role = "researcher"
    RoleViewer     Role = "viewer"
)
type Action string
const (
    ActionTreeRead, ActionTreeUpdate, ActionTreeDelete Action = "tree.read", "tree.update", "tree.delete"
    ActionMemberList, ActionMemberInvite, ActionMemberRoleChange, ActionMemberRemove Action = "member.list", "member.invite", "member.role_change", "member.remove"
)
func ParseRole(s string) (Role, bool)
func Can(role Role, action Action) bool
```

Матрица: `tree_admin` — все действия; `editor`, `researcher`, `viewer` — `tree.read` и `member.list`. Действия с персонами появятся в M2.

### 3.3 Пакет `internal/identity`

```go
type User struct { ID uuid.UUID; Email, DisplayName string; IsPlatformAdmin bool; CreatedAt time.Time }
func NewService(pool *pgxpool.Pool) *Service
func (s *Service) Register(ctx, email, password, displayName string) (User, error) // ErrEmailTaken, ErrValidation
func (s *Service) Authenticate(ctx, email, password string) (User, error)          // ErrInvalidCredentials
func (s *Service) CreateSession(ctx, userID uuid.UUID) (token string, expires time.Time, err error)
func (s *Service) UserByToken(ctx, token string) (User, error)                     // ErrUnauthorized
func (s *Service) RevokeSession(ctx, token string) error
```

- Пароль: argon2id (`golang.org/x/crypto/argon2`), соль 16 байт, параметры 64 МБ / 3 итерации / 2 потока; формат хранения `argon2id$v=19$m=65536,t=3,p=2$<salt>$<hash>`.
- Токен сессии: 32 случайных байта base64url; в БД — SHA-256. Срок 30 дней.
- Cookie: имя `linorian_session`, `HttpOnly`, `SameSite=Lax`, `Path=/`, `Secure` при `APP_ENV=prod`.
- Ошибки входа не различают «нет пользователя» и «неверный пароль».

### 3.4 Пакет `internal/trees`

```go
type Tree struct { ID uuid.UUID; Name string; OwnerUserID uuid.UUID; Visibility string }
type Member struct { TreeID, UserID uuid.UUID; Role authz.Role }
func NewService(pool *pgxpool.Pool) *Service
func (s *Service) Create(ctx, userID uuid.UUID, name string) (Tree, error)
func (s *Service) ListForUser(ctx, userID uuid.UUID) ([]Tree, error)
func (s *Service) Get(ctx, userID, treeID uuid.UUID) (Tree, authz.Role, error) // ErrNotFound для чужого дерева
func (s *Service) Rename(ctx, userID, treeID uuid.UUID, name string) (Tree, error)
func (s *Service) Delete(ctx, userID, treeID uuid.UUID) error                  // только владелец
func (s *Service) Members(ctx, userID, treeID uuid.UUID) ([]Member, error)
func (s *Service) SetRole(ctx, actorID, treeID, targetID uuid.UUID, role authz.Role) error
func (s *Service) RemoveMember(ctx, actorID, treeID, targetID uuid.UUID) error // владельца нельзя
func (s *Service) AddMember(ctx, treeID, userID uuid.UUID, role authz.Role) error // для приглашений
func (s *Service) RoleOf(ctx, userID, treeID uuid.UUID) (authz.Role, error)     // ErrNotFound
```

- Максимум 3 `tree_admin` на дерево (учитывая владельца): `ErrTooManyAdmins`.
- Чужое дерево — `ErrNotFound`, не `ErrForbidden` (не раскрываем существование).
- Все выборки — с `tree_id` в условии.

### 3.5 Пакет `internal/invitations`

```go
type Invitation struct { ID, TreeID uuid.UUID; Email string; Role authz.Role; CreatedAt, ExpiresAt time.Time; AcceptedAt *time.Time }
func NewService(pool *pgxpool.Pool, treeService *trees.Service) *Service
func (s *Service) Create(ctx, actorID, treeID uuid.UUID, email string, role authz.Role) (token string, inv Invitation, err error)
func (s *Service) List(ctx, actorID, treeID uuid.UUID) ([]Invitation, error)
func (s *Service) Revoke(ctx, actorID, invID uuid.UUID) error
func (s *Service) Accept(ctx, userID uuid.UUID, token string) (trees.Tree, error) // ErrInvitationInvalid, ErrInvitationExpired
```

- Токен — 32 случайных байта base64url, в БД SHA-256; одноразовый, срок 7 дней.
- `Accept` добавляет участие через `trees.Service.AddMember`, проверяет лимит админов.

### 3.6 Аудит `internal/platform/audit`

```go
type Event struct { TreeID *uuid.UUID; ActorID *uuid.UUID; Action, SubjectType, SubjectID, Result string; Metadata map[string]any }
func New(pool *pgxpool.Pool) *Logger
func (l *Logger) Record(ctx context.Context, e Event) error
```

Пишутся: `tree.create`, `tree.rename`, `tree.delete`, `member.add`, `member.role_change`, `member.remove`, `invitation.create`, `invitation.accept`, `invitation.revoke`, `auth.login`, `auth.login_failed`, `auth.logout`.

## 4. Шаги

1. Миграции `00004_identity.sql` (session) и `00005_tree_access.sql` (invitations, audit, роли).
2. `internal/platform/authz` — роли, действия, матрица, тесты таблицами.
3. `internal/identity` — argon2id, сессии, сервис, тесты.
4. `internal/trees` — деревья, участники, роли, лимит админов, тесты.
5. `internal/invitations` + `internal/platform/audit` — приглашения, аудит, тесты.
6. Сборка: `internal/api` (роутер), `cmd/api/main.go`, OpenAPI, документация.

## 5. Критерии готовности

- [ ] Миграции применяются и откатываются на чистой базе; существующие `owner`/`admin` переводятся в `tree_admin`.
- [ ] Регистрация, вход, выход, `GET /api/v1/users/me`; неверный пароль — 401 без раскрытия причины; повторный email — 409.
- [ ] Сессия: cookie `linorian_session`, срок 30 дней, отзыв работает, истёкшая сессия — 401.
- [ ] Создание дерева делает создателя `tree_admin`; список деревьев — только свои; чужое дерево — 404.
- [ ] Приглашение: одноразовый токен, срок 7 дней, принятие добавляет участие, повторное принятие — отказ, отзыв работает.
- [ ] Матрица ролей проверена тестами: viewer/editor/researcher не могут менять состав и параметры дерева, `tree_admin` может; лимит 3 админа.
- [ ] Аудит: все перечисленные действия попадают в `security_audit_event`.
- [ ] Гейт зелёный; `go vet`, `go test ./...` проходят.

## 6. Чего не трогаем

- Персоны, семьи, события, факты, медиа — M2.
- Публикация, согласия, приватность персон — отдельные задачи.
- Веб-интерфейс — после M1-API.
- `SPEC.md`, SRS и ADR по существу; отступление — новым ADR.

## 7. Владение файлами

| Часть | Ветка | Worktree | Файлы |
|---|---|---|---|
| migrations | `ep/004/migrations` | `wt\004-migrations` | `infrastructure/migrations/00004_identity.sql`, `00005_tree_access.sql` |
| identity | `ep/004/identity` | `wt\004-identity` | `apps/api/internal/identity/**`, `go.mod`, `go.sum` |
| trees | `ep/004/trees` | `wt\004-trees` | `apps/api/internal/trees/**`, `apps/api/internal/platform/authz/**` |
| audit | `ep/004/audit` | `wt\004-audit` | `apps/api/internal/platform/audit/**` (готово, влито) |
| invitations | `ep/004/invitations` | `wt\004-invitations` | `apps/api/internal/invitations/**` |
| wiring | `ep/004/wiring` | `wt\004-wiring` | `apps/api/internal/api/**`, `apps/api/cmd/api/main.go`, хук аудита в `apps/api/internal/trees/trees.go` |
| docs | `ep/004/docs` | `wt\004-docs` | `docs/api/openapi.yaml`, `docs/api/api-design.md`, `README.md`, `BOARD.md` |

Первая волна: `migrations`, `identity`, `trees`, `audit` (влиты). Вторая волна: `invitations` и `wiring` параллельно, `docs` — после wiring. Аудит: `trees.Service` получает необязательный логгер аудита (`SetAudit`), чтобы писать `tree.create`, `member.*` в `security_audit_event`; без логгера сервис работает как раньше.

## 8. Журнал

| Дата | Что | Кто |
|---|---|---|
| 2026-12-08 | создана, запущены первые части | lead |
