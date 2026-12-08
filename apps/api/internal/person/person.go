// Package person — персоны LINORIAN и их имена.
//
// Персона хранит только доменные признаки (пол, статус живого, видимость,
// заметки и ссылки на даты), а имя живёт отдельными записями person_name:
// основное, девичья фамилия, вариант написания и т. п. Поиск идёт по
// нормализованному full_text, поэтому в персоне нет единой строки ФИО.
//
// Каждая операция проверяет роль пользователя в дереве через RoleLookup и
// матрицу authz: чтение — всем участникам, изменения — tree_admin и editor.
// Чужое дерево неотличимо от несуществующего (ErrNotFound). Изменения персоны
// и имён пишутся в общий журнал revision в той же транзакции; если журнал не
// подключён, операция просто не оставляет следа в истории.
package person

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Типы сущностей в журнале изменений.
const (
	EntityTypePerson     = "person"
	EntityTypePersonName = "person_name"
)

// Границы страницы списка персон. Лимит больше максимума подрезается, а не
// отклоняется: клиент не должен ломаться из-за слишком большого запроса.
const (
	defaultListLimit = 50
	maxListLimit     = 200
)

// Ошибки доменного слоя. HTTP-слой переводит их в коды API, не раскрывая
// существование чужих деревьев и персон.
var (
	// ErrNotFound — персона, имя или дерево не найдены либо недоступны.
	ErrNotFound = errors.New("person: не найдено")
	// ErrForbidden — пользователь видит дерево, но действие ему не разрешено.
	ErrForbidden = errors.New("person: действие запрещено")
	// ErrValidation — некорректные входные данные.
	ErrValidation = errors.New("person: некорректные данные")
	// ErrConflict — персона изменена другим пользователем: version не совпала.
	ErrConflict = errors.New("person: конфликт версии")
)

