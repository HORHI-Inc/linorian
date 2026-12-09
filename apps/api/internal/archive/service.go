package archive

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/privacy"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// errNotReady — сервис собран без хранилища. В сборке API это означает
// отсутствие пула PostgreSQL: обработчики под сессией до такого сервиса не
// доходят, но паниковать вместо ошибки сервис не должен.
var errNotReady = errors.New("archive: хранилище не подключено")

// RoleLookup возвращает роль пользователя в дереве. В сборке это
// trees.Service.RoleOf: любая ошибка означает, что дерево недоступно.
type RoleLookup interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// ImportStats — сколько сущностей перенесено импортом.
type ImportStats struct {
	Persons int `json:"persons"`
	Unions  int `json:"unions"`
	Links   int `json:"links"`
	Events  int `json:"events"`
}

// snapshot — согласованный снимок дерева из хранилища. Это ещё не архив:
// метаданные формата (schemaVersion, exportedAt) заполняет сервис.
type snapshot struct {
	Tree         TreeInfo
	Persons      []Person
	Names        []Name
	Unions       []Union
	Partners     []Partner
	Links        []Link
	Events       []Event
	Participants []Participant
	Dates        []Date
}

// store — доступ к данным архива. Экспорт читает один снимок дерева, импорт
// пишет новое дерево одной транзакцией. Интерфейс отделяет доменную логику
// проверки и переноса идентификаторов от SQL: логику можно проверить на
// фейковом хранилище без PostgreSQL.
type store interface {
	// Snapshot собирает все живые сущности дерева. Для несуществующего дерева
	// возвращает ErrNotFound.
	Snapshot(ctx context.Context, treeID uuid.UUID) (snapshot, error)
	// Import создаёт новое дерево пользователя и переносит в него сущности по
	// плану импорта, включая запись revision о создании дерева.
	Import(ctx context.Context, userID uuid.UUID, plan *importPlan) (trees.Tree, error)
}

// Service — операции резервного копирования дерева.
type Service struct {
	store  store
	roles  RoleLookup
	policy *privacy.Policy
}

// NewService создаёт сервис архивов поверх пула PostgreSQL. roles проверяет
// участие пользователя в дереве при экспорте; nil-пул допустим только для
// сборки без базы — вызовы вернут ошибку, а не панику. Политика приватности
// создаётся внутри: сигнатура конструктора не меняется.
func NewService(pool *pgxpool.Pool, roles RoleLookup) *Service {
	return &Service{store: newPGStore(pool), roles: roles, policy: privacy.New()}
}

// newService собирает сервис поверх произвольного хранилища. Используется
// тестами, которым нужен round-trip без PostgreSQL.
func newService(s store, roles RoleLookup) *Service {
	return &Service{store: s, roles: roles, policy: privacy.New()}
}

// Export собирает архив дерева. Требуется право tree.update: экспорт видит
// все данные дерева, поэтому просмотрщику и исследователю он запрещён.
// Посторонний получает ErrNotFound, а не ErrForbidden: существование чужого
// дерева не раскрывается. Для editor (не tree_admin) архив сокращается:
// живые персоны и связанные с ними данные исключаются, а в блоке privacy
// выставляется livingExcluded = true.
func (s *Service) Export(ctx context.Context, userID, treeID uuid.UUID) (Archive, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Archive{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Archive{}, err
	}

	role, err := s.roleOf(ctx, userID, treeID)
	if err != nil {
		return Archive{}, err
	}
	if !canExport(role) {
		return Archive{}, ErrForbidden
	}
	if s.store == nil {
		return Archive{}, errNotReady
	}
	hidesLiving := s.policy.HidesLiving(role)

	snap, err := s.store.Snapshot(ctx, treeID)
	if err != nil {
		return Archive{}, err
	}
	archive := Archive{
		SchemaVersion: FormatVersion,
		ExportedAt:    time.Now().UTC(),
		Tree:          snap.Tree,
		Persons:       snap.Persons,
		Names:         snap.Names,
		Unions:        snap.Unions,
		Partners:      snap.Partners,
		Links:         snap.Links,
		Events:        snap.Events,
		Participants:  snap.Participants,
		Dates:         snap.Dates,
	}
	if hidesLiving {
		archive = excludeLiving(archive)
		archive.Privacy = &PrivacyInfo{LivingExcluded: true}
	}
	return archive, nil
}

