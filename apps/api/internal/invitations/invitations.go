// Package invitations — приглашения в дерево LINORIAN по одноразовой ссылке.
//
// Приглашение создаёт администратор дерева (право member.invite). Клиент
// получает токен ровно один раз: в базе лежит только SHA-256 токена, поэтому
// потерянная ссылка не восстанавливается, а отозванная — не действует.
// Принятие приглашения добавляет участие через trees.Service.AddMember, так что
// лимит администраторов проверяется тем же кодом, что и при обычном добавлении
// участника.
//
// Пакет работает со схемой миграции 00005: таблица tree_invitation. Список
// приглашений и их отзыв требуют права member.invite: адреса приглашённых —
// персональные данные, и рядовым участникам дерева они не показываются.
package invitations

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/audit"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/httpx"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// InvitationTTL — срок жизни приглашения: 7 дней (спека EP-004 §3.5).
	InvitationTTL = 7 * 24 * time.Hour

	// invitationTokenBytes — длина случайного токена до кодирования: 32 байта.
	invitationTokenBytes = 32

	// maxTokenLength — верхняя граница длины токена из запроса. Настоящий
	// токен — 43 символа base64url; всё длиннее заведомо не наше и не хэшируется.
	maxTokenLength = 256

	// maxEmailLength — практический предел адреса почты (RFC 5321).
	maxEmailLength = 320

	// subjectType — тип объекта аудита для приглашений.
	subjectType = "invitation"
)

// Коды действий аудита. Строки стабильны: по ним разбирают инциденты.
const (
	actionCreate = "invitation.create"
	actionAccept = "invitation.accept"
	actionRevoke = "invitation.revoke"
)

// Ошибки доменного слоя. HTTP-слой переводит их в коды ответа.
var (
	// ErrInvitationInvalid — токен неизвестен, уже использован или отозван.
	ErrInvitationInvalid = errors.New("invitations: приглашение недействительно")
	// ErrInvitationExpired — срок приглашения истёк; строка в базе остаётся.
	ErrInvitationExpired = errors.New("invitations: срок приглашения истёк")
	// ErrNotFound — дерево, приглашение или право на него не найдены.
	ErrNotFound = errors.New("invitations: не найдено")
	// ErrForbidden — пользователь видит дерево, но приглашать не может.
	ErrForbidden = errors.New("invitations: действие запрещено")
	// ErrValidation — некорректные входные данные.
	//
	// В контракте пакета этой ошибки нет, но HTTP-слою нужно отличать
	// validation_error (пустой email недопустим только по форме, роль вне
	// набора) от invitation_invalid (негодный токен). Ошибка аддитивна и не
	// меняет поведение перечисленных в контракте ошибок.
	ErrValidation = errors.New("invitations: некорректные данные")
)

// Invitation — приглашение в дерево без токена: сам токен в базе не хранится.
type Invitation struct {
	ID         uuid.UUID
	TreeID     uuid.UUID
	Email      string
	Role       authz.Role
	CreatedAt  time.Time
	ExpiresAt  time.Time
	AcceptedAt *time.Time
}

// treeAccess — операции сервиса деревьев, нужные приглашениям: проверка роли,
// добавление участия и чтение дерева после принятия. Интерфейс позволяет
// подменять деревья в тестах HTTP-слоя и не расширяет публичный контракт.
type treeAccess interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
	AddMember(ctx context.Context, treeID, userID uuid.UUID, role authz.Role) error
	Get(ctx context.Context, userID, treeID uuid.UUID) (trees.Tree, authz.Role, error)
}

// Service — доменные операции над приглашениями.
type Service struct {
	pool  *pgxpool.Pool
	trees treeAccess
	audit *audit.Logger
}

// NewService создаёт сервис приглашений поверх пула PostgreSQL, сервиса
// деревьев и журнала аудита. audit может быть nil — тогда события не пишутся;
// trees обязателен для операций, доходящих до базы.
func NewService(pool *pgxpool.Pool, treeService *trees.Service, auditLogger *audit.Logger) *Service {
	s := &Service{pool: pool, audit: auditLogger}
	if treeService != nil {
		s.trees = treeService
	}
	return s
}