// Person — персона в дереве. BirthDateID и DeathDateID ссылаются на
// date_expression; сам модуль дат живёт отдельно, поэтому здесь только ссылки.
type Person struct {
	ID           uuid.UUID  `json:"id"`
	TreeID       uuid.UUID  `json:"treeId"`
	Sex          string     `json:"sex"`
	LivingStatus string     `json:"livingStatus"`
	Visibility   string     `json:"visibility"`
	BirthDateID  *uuid.UUID `json:"birthDateId"`
	DeathDateID  *uuid.UUID `json:"deathDateId"`
	Notes        string     `json:"notes"`
	Version      int64      `json:"version"`
	CreatedAt    time.Time  `json:"createdAt"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

// Name — вариант имени персоны. FullText заполняется приложением:
// нижний регистр и нормализованные пробелы, ё приводится к е.
type Name struct {
	ID         uuid.UUID `json:"id"`
	TreeID     uuid.UUID `json:"treeId"`
	PersonID   uuid.UUID `json:"personId"`
	Kind       string    `json:"kind"`
	Given      string    `json:"given"`
	Surname    string    `json:"surname"`
	Patronymic string    `json:"patronymic"`
	Language   string    `json:"language"`
	Script     string    `json:"script"`
	Preferred  bool      `json:"preferred"`
	FullText   string    `json:"fullText"`
}

// NameInput — данные имени при создании и изменении. Пустой Kind получает
// значение по умолчанию: birth для первого имени персоны, other для остальных.
type NameInput struct {
	Kind       string
	Given      string
	Surname    string
	Patronymic string
	Language   string
	Script     string
	Preferred  bool
}

// CreateInput — создание персоны сразу с первым именем.
type CreateInput struct {
	Name         NameInput
	Sex          string
	LivingStatus string
	Visibility   string
	Notes        string
}

// UpdatePatch — частичное изменение персоны. nil означает «поле не менять».
// Version, если задана, включает оптимистичную проверку: несовпадение с
// текущей версией даёт ErrConflict и не меняет данные.
type UpdatePatch struct {
	Sex          *string
	LivingStatus *string
	Visibility   *string
	Notes        *string
	Version      *int64
}

// RoleLookup — проверка роли пользователя в дереве. В бою сюда передаётся
// trees.Service; интерфейс позволяет тестировать сервис без таблиц деревьев.
type RoleLookup interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// Service — доменные операции над персонами и именами.
type Service struct {
	pool    *pgxpool.Pool
	roles   RoleLookup
	history revision.Recorder
}

// NewService собирает сервис поверх пула PostgreSQL. roles обязателен;
// history может быть nil — тогда журнал изменений не ведётся.
func NewService(pool *pgxpool.Pool, roles RoleLookup, history revision.Recorder) *Service {
	return &Service{pool: pool, roles: roles, history: history}
}

// Create создаёт персону и её первое имя в одной транзакции. Первое имя
// всегда становится предпочтительным, даже если в запросе Preferred=false.
func (s *Service) Create(ctx context.Context, actorID, treeID uuid.UUID, in CreateInput) (Person, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Person{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Person{}, err
	}

	nameInput, err := normalizeNameInput(in.Name, "birth")
	if err != nil {
		return Person{}, err
	}
	sex, err := defaultSex(in.Sex)
	if err != nil {
		return Person{}, err
	}
	livingStatus, err := defaultLivingStatus(in.LivingStatus)
	if err != nil {
		return Person{}, err
	}
	visibility, err := defaultVisibility(in.Visibility)
	if err != nil {
		return Person{}, err
	}
	notes := strings.TrimSpace(in.Notes)

	if err := s.authorize(ctx, actorID, treeID, authz.ActionPersonCreate); err != nil {
		return Person{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Person{}, fmt.Errorf("person: начать транзакцию создания: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	p, err := scanPerson(tx.QueryRow(ctx, `
INSERT INTO person (tree_id, sex, living_status, visibility, notes)
VALUES ($1, $2, $3, $4, $5)
RETURNING `+personColumns, treeID, sex, livingStatus, visibility, notes))
	if err != nil {
		return Person{}, fmt.Errorf("person: создать персону: %w", err)
	}

	name, err := insertName(ctx, tx, p.TreeID, p.ID, nameInput, true)
	if err != nil {
		return Person{}, err
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     p.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePerson,
		EntityID:   p.ID,
		Action:     revision.ActionCreate,
		After:      p,
	}); err != nil {
		return Person{}, err
	}
	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     p.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePersonName,
		EntityID:   name.ID,
		Action:     revision.ActionCreate,
		After:      name,
	}); err != nil {
		return Person{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Person{}, fmt.Errorf("person: зафиксировать создание персоны: %w", err)
	}
	return p, nil
}

// Get возвращает персону. Для чужого дерева и удалённой персоны — ErrNotFound.
func (s *Service) Get(ctx context.Context, userID, personID uuid.UUID) (Person, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Person{}, err
	}
	if err := validateID("персоны", personID); err != nil {
		return Person{}, err
	}

	p, err := personByID(ctx, s.pool, personID)
	if err != nil {
		return Person{}, err
	}
	if err := s.authorize(ctx, userID, p.TreeID, authz.ActionPersonRead); err != nil {
		return Person{}, err
	}
	return p, nil
}

// List возвращает персоны дерева без имён, свежие первыми. limit <= 0 означает
// значение по умолчанию, limit > maxListLimit подрезается.
func (s *Service) List(ctx context.Context, userID, treeID uuid.UUID, limit, offset int) ([]Person, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	if offset < 0 {
		return nil, fmt.Errorf("%w: offset не может быть отрицательным", ErrValidation)
	}
	limit = normalizeLimit(limit)
	if err := s.authorize(ctx, userID, treeID, authz.ActionPersonRead); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
SELECT `+personColumns+`
FROM person
WHERE tree_id = $1 AND deleted_at IS NULL
ORDER BY created_at DESC, id DESC
LIMIT $2 OFFSET $3`, treeID, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("person: список персон: %w", err)
	}
	defer rows.Close()

	persons := make([]Person, 0)
	for rows.Next() {
		p, err := scanPerson(rows)
		if err != nil {
			return nil, fmt.Errorf("person: прочитать персону: %w", err)
		}
		persons = append(persons, p)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("person: список персон: %w", err)
	}
	return persons, nil
}