// Import создаёт новое дерево текущего пользователя и переносит в него все
// сущности архива с новыми идентификаторами. Операция выполняется одной
// транзакцией: при любой ошибке не остаётся ни дерева, ни части сущностей.
func (s *Service) Import(ctx context.Context, userID uuid.UUID, a Archive) (trees.Tree, ImportStats, error) {
	var (
		noTree  trees.Tree
		noStats ImportStats
	)
	if err := validateID("пользователя", userID); err != nil {
		return noTree, noStats, err
	}
	prepared, err := prepareArchive(a)
	if err != nil {
		return noTree, noStats, err
	}
	if s.store == nil {
		return noTree, noStats, errNotReady
	}

	plan := newImportPlan(prepared)
	tree, err := s.store.Import(ctx, userID, plan)
	if err != nil {
		return noTree, noStats, err
	}
	return tree, plan.stats(), nil
}

// canExport сообщает, можно ли выгружать полный архив дерева. По спеке EP-006
// это tree_admin и editor. В матрице authz действие tree.update принадлежит
// только tree_admin, поэтому editor проверяется отдельно: экспорт читает все
// данные дерева, но не меняет их.
func canExport(role authz.Role) bool {
	return authz.Can(role, authz.ActionTreeUpdate) || role == authz.RoleEditor
}

// roleOf переводит ошибки lookup в ошибки архива. Чужое дерево неотличимо от
// несуществующего; прочие сбои остаются внутренними и не выдаются за «не
// найдено».
func (s *Service) roleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error) {
	if s.roles == nil {
		return "", errNotReady
	}
	role, err := s.roles.RoleOf(ctx, userID, treeID)
	if err == nil {
		return role, nil
	}
	switch {
	case errors.Is(err, trees.ErrNotFound):
		return "", ErrNotFound
	case errors.Is(err, trees.ErrForbidden):
		return "", ErrForbidden
	case errors.Is(err, trees.ErrValidation):
		return "", fmt.Errorf("%w: %v", ErrValidation, err)
	default:
		return "", fmt.Errorf("archive: роль пользователя в дереве: %w", err)
	}
}

// importPlan — карта старых идентификаторов на новые и подготовленный архив.
// Идентификаторы генерируются в сервисе до записи, поэтому одна и та же карта
// используется и SQL-хранилищем, и фейком в тестах.
type importPlan struct {
	archive Archive

	dates   map[uuid.UUID]uuid.UUID
	persons map[uuid.UUID]uuid.UUID
	names   map[uuid.UUID]uuid.UUID
	unions  map[uuid.UUID]uuid.UUID
	links   map[uuid.UUID]uuid.UUID
	events  map[uuid.UUID]uuid.UUID
}

// newImportPlan готовит карту старый→новый для каждой сущности архива. Дата
// импорта не участвует: идентификаторы новых строк уникальны в пределах
// импорта и не связаны с исходным деревом.
func newImportPlan(a Archive) *importPlan {
	plan := &importPlan{
		archive: a,
		dates:   newIDMap(len(a.Dates)),
		persons: newIDMap(len(a.Persons)),
		names:   newIDMap(len(a.Names)),
		unions:  newIDMap(len(a.Unions)),
		links:   newIDMap(len(a.Links)),
		events:  newIDMap(len(a.Events)),
	}
	return plan.build()
}

// newIDMap создаёт карту старых идентификаторов на сгенерированные новые.
func newIDMap(size int) map[uuid.UUID]uuid.UUID {
	return make(map[uuid.UUID]uuid.UUID, size)
}

