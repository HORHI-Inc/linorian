// Package place — места дерева LINORIAN, их исторические названия и точки карты.
//
// Место — постоянный внутренний идентификатор, а не строка названия: у
// населённого пункта за века менялись имя, язык и административная
// принадлежность. Названия живут в place_name с языком, транслитерацией,
// периодом применимости и признаком предпочтительного; иерархия
// страна → регион → район → город задаётся parent_id. Координаты и их источник
// хранятся отдельно: карта не должна показывать данные без указания
// происхождения.
//
// Пакет работает со схемой миграции 00012: place, place_name и общий журнал
// revision (00009). Проверка участия в дереве идёт через RoleLookup (в сборке —
// trees.Service), поэтому пакет не зависит от модуля деревьев напрямую.
//
// Доступ: чтение — authz.ActionPlaceRead (любая роль дерева), создание и правка
// — ActionPlaceCreate/Update (tree_admin, editor и researcher), удаление —
// ActionPlaceDelete (tree_admin и editor). Чужое дерево неотличимо от
// несуществующего: сервис отвечает ErrNotFound, а не ErrForbidden.
//
// История: каждое изменение места пишется строкой revision с типом place или
// place_name в той же транзакции, что и само изменение; откат операции
// откатывает и запись истории. Версия места — число записей revision о нём:
// отдельной колонки version в схеме 00012 нет.
package place

import (
	"context"
	"errors"
	"fmt"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	// DefaultKind — тип места по умолчанию, если он не задан явно. Совпадает
	// с DEFAULT схемы: место можно завести до того, как определён его тип.
	DefaultKind = "other"

	// Типы сущностей в журнале изменений revision.entity_type. Строки
	// совпадают с именами таблиц, чтобы историю можно было читать напрямую.
	EntityTypePlace     = "place"
	EntityTypePlaceName = "place_name"
)

// Ошибки доменного слоя. HTTP-слой переводит их в статусы, не раскрывая
// существование чужих деревьев и мест.
var (
	// ErrNotFound — место или название не найдено, мягко удалено либо
	// недоступно пользователю. Чужое дерево выглядит так же, как
	// несуществующее.
	ErrNotFound = errors.New("place: не найдено")
	// ErrForbidden — пользователь видит дерево, но действие ему не разрешено.
	ErrForbidden = errors.New("place: действие запрещено")
	// ErrValidation — некорректные входные данные: значения справочников,
	// несогласованные координаты, пустое название, цикл в иерархии.
	ErrValidation = errors.New("place: некорректные данные")
	// ErrConflict — операция противоречит состоянию данных: например,
	// удаление места, у которого есть дочерние места.
	ErrConflict = errors.New("place: конфликт данных")
	// ErrVersionConflict — ожидаемая версия места не совпала с текущей:
	// место изменил кто-то другой. Это сигнал перечитать данные, а не ошибка
	// ввода.
	ErrVersionConflict = errors.New("place: конфликт версий")
)

// Place — место дерева: постоянный идентификатор, иерархия, координаты,
// источник координат и лицензия. Названия хранятся отдельно в place_name.
// Version — число записей истории об этом месте: схема 00012 не хранит
// отдельную колонку версии, поэтому счётчик ведётся по неизменяемому журналу.
type Place struct {
	ID          uuid.UUID
	TreeID      uuid.UUID
	ParentID    *uuid.UUID
	Kind        string
	CoordSource string
	License     string
	Notes       string
	Latitude    *float64
	Longitude   *float64
	Version     int64
}

// Name — историческое или языковое название места: язык, транслитерация,
// период применимости и признак предпочтительного. У места может быть не
// более одного предпочтительного названия; сервис снимает флаг с остальных.
type Name struct {
	ID              uuid.UUID
	TreeID          uuid.UUID
	PlaceID         uuid.UUID
	Name            string
	Language        string
	Transliteration string
	PeriodStart     *int
	PeriodEnd       *int
	Preferred       bool
}

// MapPoint — точка на карте: место с координатами и подписью. Display —
// предпочтительное название места, а если его нет — первое по порядку
// создания; место без названий остаётся точкой с пустой подписью.
type MapPoint struct {
	ID        uuid.UUID
	Display   string
	Kind      string
	Latitude  float64
	Longitude float64
}

// PlaceInput — изменяемые поля места. ParentID nil — верхний уровень; latitude
// и longitude задаются вместе либо не задаются обе; Version используется только
// в Update: 0 — не проверять версию, положительное число — ожидаемая текущая
// версия (оптимистичная блокировка).
type PlaceInput struct {
	ParentID    *uuid.UUID
	Kind        string
	Latitude    *float64
	Longitude   *float64
	CoordSource string
	License     string
	Notes       string
	Version     int64
}