// Count возвращает число живых персон в дереве. Нужен HTTP-слою для total:
// List отдаёт только страницу, а формат ответа требует общий размер выборки.
func (s *Service) Count(ctx context.Context, userID, treeID uuid.UUID) (int, error) {
	if err := validateID("пользователя", userID); err != nil {
		return 0, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return 0, err
	}
	if err := s.authorize(ctx, userID, treeID, authz.ActionPersonRead); err != nil {
		return 0, err
	}

	var total int
	err := s.pool.QueryRow(ctx, `
SELECT count(*) FROM person WHERE tree_id = $1 AND deleted_at IS NULL`, treeID).Scan(&total)
	if err != nil {
		return 0, fmt.Errorf("person: посчитать персон: %w", err)
	}
	return total, nil
}

// Update меняет поля персоны и увеличивает version. Пустой патч отклоняется.
// Если задан Version и он не совпал с текущим, возвращается ErrConflict.
func (s *Service) Update(ctx context.Context, actorID, personID uuid.UUID, patch UpdatePatch) (Person, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Person{}, err
	}
	if err := validateID("персоны", personID); err != nil {
		return Person{}, err
	}
	values, err := normalizeUpdatePatch(patch)
	if err != nil {
		return Person{}, err
	}

	existing, err := personByID(ctx, s.pool, personID)
	if err != nil {
		return Person{}, err
	}
	if err := s.authorize(ctx, actorID, existing.TreeID, authz.ActionPersonUpdate); err != nil {
		return Person{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Person{}, fmt.Errorf("person: начать транзакцию изменения: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := personByIDForUpdate(ctx, tx, personID)
	if err != nil {
		return Person{}, err
	}
	if patch.Version != nil && *patch.Version != current.Version {
		return Person{}, ErrConflict
	}

	updated := current
	if values.sex != nil {
		updated.Sex = *values.sex
	}
	if values.livingStatus != nil {
		updated.LivingStatus = *values.livingStatus
	}
	if values.visibility != nil {
		updated.Visibility = *values.visibility
	}
	if values.notes != nil {
		updated.Notes = *values.notes
	}

	updated, err = scanPerson(tx.QueryRow(ctx, `
UPDATE person
SET sex = $2, living_status = $3, visibility = $4, notes = $5,
    version = version + 1, updated_at = now()
WHERE id = $1
RETURNING `+personColumns, personID, updated.Sex, updated.LivingStatus, updated.Visibility, updated.Notes))
	if err != nil {
		return Person{}, fmt.Errorf("person: изменить персону: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     updated.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePerson,
		EntityID:   updated.ID,
		Action:     revision.ActionUpdate,
		Before:     current,
		After:      updated,
	}); err != nil {
		return Person{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Person{}, fmt.Errorf("person: зафиксировать изменение персоны: %w", err)
	}
	return updated, nil
}

// Delete мягко удаляет персону: строка остаётся, deleted_at заполняется, из API
// персона исчезает. Имена физически остаются, но доступны только через саму
// персону, поэтому после удаления не читаются.
func (s *Service) Delete(ctx context.Context, actorID, personID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("персоны", personID); err != nil {
		return err
	}

	existing, err := personByID(ctx, s.pool, personID)
	if err != nil {
		return err
	}
	if err := s.authorize(ctx, actorID, existing.TreeID, authz.ActionPersonDelete); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("person: начать транзакцию удаления: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	current, err := personByIDForUpdate(ctx, tx, personID)
	if err != nil {
		return err
	}
	if _, err := scanPerson(tx.QueryRow(ctx, `
UPDATE person
SET deleted_at = now(), updated_at = now(), version = version + 1
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+personColumns, personID)); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		return fmt.Errorf("person: удалить персону: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePerson,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     current,
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("person: зафиксировать удаление персоны: %w", err)
	}
	return nil
}

// AddName добавляет персоне ещё одно имя. Это изменение персоны, поэтому
// требуется person.update. Предпочтительное имя у персоны всегда одно: новое
// с Preferred=true снимает признак с остальных.
func (s *Service) AddName(ctx context.Context, actorID, personID uuid.UUID, in NameInput) (Name, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Name{}, err
	}
	if err := validateID("персоны", personID); err != nil {
		return Name{}, err
	}
	input, err := normalizeNameInput(in, "other")
	if err != nil {
		return Name{}, err
	}

	existing, err := personByID(ctx, s.pool, personID)
	if err != nil {
		return Name{}, err
	}
	if err := s.authorize(ctx, actorID, existing.TreeID, authz.ActionPersonUpdate); err != nil {
		return Name{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Name{}, fmt.Errorf("person: начать транзакцию добавления имени: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	p, err := personByIDForUpdate(ctx, tx, personID)
	if err != nil {
		return Name{}, err
	}
	if input.Preferred {
		if err := demotePreferred(ctx, tx, p.ID); err != nil {
			return Name{}, err
		}
	}

	name, err := insertName(ctx, tx, p.TreeID, p.ID, input, input.Preferred)
	if err != nil {
		return Name{}, err
	}
	if err := ensurePreferred(ctx, tx, p.ID); err != nil {
		return Name{}, err
	}
	// ensurePreferred могла назначить предпочтительным само добавленное имя;
	// перечитываем строку, чтобы ответ совпадал с базой.
	name, err = nameByIDForUpdate(ctx, tx, name.ID)
	if err != nil {
		return Name{}, err
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     p.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePersonName,
		EntityID:   name.ID,
		Action:     revision.ActionCreate,
		After:      name,
	}); err != nil {
		return Name{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Name{}, fmt.Errorf("person: зафиксировать добавление имени: %w", err)
	}
	return name, nil
}

// Names возвращает все имена персоны, предпочтительное — первым.
func (s *Service) Names(ctx context.Context, userID, personID uuid.UUID) ([]Name, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("персоны", personID); err != nil {
		return nil, err
	}

	p, err := personByID(ctx, s.pool, personID)
	if err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, userID, p.TreeID, authz.ActionPersonRead); err != nil {
		return nil, err
	}

	return namesByPerson(ctx, s.pool, personID)
}

// UpdateName заменяет данные имени. Пустой Kind сохраняет текущий тип, чтобы
// клиенту не нужно было присылать его при правке написания. Требуется
// person.update; признак предпочтительного имени остаётся единственным.
func (s *Service) UpdateName(ctx context.Context, actorID, nameID uuid.UUID, in NameInput) (Name, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Name{}, err
	}
	if err := validateID("имени", nameID); err != nil {
		return Name{}, err
	}

	existing, err := nameByID(ctx, s.pool, nameID)
	if err != nil {
		return Name{}, err
	}
	if err := s.authorize(ctx, actorID, existing.TreeID, authz.ActionPersonUpdate); err != nil {
		return Name{}, err
	}

	defaultKind := existing.Kind
	if defaultKind == "" {
		defaultKind = "other"
	}
	input, err := normalizeNameInput(in, defaultKind)
	if err != nil {
		return Name{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Name{}, fmt.Errorf("person: начать транзакцию изменения имени: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := personByIDForUpdate(ctx, tx, existing.PersonID); err != nil {
		return Name{}, err
	}
	current, err := nameByIDForUpdate(ctx, tx, nameID)
	if err != nil {
		return Name{}, err
	}
	if input.Preferred {
		if err := demotePreferred(ctx, tx, current.PersonID); err != nil {
			return Name{}, err
		}
	}

	updated, err := scanName(tx.QueryRow(ctx, `
UPDATE person_name
SET kind = $2, given = $3, surname = $4, patronymic = $5,
    language = $6, script = $7, is_preferred = $8, full_text = $9,
    updated_at = now()
WHERE id = $1
RETURNING `+nameColumns, nameID, input.Kind, input.Given, input.Surname,
		input.Patronymic, input.Language, input.Script, input.Preferred,
		nameFullText(input)))
	if err != nil {
		return Name{}, fmt.Errorf("person: изменить имя: %w", err)
	}
	if err := ensurePreferred(ctx, tx, current.PersonID); err != nil {
		return Name{}, err
	}
	// ensurePreferred могла изменить признак предпочтительного имени, поэтому
	// перечитываем строку: ответ и запись истории должны отражать базу.
	updated, err = nameByIDForUpdate(ctx, tx, updated.ID)
	if err != nil {
		return Name{}, err
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePersonName,
		EntityID:   updated.ID,
		Action:     revision.ActionUpdate,
		Before:     current,
		After:      updated,
	}); err != nil {
		return Name{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Name{}, fmt.Errorf("person: зафиксировать изменение имени: %w", err)
	}
	return updated, nil
}

// DeleteName удаляет вариант имени. Если удалено предпочтительное имя, главным
// становится самое старое из оставшихся. Требуется person.update.
func (s *Service) DeleteName(ctx context.Context, actorID, nameID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("имени", nameID); err != nil {
		return err
	}

	existing, err := nameByID(ctx, s.pool, nameID)
	if err != nil {
		return err
	}
	if err := s.authorize(ctx, actorID, existing.TreeID, authz.ActionPersonUpdate); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("person: начать транзакцию удаления имени: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if _, err := personByIDForUpdate(ctx, tx, existing.PersonID); err != nil {
		return err
	}
	current, err := nameByIDForUpdate(ctx, tx, nameID)
	if err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `DELETE FROM person_name WHERE id = $1`, nameID)
	if err != nil {
		return fmt.Errorf("person: удалить имя: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	if err := ensurePreferred(ctx, tx, current.PersonID); err != nil {
		return err
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     current.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePersonName,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     current,
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("person: зафиксировать удаление имени: %w", err)
	}
	return nil
}

// authorize проверяет роль пользователя в дереве и действие матрицы authz.
// Любая ошибка RoleLookup трактуется как недоступное дерево: так чужое дерево
// неотличимо от несуществующего.
func (s *Service) authorize(ctx context.Context, userID, treeID uuid.UUID, action authz.Action) error {
	if s.roles == nil {
		return errors.New("person: RoleLookup не подключён")
	}
	role, err := s.roles.RoleOf(ctx, userID, treeID)
	if err != nil {
		return ErrNotFound
	}
	if !authz.Can(role, action) {
		return ErrForbidden
	}
	return nil
}

// record пишет строку истории, если журнал подключён. Ошибка записи отменяет
// транзакцию: история — часть изменения, а не отдельный побочный эффект.
func (s *Service) record(ctx context.Context, tx pgx.Tx, entry revision.Entry) error {
	if s.history == nil {
		return nil
	}
	if err := s.history.Record(ctx, tx, entry); err != nil {
		return fmt.Errorf("person: записать историю: %w", err)
	}
	return nil
}

// rowQuerier — общий интерфейс пула и транзакции для чтения строк.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// rowScanner — общий интерфейс pgx.Row и pgx.Rows для разбора строк.
type rowScanner interface {
	Scan(dest ...any) error
}

const personColumns = `id, tree_id, sex, living_status, visibility,
       birth_date_id, death_date_id, notes, version, created_at, updated_at`

const nameColumns = `id, tree_id, person_id, kind,
       coalesce(given, '') AS given,
       coalesce(surname, '') AS surname,
       coalesce(patronymic, '') AS patronymic,
       coalesce(language, '') AS language,
       coalesce(script, '') AS script,
       is_preferred, coalesce(full_text, '') AS full_text`

func scanPerson(row rowScanner) (Person, error) {
	var p Person
	err := row.Scan(&p.ID, &p.TreeID, &p.Sex, &p.LivingStatus, &p.Visibility,
		&p.BirthDateID, &p.DeathDateID, &p.Notes, &p.Version, &p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return Person{}, err
	}
	return p, nil
}

func scanName(row rowScanner) (Name, error) {
	var n Name
	err := row.Scan(&n.ID, &n.TreeID, &n.PersonID, &n.Kind, &n.Given, &n.Surname,
		&n.Patronymic, &n.Language, &n.Script, &n.Preferred, &n.FullText)
	if err != nil {
		return Name{}, err
	}
	return n, nil
}

// personByID читает живую персону; удалённая и несуществующая неотличимы.
func personByID(ctx context.Context, q rowQuerier, id uuid.UUID) (Person, error) {
	p, err := scanPerson(q.QueryRow(ctx, `
SELECT `+personColumns+` FROM person WHERE id = $1 AND deleted_at IS NULL`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Person{}, ErrNotFound
	}
	if err != nil {
		return Person{}, fmt.Errorf("person: прочитать персону: %w", err)
	}
	return p, nil
}

// personByIDForUpdate блокирует строку персоны до конца транзакции: это
// сериализует изменения полей, version и признака предпочтительного имени.
func personByIDForUpdate(ctx context.Context, q rowQuerier, id uuid.UUID) (Person, error) {
	p, err := scanPerson(q.QueryRow(ctx, `
SELECT `+personColumns+` FROM person WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Person{}, ErrNotFound
	}
	if err != nil {
		return Person{}, fmt.Errorf("person: заблокировать персону: %w", err)
	}
	return p, nil
}

// nameByID читает имя и проверяет, что его персона жива.
func nameByID(ctx context.Context, q rowQuerier, id uuid.UUID) (Name, error) {
	n, err := scanName(q.QueryRow(ctx, `
SELECT `+nameColumns+` FROM person_name WHERE id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Name{}, ErrNotFound
	}
	if err != nil {
		return Name{}, fmt.Errorf("person: прочитать имя: %w", err)
	}
	if _, err := personByID(ctx, q, n.PersonID); err != nil {
		return Name{}, err
	}
	return n, nil
}

// nameByIDForUpdate блокирует имя в транзакции; персону вызывающий блокирует
// заранее, поэтому имя удалённой персоны сюда уже не попадёт.
func nameByIDForUpdate(ctx context.Context, q rowQuerier, id uuid.UUID) (Name, error) {
	n, err := scanName(q.QueryRow(ctx, `
SELECT `+nameColumns+` FROM person_name WHERE id = $1 FOR UPDATE`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return Name{}, ErrNotFound
	}
	if err != nil {
		return Name{}, fmt.Errorf("person: заблокировать имя: %w", err)
	}
	return n, nil
}

// namesByPerson читает имена персоны: предпочтительное первым, затем по
// порядку создания.
func namesByPerson(ctx context.Context, q interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}, personID uuid.UUID) ([]Name, error) {
	rows, err := q.Query(ctx, `
SELECT `+nameColumns+`
FROM person_name
WHERE person_id = $1
ORDER BY is_preferred DESC, created_at, id`, personID)
	if err != nil {
		return nil, fmt.Errorf("person: список имён: %w", err)
	}
	defer rows.Close()

	names := make([]Name, 0)
	for rows.Next() {
		n, err := scanName(rows)
		if err != nil {
			return nil, fmt.Errorf("person: прочитать имя: %w", err)
		}
		names = append(names, n)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("person: список имён: %w", err)
	}
	return names, nil
}

// insertName вставляет имя и возвращает сохранённую строку.
func insertName(ctx context.Context, tx pgx.Tx, treeID, personID uuid.UUID, in NameInput, preferred bool) (Name, error) {
	n, err := scanName(tx.QueryRow(ctx, `
INSERT INTO person_name
       (tree_id, person_id, kind, given, surname, patronymic, language, script, is_preferred, full_text)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING `+nameColumns, treeID, personID, in.Kind, in.Given, in.Surname,
		in.Patronymic, in.Language, in.Script, preferred, nameFullText(in)))
	if err != nil {
		return Name{}, fmt.Errorf("person: добавить имя: %w", err)
	}
	return n, nil
}

// demotePreferred снимает признак предпочтительного со всех имён персоны.
func demotePreferred(ctx context.Context, tx pgx.Tx, personID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
UPDATE person_name SET is_preferred = false
WHERE person_id = $1 AND is_preferred`, personID)
	if err != nil {
		return fmt.Errorf("person: снять признак предпочтительного имени: %w", err)
	}
	return nil
}

// ensurePreferred гарантирует, что у персоны есть предпочтительное имя. Если
// после изменения такого имени не осталось, главным становится самое старое.
func ensurePreferred(ctx context.Context, tx pgx.Tx, personID uuid.UUID) error {
	var count int
	err := tx.QueryRow(ctx, `
SELECT count(*) FROM person_name WHERE person_id = $1 AND is_preferred`, personID).Scan(&count)
	if err != nil {
		return fmt.Errorf("person: проверить предпочтительное имя: %w", err)
	}
	if count > 0 {
		return nil
	}

	_, err = tx.Exec(ctx, `
UPDATE person_name SET is_preferred = true
WHERE id = (
    SELECT id FROM person_name
    WHERE person_id = $1
    ORDER BY created_at, id
    LIMIT 1
)`, personID)
	if err != nil {
		return fmt.Errorf("person: назначить предпочтительное имя: %w", err)
	}
	return nil
}

// normalizeNameInput обрезает поля, задаёт тип по умолчанию и проверяет, что
// у имени есть хотя бы имя или фамилия. Отчество без имени и фамилии именем не
// считается.
func normalizeNameInput(in NameInput, defaultKind string) (NameInput, error) {
	in.Kind = strings.ToLower(strings.TrimSpace(in.Kind))
	if in.Kind == "" {
		in.Kind = defaultKind
	}
	if !validNameKind(in.Kind) {
		return NameInput{}, fmt.Errorf("%w: неизвестный тип имени %q", ErrValidation, in.Kind)
	}

	in.Given = normalizeSpaces(in.Given)
	in.Surname = normalizeSpaces(in.Surname)
	in.Patronymic = normalizeSpaces(in.Patronymic)
	in.Language = normalizeSpaces(in.Language)
	in.Script = normalizeSpaces(in.Script)
	if in.Given == "" && in.Surname == "" {
		return NameInput{}, fmt.Errorf("%w: нужно имя или фамилия", ErrValidation)
	}
	return in, nil
}

// nameFullText строит поисковую строку: нижний регистр, ё → е и одиночные
// пробелы между непустыми частями. Поддерживаются кириллица и латиница.
func nameFullText(in NameInput) string {
	parts := make([]string, 0, 3)
	for _, part := range []string{in.Given, in.Surname, in.Patronymic} {
		if part = normalizeSpaces(part); part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	text := strings.ToLower(strings.Join(parts, " "))
	return strings.ReplaceAll(text, "ё", "е")
}

// normalizeSpaces схлопывает любые последовательности пробельных символов в
// один пробел и обрезает края.
func normalizeSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// normalizeUpdatePatch проверяет заполненные поля патча. nil-поля не меняются.
func normalizeUpdatePatch(patch UpdatePatch) (updateValues, error) {
	if patch.Sex == nil && patch.LivingStatus == nil && patch.Visibility == nil && patch.Notes == nil {
		return updateValues{}, fmt.Errorf("%w: нет полей для изменения", ErrValidation)
	}
	if patch.Version != nil && *patch.Version <= 0 {
		return updateValues{}, fmt.Errorf("%w: version должна быть положительной", ErrValidation)
	}

	var values updateValues
	if patch.Sex != nil {
		v, err := validSex(*patch.Sex)
		if err != nil {
			return updateValues{}, err
		}
		values.sex = &v
	}
	if patch.LivingStatus != nil {
		v, err := validLivingStatus(*patch.LivingStatus)
		if err != nil {
			return updateValues{}, err
		}
		values.livingStatus = &v
	}
	if patch.Visibility != nil {
		v, err := validVisibility(*patch.Visibility)
		if err != nil {
			return updateValues{}, err
		}
		values.visibility = &v
	}
	if patch.Notes != nil {
		v := strings.TrimSpace(*patch.Notes)
		values.notes = &v
	}
	return values, nil
}

type updateValues struct {
	sex          *string
	livingStatus *string
	visibility   *string
	notes        *string
}

// defaultSex применяет значение по умолчанию к пустому полу.
func defaultSex(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "unknown", nil
	}
	return validSex(raw)
}

// defaultLivingStatus применяет значение по умолчанию к пустому статусу.
func defaultLivingStatus(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "unknown", nil
	}
	return validLivingStatus(raw)
}

// defaultVisibility применяет значение по умолчанию к пустой видимости.
func defaultVisibility(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "tree", nil
	}
	return validVisibility(raw)
}

func validSex(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	switch v {
	case "male", "female", "unknown":
		return v, nil
	default:
		return "", fmt.Errorf("%w: неизвестный пол %q", ErrValidation, raw)
	}
}

func validLivingStatus(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	switch v {
	case "living", "deceased", "unknown":
		return v, nil
	default:
		return "", fmt.Errorf("%w: неизвестный статус живого %q", ErrValidation, raw)
	}
}

func validVisibility(raw string) (string, error) {
	v := strings.TrimSpace(raw)
	switch v {
	case "tree", "private":
		return v, nil
	default:
		return "", fmt.Errorf("%w: неизвестная видимость %q", ErrValidation, raw)
	}
}

func validNameKind(raw string) bool {
	switch raw {
	case "birth", "married", "alias", "patronymic", "religious", "other":
		return true
	default:
		return false
	}
}

// normalizeLimit приводит границы страницы к допустимым.
func normalizeLimit(limit int) int {
	if limit <= 0 {
		return defaultListLimit
	}
	if limit > maxListLimit {
		return maxListLimit
	}
	return limit
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}