// NewInvitationToken возвращает новый токен приглашения: 32 случайных байта в
// base64url без padding (43 символа). Токен видит только клиент; в базе лежит
// его SHA-256.
func NewInvitationToken() (string, error) {
	buf := make([]byte, invitationTokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("invitations: токен приглашения: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// HashInvitationToken возвращает SHA-256 токена — ровно то, что хранится в
// tree_invitation.token_hash. Открытый токен в базу не попадает никогда.
func HashInvitationToken(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}

// Create создаёт приглашение в дерево и возвращает токен. Токен показывается
// один раз: восстановить его из базы нельзя.
//
// Актор должен иметь право member.invite (tree_admin). Посторонний получает
// ErrNotFound, участник без прав — ErrForbidden: чужие деревья неотличимы от
// несуществующих. Пустой email допустим — это приглашение по ссылке без
// привязки к адресу; владельца дерева приглашать нельзя, он уже участник.
func (s *Service) Create(ctx context.Context, actorID, treeID uuid.UUID, email string, role authz.Role) (string, Invitation, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return "", Invitation{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return "", Invitation{}, err
	}
	if err := validateRole(role); err != nil {
		return "", Invitation{}, err
	}
	email, err := validateEmail(email)
	if err != nil {
		return "", Invitation{}, err
	}
	if s.pool == nil || s.trees == nil {
		return "", Invitation{}, errors.New("invitations: сервис не настроен")
	}

	actorRole, err := s.trees.RoleOf(ctx, actorID, treeID)
	if err != nil {
		return "", Invitation{}, accessError(err)
	}
	if !authz.Can(actorRole, authz.ActionMemberInvite) {
		return "", Invitation{}, ErrForbidden
	}

	// Владелец уже состоит в дереве: приглашение ему бессмысленно и создавало
	// бы ссылку на роль, которой у него не будет. Проверка нужна только при
	// непустом адресе — приглашение по ссылке ни к кому не привязано.
	if email != "" {
		owner, err := s.ownerHasEmail(ctx, treeID, email)
		if err != nil {
			return "", Invitation{}, err
		}
		if owner {
			return "", Invitation{}, fmt.Errorf("%w: владелец дерева уже участник", ErrValidation)
		}
	}

	token, err := NewInvitationToken()
	if err != nil {
		return "", Invitation{}, err
	}

	var (
		invitation Invitation
		roleRaw    string
	)
	err = s.pool.QueryRow(ctx, `
INSERT INTO tree_invitation (tree_id, email, role, token_hash, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5, now() + make_interval(secs => $6::double precision))
RETURNING id, tree_id, email, role, created_at, expires_at, accepted_at`,
		treeID, email, role.String(), HashInvitationToken(token), actorID, InvitationTTL.Seconds()).
		Scan(&invitation.ID, &invitation.TreeID, &invitation.Email, &roleRaw,
			&invitation.CreatedAt, &invitation.ExpiresAt, &invitation.AcceptedAt)
	if err != nil {
		return "", Invitation{}, fmt.Errorf("invitations: создать приглашение: %w", err)
	}
	invitation.Role, err = parseRole(roleRaw)
	if err != nil {
		return "", Invitation{}, err
	}

	s.record(ctx, treeID, actorID, actionCreate, invitation.ID, invitation.Role)
	return token, invitation, nil
}

// List возвращает приглашения дерева, кроме отозванных. Доступно только
// администраторам дерева: адреса приглашённых — персональные данные. Для
// чужого дерева — ErrNotFound, для участника без права member.invite —
// ErrForbidden.
func (s *Service) List(ctx context.Context, actorID, treeID uuid.UUID) ([]Invitation, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	if s.pool == nil || s.trees == nil {
		return nil, errors.New("invitations: сервис не настроен")
	}

	role, err := s.trees.RoleOf(ctx, actorID, treeID)
	if err != nil {
		return nil, accessError(err)
	}
	if !authz.Can(role, authz.ActionMemberInvite) {
		return nil, ErrForbidden
	}

	rows, err := s.pool.Query(ctx, `
SELECT id, tree_id, email, role, created_at, expires_at, accepted_at
FROM tree_invitation
WHERE tree_id = $1 AND revoked_at IS NULL
ORDER BY created_at DESC, id`, treeID)
	if err != nil {
		return nil, fmt.Errorf("invitations: список приглашений: %w", err)
	}
	defer rows.Close()

	list := make([]Invitation, 0)
	for rows.Next() {
		var (
			invitation Invitation
			roleRaw    string
		)
		if err := rows.Scan(&invitation.ID, &invitation.TreeID, &invitation.Email, &roleRaw,
			&invitation.CreatedAt, &invitation.ExpiresAt, &invitation.AcceptedAt); err != nil {
			return nil, fmt.Errorf("invitations: прочитать приглашение: %w", err)
		}
		invitation.Role, err = parseRole(roleRaw)
		if err != nil {
			return nil, err
		}
		list = append(list, invitation)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("invitations: список приглашений: %w", err)
	}
	return list, nil
}

// Revoke отзывает приглашение. Требуется право member.invite в дереве
// приглашения; отозванная ссылка перестаёт приниматься. Принятое приглашение
// отозвать нельзя — ErrInvitationInvalid. Повторный отзыв уже отозванного
// приглашения не ошибка: DELETE идемпотентен.
func (s *Service) Revoke(ctx context.Context, actorID, invID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("приглашения", invID); err != nil {
		return err
	}
	if s.pool == nil || s.trees == nil {
		return errors.New("invitations: сервис не настроен")
	}

	var (
		treeID     uuid.UUID
		acceptedAt *time.Time
		revokedAt  *time.Time
	)
	err := s.pool.QueryRow(ctx, `
SELECT tree_id, accepted_at, revoked_at FROM tree_invitation WHERE id = $1`, invID).
		Scan(&treeID, &acceptedAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("invitations: найти приглашение: %w", err)
	}

	role, err := s.trees.RoleOf(ctx, actorID, treeID)
	if err != nil {
		return accessError(err)
	}
	if !authz.Can(role, authz.ActionMemberInvite) {
		return ErrForbidden
	}
	if acceptedAt != nil {
		return fmt.Errorf("%w: приглашение уже принято", ErrInvitationInvalid)
	}
	if revokedAt != nil {
		return nil
	}

	tag, err := s.pool.Exec(ctx, `
UPDATE tree_invitation
SET revoked_at = now()
WHERE id = $1 AND accepted_at IS NULL AND revoked_at IS NULL`, invID)
	if err != nil {
		return fmt.Errorf("invitations: отозвать приглашение: %w", err)
	}
	if tag.RowsAffected() == 0 {
		// Приглашение приняли или отозвали между чтением и обновлением.
		return fmt.Errorf("%w: приглашение уже использовано или отозвано", ErrInvitationInvalid)
	}

	s.record(ctx, treeID, actorID, actionRevoke, invID, "")
	return nil
}

// Accept принимает приглашение по токену и возвращает дерево. Отмечает
// accepted_at/accepted_by и добавляет участие через trees.Service.AddMember в
// одной транзакции: если AddMember вернёт trees.ErrTooManyAdmins, ошибка
// пробрасывается как есть, а приглашение остаётся непринятым.
//
// Неизвестный, использованный или отозванный токен — ErrInvitationInvalid;
// истёкший — ErrInvitationExpired. Повторное принятие отклоняется.
func (s *Service) Accept(ctx context.Context, userID uuid.UUID, token string) (trees.Tree, error) {
	if err := validateID("пользователя", userID); err != nil {
		return trees.Tree{}, err
	}
	token = strings.TrimSpace(token)
	if token == "" || len(token) > maxTokenLength {
		return trees.Tree{}, ErrInvitationInvalid
	}
	if s.pool == nil || s.trees == nil {
		return trees.Tree{}, errors.New("invitations: сервис не настроен")
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return trees.Tree{}, fmt.Errorf("invitations: начать транзакцию принятия: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var (
		invID      uuid.UUID
		treeID     uuid.UUID
		roleRaw    string
		expiresAt  time.Time
		acceptedAt *time.Time
		revokedAt  *time.Time
	)
	// FOR UPDATE сериализует одновременные принятия одного токена: второй
	// запрос дождётся коммита и увидит заполненный accepted_at.
	err = tx.QueryRow(ctx, `
SELECT id, tree_id, role, expires_at, accepted_at, revoked_at
FROM tree_invitation
WHERE token_hash = $1
FOR UPDATE`, HashInvitationToken(token)).
		Scan(&invID, &treeID, &roleRaw, &expiresAt, &acceptedAt, &revokedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return trees.Tree{}, ErrInvitationInvalid
	}
	if err != nil {
		return trees.Tree{}, fmt.Errorf("invitations: найти приглашение по токену: %w", err)
	}
	role, err := parseRole(roleRaw)
	if err != nil {
		return trees.Tree{}, err
	}
	if acceptedAt != nil || revokedAt != nil {
		return trees.Tree{}, ErrInvitationInvalid
	}
	if expired(time.Now(), expiresAt) {
		return trees.Tree{}, ErrInvitationExpired
	}

	// AddMember открывает собственную транзакцию, поэтому вызывается до
	// отметки о принятии: при ErrTooManyAdmins приглашение не меняется.
	if err := s.trees.AddMember(ctx, treeID, userID, role); err != nil {
		switch {
		case errors.Is(err, trees.ErrTooManyAdmins):
			return trees.Tree{}, err
		case errors.Is(err, trees.ErrNotFound):
			// Дерево удалили между выборкой приглашения и добавлением.
			return trees.Tree{}, ErrInvitationInvalid
		case errors.Is(err, trees.ErrValidation):
			return trees.Tree{}, fmt.Errorf("%w: %v", ErrValidation, err)
		default:
			return trees.Tree{}, fmt.Errorf("invitations: добавить участника: %w", err)
		}
	}

	tree, _, err := s.trees.Get(ctx, userID, treeID)
	if err != nil {
		if errors.Is(err, trees.ErrNotFound) {
			return trees.Tree{}, ErrInvitationInvalid
		}
		return trees.Tree{}, fmt.Errorf("invitations: прочитать дерево: %w", err)
	}

	tag, err := tx.Exec(ctx, `
UPDATE tree_invitation
SET accepted_at = now(), accepted_by = $2
WHERE id = $1 AND accepted_at IS NULL AND revoked_at IS NULL`, invID, userID)
	if err != nil {
		return trees.Tree{}, fmt.Errorf("invitations: отметить принятие: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return trees.Tree{}, ErrInvitationInvalid
	}
	if err := tx.Commit(ctx); err != nil {
		return trees.Tree{}, fmt.Errorf("invitations: зафиксировать принятие: %w", err)
	}

	s.record(ctx, treeID, userID, actionAccept, invID, role)
	return tree, nil
}

// ownerHasEmail сообщает, принадлежит ли адрес владельцу дерева. Сервис
// идентичности пока не умеет искать пользователя по email, поэтому проверка —
// один read-only запрос в границах той же базы: без него приглашение владельцу
// создавало бы ссылку на роль, которую он и так имеет.
func (s *Service) ownerHasEmail(ctx context.Context, treeID uuid.UUID, email string) (bool, error) {
	var owner bool
	err := s.pool.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1
    FROM tree t
    JOIN app_user u ON lower(u.email) = lower($2)
    WHERE t.id = $1 AND t.owner_user_id = u.id
)`, treeID, email).Scan(&owner)
	if err != nil {
		return false, fmt.Errorf("invitations: проверить владельца: %w", err)
	}
	return owner, nil
}

// record пишет событие аудита. Аудит — след операции, а не её часть: сбой
// записи журнала логируется и не отменяет уже выполненное действие. В metadata
// попадает только роль — email и токен в журнал не передаются.
func (s *Service) record(ctx context.Context, treeID, actorID uuid.UUID, action string, invID uuid.UUID, role authz.Role) {
	if s.audit == nil {
		return
	}
	var metadata map[string]any
	if role != "" {
		metadata = audit.SafeMetadata(map[string]string{"role": role.String()})
	}
	err := s.audit.Record(ctx, audit.Event{
		TreeID:      &treeID,
		ActorID:     &actorID,
		Action:      action,
		SubjectType: subjectType,
		SubjectID:   invID.String(),
		Result:      "ok",
		Metadata:    metadata,
	})
	if err != nil {
		slog.Default().Error("invitations: не удалось записать аудит",
			"action", action,
			"error", err,
			"request_id", httpx.RequestIDFromContext(ctx),
		)
	}
}

// accessError переводит ошибку сервиса деревьев в ошибку приглашений: чужое
// дерево неотличимо от несуществующего.
func accessError(err error) error {
	if errors.Is(err, trees.ErrNotFound) {
		return fmt.Errorf("%w: дерево недоступно", ErrNotFound)
	}
	if errors.Is(err, trees.ErrValidation) {
		return fmt.Errorf("%w: %v", ErrValidation, err)
	}
	return fmt.Errorf("invitations: доступ к дереву: %w", err)
}

// parseRole разбирает роль из строки базы. Неизвестная роль — порча данных,
// а не ошибка клиента.
func parseRole(raw string) (authz.Role, error) {
	role, ok := authz.ParseRole(raw)
	if !ok {
		return "", fmt.Errorf("invitations: неизвестная роль %q в базе", raw)
	}
	return role, nil
}

// expired сообщает, что срок приглашения истёк к моменту now.
func expired(now, expiresAt time.Time) bool {
	return !now.Before(expiresAt)
}

// validateEmail обрезает пробелы и проверяет форму адреса. Пустой адрес
// допустим: это приглашение по ссылке без привязки к почте.
func validateEmail(email string) (string, error) {
	email = strings.TrimSpace(email)
	if email == "" {
		return "", nil
	}
	if len(email) > maxEmailLength {
		return "", fmt.Errorf("%w: email длиннее %d символов", ErrValidation, maxEmailLength)
	}
	if strings.ContainsAny(email, " \t\r\n") {
		return "", fmt.Errorf("%w: email не должен содержать пробелов", ErrValidation)
	}
	at := strings.IndexByte(email, '@')
	if at <= 0 || at != strings.LastIndexByte(email, '@') {
		return "", fmt.Errorf("%w: email должен содержать один символ @", ErrValidation)
	}
	domain := email[at+1:]
	if !strings.Contains(domain, ".") ||
		strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") ||
		strings.Contains(domain, "..") {
		return "", fmt.Errorf("%w: некорректный домен email", ErrValidation)
	}
	return email, nil
}

// validateRole проверяет, что роль входит в известный набор.
func validateRole(role authz.Role) error {
	if !role.Valid() {
		return fmt.Errorf("%w: неизвестная роль %q", ErrValidation, role)
	}
	return nil
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}