// NameInput — данные названия места. Пустые Language и Transliteration
// означают «не указано»; nil в периодах — граница периода неизвестна.
// Preferred при установке снимает признак предпочтительного с других названий
// этого места.
type NameInput struct {
	Name            string
	Language        string
	Transliteration string
	PeriodStart     *int
	PeriodEnd       *int
	Preferred       bool
}

// RoleLookup возвращает роль пользователя в дереве. В сборке это
// trees.Service.RoleOf: любая ошибка означает, что дерево недоступно, и сервис
// мест отвечает ErrNotFound.
type RoleLookup interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// Service — доменные операции над местами, их названиями и точками карты.
type Service struct {
	pool    *pgxpool.Pool
	roles   RoleLookup
	history revision.Recorder
}

// NewService создаёт сервис мест поверх пула PostgreSQL. history может быть
// nil только для чтения: изменяющие операции без журнала отклоняются, потому
// что версия места считается по его записям. В рабочем контуре передаётся
// revision.New(pool).
func NewService(pool *pgxpool.Pool, roles RoleLookup, history revision.Recorder) *Service {
	return &Service{pool: pool, roles: roles, history: history}
}

// placeVersionExpr — версия места для чтения. В схеме 00012 у place нет
// колонки version (в отличие от person и family_union), поэтому версия — число
// записей журнала revision об этом месте: create + update + delete. Журнал
// только пополняется, поэтому счётчик монотонен и годится для оптимистичной
// блокировки; имя таблицы в выражении — p, запросы обязаны алиасить place как p.
const placeVersionExpr = `(SELECT count(*) FROM revision r
        WHERE r.tree_id = p.tree_id AND r.entity_type = 'place' AND r.entity_id = p.id)`

// placeColumns — единый порядок столбцов для чтения и возврата места. Держим
// его в одном месте, чтобы scanPlace не расходился с SELECT.
const placeColumns = `p.id, p.tree_id, p.parent_id, p.kind,
       coalesce(p.coord_source, ''), p.license, p.notes,
       p.latitude, p.longitude, ` + placeVersionExpr

// placeWriteColumns — столбцы INSERT/UPDATE без версии: версию считает сервис
// по журналу, а не строка таблицы.
const placeWriteColumns = `id, tree_id, parent_id, kind, coalesce(coord_source, ''),
       license, notes, latitude, longitude`

// nameColumns — единый порядок столбцов названия места.
const nameColumns = `id, tree_id, place_id, name, coalesce(language, ''),
       coalesce(transliteration, ''), period_start, period_end, is_preferred`

// placeRecord — представление места в журнале изменений. Отдельный тип нужен,
// чтобы JSON истории был стабильным и не зависел от имён полей доменной модели.
type placeRecord struct {
	ID          uuid.UUID  `json:"id"`
	TreeID      uuid.UUID  `json:"treeId"`
	ParentID    *uuid.UUID `json:"parentId"`
	Kind        string     `json:"kind"`
	Latitude    *float64   `json:"latitude"`
	Longitude   *float64   `json:"longitude"`
	CoordSource string     `json:"coordSource"`
	License     string     `json:"license"`
	Notes       string     `json:"notes"`
	Version     int64      `json:"version"`
}

// nameRecord — представление названия места в журнале изменений.
type nameRecord struct {
	ID              uuid.UUID `json:"id"`
	TreeID          uuid.UUID `json:"treeId"`
	PlaceID         uuid.UUID `json:"placeId"`
	Name            string    `json:"name"`
	Language        string    `json:"language"`
	Transliteration string    `json:"transliteration"`
	PeriodStart     *int      `json:"periodStart"`
	PeriodEnd       *int      `json:"periodEnd"`
	Preferred       bool      `json:"preferred"`
}