// build заполняет карты для всех сущностей архива. Отдельный метод нужен,
// чтобы карта гарантированно существовала до первого apply.
func (p *importPlan) build() *importPlan {
	for _, d := range p.archive.Dates {
		p.dates[d.ID] = uuid.New()
	}
	for _, person := range p.archive.Persons {
		p.persons[person.ID] = uuid.New()
	}
	for _, name := range p.archive.Names {
		p.names[name.ID] = uuid.New()
	}
	for _, union := range p.archive.Unions {
		p.unions[union.ID] = uuid.New()
	}
	for _, link := range p.archive.Links {
		p.links[link.ID] = uuid.New()
	}
	for _, event := range p.archive.Events {
		p.events[event.ID] = uuid.New()
	}
	return p
}

// stats считает перенесённые сущности для ответа API.
func (p *importPlan) stats() ImportStats {
	return ImportStats{
		Persons: len(p.archive.Persons),
		Unions:  len(p.archive.Unions),
		Links:   len(p.archive.Links),
		Events:  len(p.archive.Events),
	}
}

// apply строит снимок нового дерева: копирует архив, подставляя новые
// идентификаторы и перенося ссылки через карты. tree_id в сущностях архива не
// хранится, поэтому хранилище подставляет его при записи.
func (p *importPlan) apply() snapshot {
	snap := snapshot{
		Tree:         p.archive.Tree,
		Persons:      make([]Person, 0, len(p.archive.Persons)),
		Names:        make([]Name, 0, len(p.archive.Names)),
		Unions:       make([]Union, 0, len(p.archive.Unions)),
		Partners:     make([]Partner, 0, len(p.archive.Partners)),
		Links:        make([]Link, 0, len(p.archive.Links)),
		Events:       make([]Event, 0, len(p.archive.Events)),
		Participants: make([]Participant, 0, len(p.archive.Participants)),
		Dates:        make([]Date, 0, len(p.archive.Dates)),
	}

	for _, d := range p.archive.Dates {
		d.ID = p.dates[d.ID]
		snap.Dates = append(snap.Dates, d)
	}
	for _, person := range p.archive.Persons {
		person.ID = p.persons[person.ID]
		person.BirthDateID = remapID(p.dates, person.BirthDateID)
		person.DeathDateID = remapID(p.dates, person.DeathDateID)
		snap.Persons = append(snap.Persons, person)
	}
	for _, name := range p.archive.Names {
		name.ID = p.names[name.ID]
		name.PersonID = p.persons[name.PersonID]
		snap.Names = append(snap.Names, name)
	}
	for _, union := range p.archive.Unions {
		union.ID = p.unions[union.ID]
		union.StartDateID = remapID(p.dates, union.StartDateID)
		union.EndDateID = remapID(p.dates, union.EndDateID)
		snap.Unions = append(snap.Unions, union)
	}
	for _, partner := range p.archive.Partners {
		partner.UnionID = p.unions[partner.UnionID]
		partner.PersonID = p.persons[partner.PersonID]
		snap.Partners = append(snap.Partners, partner)
	}
	for _, link := range p.archive.Links {
		link.ID = p.links[link.ID]
		link.ParentID = p.persons[link.ParentID]
		link.ChildID = p.persons[link.ChildID]
		snap.Links = append(snap.Links, link)
	}
	for _, event := range p.archive.Events {
		event.ID = p.events[event.ID]
		event.DateID = remapID(p.dates, event.DateID)
		snap.Events = append(snap.Events, event)
	}
	for _, participant := range p.archive.Participants {
		participant.EventID = p.events[participant.EventID]
		participant.PersonID = p.persons[participant.PersonID]
		snap.Participants = append(snap.Participants, participant)
	}
	return snap
}

// remapID переносит необязательную ссылку на новый идентификатор. Подготовка
// архива гарантирует, что ссылка есть в карте; отсутствие означает ошибку
// программиста, и вместо тихого nil возвращается пустой указатель не нужен —
// поэтому отсутствующая ссылка не попадает в снимок.
func remapID(m map[uuid.UUID]uuid.UUID, id *uuid.UUID) *uuid.UUID {
	if id == nil {
		return nil
	}
	mapped, ok := m[*id]
	if !ok {
		return nil
	}
	return &mapped
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}