// Create создаёт место в дереве. Требуется право place.create. Родитель, если
// задан, обязан принадлежать этому же дереву и не быть удалённым; координаты
// задаются вместе. Место и запись истории создаются одной транзакцией.
func (s *Service) Create(ctx context.Context, actorID, treeID uuid.UUID, in PlaceInput) (Place, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Place{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Place{}, err
	}
	input, err := validatePlaceInput(uuid.Nil, in)
	if err != nil {
		return Place{}, err
	}
	if err := s.authorize(ctx, actorID, treeID, authz.ActionPlaceCreate); err != nil {
		return Place{}, err
	}
	if err := s.ready(true); err != nil {
		return Place{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Place{}, fmt.Errorf("place: начать транзакцию создания места: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Иерархия дерева меняется сериализованно: иначе две встречные правки
	// parent_id могли бы пройти проверку цикла одновременно и создать цикл.
	if err := lockTreeHierarchy(ctx, tx, treeID); err != nil {
		return Place{}, err
	}
	if input.ParentID != nil {
		if err := ensureParent(ctx, tx, treeID, uuid.Nil, *input.ParentID); err != nil {
			return Place{}, err
		}
	}

	created, err := scanPlaceWrite(tx.QueryRow(ctx, `
INSERT INTO place (tree_id, parent_id, kind, latitude, longitude, coord_source,
                   license, notes)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING `+placeWriteColumns,
		treeID, input.ParentID, input.Kind, input.Latitude, input.Longitude,
		nullableText(input.CoordSource), input.License, input.Notes))
	switch {
	case isCheckViolation(err):
		return Place{}, fmt.Errorf("%w: координаты или тип места не проходят проверку схемы", ErrValidation)
	case isForeignKeyViolation(err):
		return Place{}, fmt.Errorf("%w: дерево или родительское место не найдены", ErrValidation)
	case err != nil:
		return Place{}, fmt.Errorf("place: создать место: %w", err)
	}
	// Первая запись истории этого места — создание: версия нового места 1.
	created.Version = 1

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     treeID,
		ActorID:    actorID,
		EntityType: EntityTypePlace,
		EntityID:   created.ID,
		Action:     revision.ActionCreate,
		After:      placeToRecord(created),
	}); err != nil {
		return Place{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Place{}, fmt.Errorf("place: зафиксировать создание места: %w", err)
	}
	return created, nil
}

// Get возвращает неудалённое место. Доступно любой роли дерева; для чужого
// дерева и удалённого места — ErrNotFound. Названия читаются отдельно (Names),
// как у персоны.
func (s *Service) Get(ctx context.Context, userID, placeID uuid.UUID) (Place, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Place{}, err
	}
	if err := validateID("места", placeID); err != nil {
		return Place{}, err
	}
	if err := s.ready(false); err != nil {
		return Place{}, err
	}

	found, err := placeByID(ctx, s.pool, placeID)
	if err != nil {
		return Place{}, err
	}
	if err := s.authorize(ctx, userID, found.TreeID, authz.ActionPlaceRead); err != nil {
		return Place{}, err
	}
	return found, nil
}

// List возвращает неудалённые места дерева, свежие первыми. q — необязательный
// поисковый запрос по названиям и транслитерациям мест (регистр не важен);
// пустая строка — все места. Доступно любой роли дерева; чужое дерево —
// ErrNotFound.
func (s *Service) List(ctx context.Context, userID, treeID uuid.UUID, q string) ([]Place, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	if err := s.ready(false); err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, userID, treeID, authz.ActionPlaceRead); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
SELECT `+placeColumns+`
FROM place p
WHERE p.tree_id = $1 AND p.deleted_at IS NULL
  AND ($2 = '' OR EXISTS (
      SELECT 1 FROM place_name n
      WHERE n.place_id = p.id
        AND (n.name ILIKE '%' || $2 || '%' OR n.transliteration ILIKE '%' || $2 || '%')
  ))
ORDER BY p.created_at DESC, p.id`, treeID, trimSpace(q))
	if err != nil {
		return nil, fmt.Errorf("place: список мест: %w", err)
	}
	defer rows.Close()

	list := make([]Place, 0)
	for rows.Next() {
		found, err := scanPlace(rows)
		if err != nil {
			return nil, fmt.Errorf("place: прочитать место: %w", err)
		}
		list = append(list, found)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("place: список мест: %w", err)
	}
	return list, nil
}

// Update заменяет изменяемые поля места целиком: отсутствующие kind и
// coord_source получают значения по умолчанию, nil в parent_id и координатах
// очищает их. При in.Version > 0 версия проверяется оптимистично:
// несовпадение — ErrVersionConflict. Требуется право place.update.
func (s *Service) Update(ctx context.Context, actorID, placeID uuid.UUID, in PlaceInput) (Place, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Place{}, err
	}
	if err := validateID("места", placeID); err != nil {
		return Place{}, err
	}
	input, err := validatePlaceInput(placeID, in)
	if err != nil {
		return Place{}, err
	}
	if err := s.ready(true); err != nil {
		return Place{}, err
	}

	treeID, err := placeTree(ctx, s.pool, placeID)
	if err != nil {
		return Place{}, err
	}
	if err := s.authorize(ctx, actorID, treeID, authz.ActionPlaceUpdate); err != nil {
		return Place{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Place{}, fmt.Errorf("place: начать транзакцию правки места: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := lockTreeHierarchy(ctx, tx, treeID); err != nil {
		return Place{}, err
	}
	current, err := lockPlace(ctx, tx, placeID)
	if err != nil {
		return Place{}, err
	}
	if input.Version > 0 && input.Version != current.Version {
		return Place{}, fmt.Errorf("%w: ожидали версию %d, в базе %d",
			ErrVersionConflict, input.Version, current.Version)
	}
	if input.ParentID != nil {
		if err := ensureParent(ctx, tx, treeID, placeID, *input.ParentID); err != nil {
			return Place{}, err
		}
	}

	updated, err := scanPlaceWrite(tx.QueryRow(ctx, `
UPDATE place
SET parent_id = $2, kind = $3, latitude = $4, longitude = $5,
    coord_source = $6, license = $7, notes = $8, updated_at = now()
WHERE id = $1 AND deleted_at IS NULL
RETURNING `+placeWriteColumns,
		placeID, input.ParentID, input.Kind, input.Latitude, input.Longitude,
		nullableText(input.CoordSource), input.License, input.Notes))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Place{}, ErrNotFound
	case isCheckViolation(err):
		return Place{}, fmt.Errorf("%w: координаты или тип места не проходят проверку схемы", ErrValidation)
	case err != nil:
		return Place{}, fmt.Errorf("place: обновить место: %w", err)
	}
	// Правка добавит следующую запись истории: версия увеличивается на единицу.
	updated.Version = current.Version + 1

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     treeID,
		ActorID:    actorID,
		EntityType: EntityTypePlace,
		EntityID:   updated.ID,
		Action:     revision.ActionUpdate,
		Before:     placeToRecord(current),
		After:      placeToRecord(updated),
	}); err != nil {
		return Place{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Place{}, fmt.Errorf("place: зафиксировать правку места: %w", err)
	}
	return updated, nil
}

// Delete мягко удаляет место: строка остаётся в базе и истории, из API
// исчезает. Удаление места с неудалёнными дочерними местами запрещено
// (ErrConflict): иерархия не должна терять родителя. Требуется право
// place.delete — у researcher его нет.
func (s *Service) Delete(ctx context.Context, actorID, placeID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("места", placeID); err != nil {
		return err
	}
	if err := s.ready(true); err != nil {
		return err
	}

	treeID, err := placeTree(ctx, s.pool, placeID)
	if err != nil {
		return err
	}
	if err := s.authorize(ctx, actorID, treeID, authz.ActionPlaceDelete); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("place: начать транзакцию удаления места: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if err := lockTreeHierarchy(ctx, tx, treeID); err != nil {
		return err
	}
	current, err := lockPlace(ctx, tx, placeID)
	if err != nil {
		return err
	}
	var hasChildren bool
	if err := tx.QueryRow(ctx, `
SELECT EXISTS (SELECT 1 FROM place WHERE parent_id = $1 AND deleted_at IS NULL)`, placeID).
		Scan(&hasChildren); err != nil {
		return fmt.Errorf("place: проверить дочерние места: %w", err)
	}
	if hasChildren {
		return fmt.Errorf("%w: нельзя удалить место с дочерними местами", ErrConflict)
	}

	tag, err := tx.Exec(ctx, `
UPDATE place
SET deleted_at = now(), updated_at = now()
WHERE id = $1 AND deleted_at IS NULL`, placeID)
	if err != nil {
		return fmt.Errorf("place: удалить место: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     treeID,
		ActorID:    actorID,
		EntityType: EntityTypePlace,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     placeToRecord(current),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("place: зафиксировать удаление места: %w", err)
	}
	return nil
}

// AddName добавляет месту название. Название непустое; периоды не противоречат
// друг другу. Если Preferred, признак снимается с остальных названий места:
// предпочтительное название у места не более одного. Требуется право
// place.update.
func (s *Service) AddName(ctx context.Context, actorID, placeID uuid.UUID, in NameInput) (Name, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Name{}, err
	}
	if err := validateID("места", placeID); err != nil {
		return Name{}, err
	}
	input, err := validateNameInput(in)
	if err != nil {
		return Name{}, err
	}
	if err := s.ready(true); err != nil {
		return Name{}, err
	}

	treeID, err := placeTree(ctx, s.pool, placeID)
	if err != nil {
		return Name{}, err
	}
	if err := s.authorize(ctx, actorID, treeID, authz.ActionPlaceUpdate); err != nil {
		return Name{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Name{}, fmt.Errorf("place: начать транзакцию добавления названия: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	// Блокировка места сериализует изменение набора названий: два запроса не
	// смогут одновременно оставить два предпочтительных названия.
	place, err := lockPlace(ctx, tx, placeID)
	if err != nil {
		return Name{}, err
	}

	created, err := scanName(tx.QueryRow(ctx, `
INSERT INTO place_name (tree_id, place_id, name, language, transliteration,
                        period_start, period_end, is_preferred)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
RETURNING `+nameColumns,
		place.TreeID, place.ID, input.Name, input.Language, input.Transliteration,
		input.PeriodStart, input.PeriodEnd, input.Preferred))
	switch {
	case isCheckViolation(err):
		return Name{}, fmt.Errorf("%w: период названия не проходит проверку схемы", ErrValidation)
	case err != nil:
		return Name{}, fmt.Errorf("place: добавить название: %w", err)
	}
	if input.Preferred {
		if err := demotePreferred(ctx, tx, place.ID, created.ID); err != nil {
			return Name{}, err
		}
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     place.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePlaceName,
		EntityID:   created.ID,
		Action:     revision.ActionCreate,
		After:      nameToRecord(created),
	}); err != nil {
		return Name{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Name{}, fmt.Errorf("place: зафиксировать добавление названия: %w", err)
	}
	return created, nil
}

// Names возвращает названия места: предпочтительное первым, затем по порядку
// создания. Доступно любой роли дерева; для чужого дерева и удалённого
// места — ErrNotFound.
func (s *Service) Names(ctx context.Context, userID, placeID uuid.UUID) ([]Name, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("места", placeID); err != nil {
		return nil, err
	}
	if err := s.ready(false); err != nil {
		return nil, err
	}

	found, err := placeByID(ctx, s.pool, placeID)
	if err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, userID, found.TreeID, authz.ActionPlaceRead); err != nil {
		return nil, err
	}
	return namesByPlace(ctx, s.pool, found.ID, found.TreeID)
}

// UpdateName заменяет данные названия целиком. При Preferred признак
// снимается с остальных названий места. Требуется право place.update.
func (s *Service) UpdateName(ctx context.Context, actorID, nameID uuid.UUID, in NameInput) (Name, error) {
	if err := validateID("пользователя", actorID); err != nil {
		return Name{}, err
	}
	if err := validateID("названия", nameID); err != nil {
		return Name{}, err
	}
	input, err := validateNameInput(in)
	if err != nil {
		return Name{}, err
	}
	if err := s.ready(true); err != nil {
		return Name{}, err
	}

	existing, err := nameByID(ctx, s.pool, nameID)
	if err != nil {
		return Name{}, err
	}
	if err := s.authorize(ctx, actorID, existing.TreeID, authz.ActionPlaceUpdate); err != nil {
		return Name{}, err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Name{}, fmt.Errorf("place: начать транзакцию правки названия: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	place, err := lockPlace(ctx, tx, existing.PlaceID)
	if err != nil {
		return Name{}, err
	}
	current, err := lockName(ctx, tx, nameID)
	if err != nil {
		return Name{}, err
	}
	if input.Preferred {
		if err := demotePreferred(ctx, tx, place.ID, current.ID); err != nil {
			return Name{}, err
		}
	}

	updated, err := scanName(tx.QueryRow(ctx, `
UPDATE place_name
SET name = $2, language = $3, transliteration = $4,
    period_start = $5, period_end = $6, is_preferred = $7, updated_at = now()
WHERE id = $1
RETURNING `+nameColumns,
		nameID, input.Name, input.Language, input.Transliteration,
		input.PeriodStart, input.PeriodEnd, input.Preferred))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Name{}, ErrNotFound
	case isCheckViolation(err):
		return Name{}, fmt.Errorf("%w: период названия не проходит проверку схемы", ErrValidation)
	case err != nil:
		return Name{}, fmt.Errorf("place: обновить название: %w", err)
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     place.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePlaceName,
		EntityID:   updated.ID,
		Action:     revision.ActionUpdate,
		Before:     nameToRecord(current),
		After:      nameToRecord(updated),
	}); err != nil {
		return Name{}, err
	}

	if err := tx.Commit(ctx); err != nil {
		return Name{}, fmt.Errorf("place: зафиксировать правку названия: %w", err)
	}
	return updated, nil
}

// DeleteName удаляет название физически: у place_name нет мягкого удаления.
// История удаления остаётся в revision. Если удалено предпочтительное
// название, у места может не остаться предпочтительного — это допустимо,
// карта берёт первое из оставшихся. Требуется право place.update.
func (s *Service) DeleteName(ctx context.Context, actorID, nameID uuid.UUID) error {
	if err := validateID("пользователя", actorID); err != nil {
		return err
	}
	if err := validateID("названия", nameID); err != nil {
		return err
	}
	if err := s.ready(true); err != nil {
		return err
	}

	existing, err := nameByID(ctx, s.pool, nameID)
	if err != nil {
		return err
	}
	if err := s.authorize(ctx, actorID, existing.TreeID, authz.ActionPlaceUpdate); err != nil {
		return err
	}

	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("place: начать транзакцию удаления названия: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	place, err := lockPlace(ctx, tx, existing.PlaceID)
	if err != nil {
		return err
	}
	current, err := lockName(ctx, tx, nameID)
	if err != nil {
		return err
	}

	tag, err := tx.Exec(ctx, `DELETE FROM place_name WHERE id = $1`, nameID)
	if err != nil {
		return fmt.Errorf("place: удалить название: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}

	if err := s.record(ctx, tx, revision.Entry{
		TreeID:     place.TreeID,
		ActorID:    actorID,
		EntityType: EntityTypePlaceName,
		EntityID:   current.ID,
		Action:     revision.ActionDelete,
		Before:     nameToRecord(current),
	}); err != nil {
		return err
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("place: зафиксировать удаление названия: %w", err)
	}
	return nil
}

// MapPoints возвращает точки карты дерева: только неудалённые места с
// координатами. Display — предпочтительное название места, а если его нет —
// первое по порядку создания; место без названий остаётся точкой с пустой
// подписью. Доступно любой роли дерева; чужое дерево — ErrNotFound.
func (s *Service) MapPoints(ctx context.Context, userID, treeID uuid.UUID) ([]MapPoint, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	if err := s.ready(false); err != nil {
		return nil, err
	}
	if err := s.authorize(ctx, userID, treeID, authz.ActionPlaceRead); err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx, `
SELECT p.id, coalesce(n.name, ''), p.kind, p.latitude, p.longitude
FROM place p
LEFT JOIN LATERAL (
    SELECT pn.name
    FROM place_name pn
    WHERE pn.place_id = p.id
    ORDER BY pn.is_preferred DESC, pn.created_at, pn.id
    LIMIT 1
) n ON true
WHERE p.tree_id = $1 AND p.deleted_at IS NULL
  AND p.latitude IS NOT NULL AND p.longitude IS NOT NULL
ORDER BY p.id`, treeID)
	if err != nil {
		return nil, fmt.Errorf("place: точки карты: %w", err)
	}
	defer rows.Close()

	points := make([]MapPoint, 0)
	for rows.Next() {
		var point MapPoint
		if err := rows.Scan(&point.ID, &point.Display, &point.Kind,
			&point.Latitude, &point.Longitude); err != nil {
			return nil, fmt.Errorf("place: прочитать точку карты: %w", err)
		}
		points = append(points, point)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("place: точки карты: %w", err)
	}
	return points, nil
}

// placeByID читает неудалённое место. Отсутствие строки — ErrNotFound.
func placeByID(ctx context.Context, q rowQuerier, placeID uuid.UUID) (Place, error) {
	found, err := scanPlace(q.QueryRow(ctx, `
SELECT `+placeColumns+`
FROM place p
WHERE p.id = $1 AND p.deleted_at IS NULL`, placeID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Place{}, ErrNotFound
	}
	if err != nil {
		return Place{}, fmt.Errorf("place: прочитать место: %w", err)
	}
	return found, nil
}

// lockPlace читает и блокирует место до конца транзакции: так правка,
// удаление и изменение набора названий не перемешиваются между запросами.
func lockPlace(ctx context.Context, tx pgx.Tx, placeID uuid.UUID) (Place, error) {
	found, err := scanPlace(tx.QueryRow(ctx, `
SELECT `+placeColumns+`
FROM place p
WHERE p.id = $1 AND p.deleted_at IS NULL
FOR UPDATE`, placeID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Place{}, ErrNotFound
	}
	if err != nil {
		return Place{}, fmt.Errorf("place: заблокировать место: %w", err)
	}
	return found, nil
}

// placeTree возвращает дерево места, не раскрывая его данных. Удалённое место
// неотличимо от несуществующего.
func placeTree(ctx context.Context, q rowQuerier, placeID uuid.UUID) (uuid.UUID, error) {
	var treeID uuid.UUID
	err := q.QueryRow(ctx, `
SELECT tree_id FROM place WHERE id = $1 AND deleted_at IS NULL`, placeID).Scan(&treeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return uuid.Nil, ErrNotFound
	}
	if err != nil {
		return uuid.Nil, fmt.Errorf("place: найти место: %w", err)
	}
	return treeID, nil
}

// nameByID читает название места. Названия удалённого места недоступны:
// сервис проверяет место отдельно.
func nameByID(ctx context.Context, q rowQuerier, nameID uuid.UUID) (Name, error) {
	found, err := scanName(q.QueryRow(ctx, `
SELECT `+nameColumns+`
FROM place_name
WHERE id = $1`, nameID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Name{}, ErrNotFound
	}
	if err != nil {
		return Name{}, fmt.Errorf("place: прочитать название: %w", err)
	}
	return found, nil
}

// lockName читает и блокирует название в транзакции. Место вызывающий
// блокирует заранее, поэтому название удалённого места сюда не попадёт.
func lockName(ctx context.Context, tx pgx.Tx, nameID uuid.UUID) (Name, error) {
	found, err := scanName(tx.QueryRow(ctx, `
SELECT `+nameColumns+`
FROM place_name
WHERE id = $1
FOR UPDATE`, nameID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Name{}, ErrNotFound
	}
	if err != nil {
		return Name{}, fmt.Errorf("place: заблокировать название: %w", err)
	}
	return found, nil
}

// namesByPlace читает названия места: предпочтительное первым, затем по
// порядку создания.
func namesByPlace(ctx context.Context, q querier, placeID, treeID uuid.UUID) ([]Name, error) {
	rows, err := q.Query(ctx, `
SELECT `+nameColumns+`
FROM place_name
WHERE place_id = $1 AND tree_id = $2
ORDER BY is_preferred DESC, created_at, id`, placeID, treeID)
	if err != nil {
		return nil, fmt.Errorf("place: список названий: %w", err)
	}
	defer rows.Close()

	names := make([]Name, 0)
	for rows.Next() {
		found, err := scanName(rows)
		if err != nil {
			return nil, fmt.Errorf("place: прочитать название: %w", err)
		}
		names = append(names, found)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("place: список названий: %w", err)
	}
	return names, nil
}

// demotePreferred снимает признак предпочтительного со всех названий места,
// кроме указанного. Пустой keepID означает «со всех».
func demotePreferred(ctx context.Context, tx pgx.Tx, placeID, keepID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
UPDATE place_name SET is_preferred = false
WHERE place_id = $1 AND is_preferred AND id <> $2`, placeID, keepID)
	if err != nil {
		return fmt.Errorf("place: снять признак предпочтительного названия: %w", err)
	}
	return nil
}

// ensureParent проверяет, что родитель существует в этом дереве, не удалён и
// не создаёт цикл: placeID не должен оказаться среди предков нового родителя.
// placeID == uuid.Nil — создание нового места, цикл невозможен.
func ensureParent(ctx context.Context, q querier, treeID, placeID, parentID uuid.UUID) error {
	if placeID != uuid.Nil && placeID == parentID {
		return fmt.Errorf("%w: место не может быть родителем само себе", ErrValidation)
	}

	var exists bool
	err := q.QueryRow(ctx, `
SELECT EXISTS (
    SELECT 1 FROM place
    WHERE id = $1 AND tree_id = $2 AND deleted_at IS NULL
)`, parentID, treeID).Scan(&exists)
	if err != nil {
		return fmt.Errorf("place: проверить родительское место: %w", err)
	}
	if !exists {
		return fmt.Errorf("%w: родительское место не найдено в этом дереве", ErrValidation)
	}
	if placeID == uuid.Nil {
		return nil
	}

	// UNION (а не UNION ALL) схлопывает повторяющиеся строки: если в данных
	// уже есть цикл, обход завершится, а не будет идти бесконечно.
	rows, err := q.Query(ctx, `
WITH RECURSIVE ancestors(id, parent_id) AS (
    SELECT id, parent_id FROM place WHERE id = $1 AND tree_id = $2
  UNION
    SELECT p.id, p.parent_id FROM place p JOIN ancestors a ON p.id = a.parent_id
    WHERE p.tree_id = $2
)
SELECT id FROM ancestors`, parentID, treeID)
	if err != nil {
		return fmt.Errorf("place: проверить цикл в иерархии: %w", err)
	}
	defer rows.Close()

	ancestors := make([]uuid.UUID, 0, 4)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("place: прочитать предка места: %w", err)
		}
		ancestors = append(ancestors, id)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("place: проверить цикл в иерархии: %w", err)
	}
	if cycleDetected(placeID, parentID, ancestors) {
		return fmt.Errorf("%w: родительское место не может быть потомком этого места", ErrValidation)
	}
	return nil
}

// cycleDetected сообщает, создаёт ли назначение parentID цикл в иерархии для
// места placeID. ancestors — предки нового родителя, включая его самого; обход
// идёт снизу вверх и UNION в запросе уже схлопнул повторы.
func cycleDetected(placeID, parentID uuid.UUID, ancestors []uuid.UUID) bool {
	if placeID == parentID {
		return true
	}
	for _, id := range ancestors {
		if id == placeID {
			return true
		}
	}
	return false
}

// lockTreeHierarchy сериализует изменения иерархии в границах дерева
// транзакционным advisory-локом. Строки tree это не касается: пакет не ходит в
// чужие таблицы. Без лока две встречные правки parent_id могли бы создать цикл.
func lockTreeHierarchy(ctx context.Context, tx pgx.Tx, treeID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
SELECT pg_advisory_xact_lock(hashtextextended($1::text, 0))`, treeID.String())
	if err != nil {
		return fmt.Errorf("place: заблокировать иерархию дерева: %w", err)
	}
	return nil
}

// record пишет строку истории в транзакции вызывающего. nil-журнал означает
// «история не подключена» — режим юнит-тестов без базы. Ошибка записи
// отменяет всю операцию: история — часть изменения, а не след после него.
func (s *Service) record(ctx context.Context, tx pgx.Tx, e revision.Entry) error {
	if s.history == nil {
		return nil
	}
	if err := s.history.Record(ctx, tx, e); err != nil {
		return fmt.Errorf("place: записать историю: %w", err)
	}
	return nil
}

// authorize проверяет роль пользователя в дереве и право на действие.
// Ошибка RoleLookup означает отсутствие доступа, а не сбой: наружу отдаём
// ErrNotFound, чтобы чужое дерево было неотличимо от несуществующего.
func (s *Service) authorize(ctx context.Context, userID, treeID uuid.UUID, action authz.Action) error {
	if s.roles == nil {
		return errors.New("place: проверка прав не подключена")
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

// ready проверяет, что сервис собран с нужными зависимостями. Проверка идёт
// после валидации: некорректный запрос не должен зависеть от состояния базы.
// Для изменяющих операций журнал обязателен: версия места считается по нему,
// и молча пропущенная история сломала бы оптимистичную блокировку.
func (s *Service) ready(write bool) error {
	if s.pool == nil {
		return errors.New("place: сервис не настроен: нет подключения к базе")
	}
	if s.roles == nil {
		return errors.New("place: сервис не настроен: нет проверки ролей")
	}
	if write && s.history == nil {
		return errors.New("place: сервис не настроен: нет журнала изменений")
	}
	return nil
}

// rowScanner — общий интерфейс pgx.Row и pgx.Rows для разбора строк.
type rowScanner interface {
	Scan(dest ...any) error
}

// rowQuerier — общий интерфейс пула и транзакции для чтения одной строки.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// querier — общий интерфейс пула и транзакции для чтения и записи.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// scanPlace разбирает строку места в порядке placeColumns.
func scanPlace(row rowScanner) (Place, error) {
	var p Place
	err := row.Scan(&p.ID, &p.TreeID, &p.ParentID, &p.Kind, &p.CoordSource,
		&p.License, &p.Notes, &p.Latitude, &p.Longitude, &p.Version)
	return p, err
}

// scanPlaceWrite разбирает строку INSERT/UPDATE в порядке placeWriteColumns.
// Версию такая строка не содержит: её выставляет сервис по журналу.
func scanPlaceWrite(row rowScanner) (Place, error) {
	var p Place
	err := row.Scan(&p.ID, &p.TreeID, &p.ParentID, &p.Kind, &p.CoordSource,
		&p.License, &p.Notes, &p.Latitude, &p.Longitude)
	return p, err
}

// scanName разбирает строку названия в порядке nameColumns.
func scanName(row rowScanner) (Name, error) {
	var n Name
	err := row.Scan(&n.ID, &n.TreeID, &n.PlaceID, &n.Name, &n.Language,
		&n.Transliteration, &n.PeriodStart, &n.PeriodEnd, &n.Preferred)
	return n, err
}

// placeToRecord переводит место в представление истории.
func placeToRecord(p Place) placeRecord {
	return placeRecord{
		ID:          p.ID,
		TreeID:      p.TreeID,
		ParentID:    p.ParentID,
		Kind:        p.Kind,
		Latitude:    p.Latitude,
		Longitude:   p.Longitude,
		CoordSource: p.CoordSource,
		License:     p.License,
		Notes:       p.Notes,
		Version:     p.Version,
	}
}

// nameToRecord переводит название в представление истории.
func nameToRecord(n Name) nameRecord {
	return nameRecord{
		ID:              n.ID,
		TreeID:          n.TreeID,
		PlaceID:         n.PlaceID,
		Name:            n.Name,
		Language:        n.Language,
		Transliteration: n.Transliteration,
		PeriodStart:     n.PeriodStart,
		PeriodEnd:       n.PeriodEnd,
		Preferred:       n.Preferred,
	}
}

// isForeignKeyViolation — ссылка на отсутствующую строку (SQLSTATE 23503).
func isForeignKeyViolation(err error) bool {
	return sqlState(err) == "23503"
}

// isCheckViolation — нарушение CHECK-ограничения схемы (SQLSTATE 23514).
func isCheckViolation(err error) bool {
	return sqlState(err) == "23514"
}

// sqlState возвращает код ошибки PostgreSQL или пустую строку.
func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}
