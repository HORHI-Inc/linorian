// Package source — архивы, источники и цитаты LINORIAN.
//
// Repository — единица архивного хранения: архив, фонд, опись, дело,
// библиотека, реестр, музей, сайт или другое. Иерархия задаётся parent_id и
// необязательна: верхний уровень — архив (archive), ниже — фонд (fond),
// опись (opis) и дело (delo); библиотеки, музеи и сайты могут быть
// самостоятельными верхними единицами. Жёсткого требования к уровню
// родителя схема не задаёт, поэтому сервис проверяет то, что действительно
// важно: родитель принадлежит тому же дереву, а цепочка родителей не
// образует цикл. Циклы, self-родитель и родитель из чужого дерева —
// ErrValidation.
//
// Source — библиографическое описание документа, книги, статьи, сайта,
// интервью, записи или фотографии. Необязательная ссылка repository_id
// указывает на единицу хранения того же дерева; source без архива — норма.
// Список источников поддерживает фильтр по названию (SearchSources и ?q= в
// HTTP-слое), как требует спека EP-007 §5.
//
// Citation — точная ссылка внутри источника: страница, лист, цитата,
// интерпретация исследователя и fragment (координаты фрагмента на скане в
// jsonb). Fragment — валидный JSON или NULL; пустой объект и null
// нормализуются в NULL.
//
// Доступ: чтение — authz.ActionSourceRead (любая роль дерева), создание —
// ActionSourceCreate, правка — ActionSourceUpdate, удаление —
// ActionSourceDelete. Researcher создаёт и правит архивы, источники и
// цитаты, но не удаляет; удаление — tree_admin и editor. Чужое дерево
// неотличимо от несуществующего (ErrNotFound), недостаток прав у участника
// дерева — ErrForbidden.
//
// Каждое изменение пишет строку в revision в той же транзакции, что и само
// изменение: откат бизнес-операции откатывает и историю. Удаление мягкое —
// строка остаётся в базе и истории, но исчезает из API. Удаление источника
// мягко удаляет его цитаты; удаление единицы хранения запрещено, пока у неё
// есть неудалённые дочерние единицы, и обнуляет repository_id источников:
// описание источника сохраняет ценность без учреждения, как и ON DELETE SET
// NULL в схеме.
//
// Шифр единицы хранения (reference_code) уникален в границах дерева среди
// неудалённых единиц; пустой шифр в проверке не участвует. Схема 00010 не
// задаёт UNIQUE, поэтому сервис проверяет шифр в транзакции под
// рекомендательной блокировкой PostgreSQL.
//
// Version в моделях Repository, Source и Citation оставлен по контракту
// пакета, но схема 00010 не хранит version у этих таблиц: отдельной
// оптимистичной блокировки здесь нет, поле остаётся нулевым. История
// изменений ведётся в revision и полностью фиксирует before/after.
//
// Пакет работает со схемой миграций 00010–00013: repository, source,
// citation, place и revision. Порядок таблиц намеренно не задан: пакет не
// создаёт схему, а только использует её.
package source

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/revision"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Типы сущностей в журнале изменений revision.entity_type. Строки совпадают
// с именами таблиц, чтобы историю можно было читать напрямую.
const (
	EntityTypeRepository = "repository"
	EntityTypeSource     = "source"
	EntityTypeCitation   = "citation"
)

// Ошибки доменного слоя. HTTP-слой переводит их в статусы, не раскрывая
// существование чужих деревьев и скрытых записей.
var (
	// ErrNotFound — сущность не найдена, мягко удалена или недоступна
	// пользователю. Чужое дерево выглядит так же, как несуществующее.
	ErrNotFound = errors.New("source: не найдено")
	// ErrForbidden — пользователь видит дерево, но действие ему не разрешено.
	ErrForbidden = errors.New("source: действие запрещено")
	// ErrValidation — некорректные входные данные: пустые идентификаторы,
	// значения справочников, родитель или ссылка из чужого дерева, цикл
	// иерархии, битый fragment.
	ErrValidation = errors.New("source: некорректные данные")
	// ErrConflict — запись уже существует: дубликат шифра единицы хранения
	// в дереве или попытка удалить единицу, у которой есть дочерние.
	ErrConflict = errors.New("source: конфликт данных")
)

// Repository — единица архивного хранения. ParentID nil означает верхний
// уровень. Version зарезервирована контрактом: схема 00010 не хранит версию
// у repository, поэтому поле остаётся нулевым.
type Repository struct {
	ID            uuid.UUID
	TreeID        uuid.UUID
	ParentID      *uuid.UUID
	Kind          string
	Name          string
	ReferenceCode string
	PlaceID       *uuid.UUID
	Notes         string
	Version       int64
}

// Source — библиографическое описание источника. RepositoryID nil означает
// «источник вне архива», Year nil — «год неизвестен». Version зарезервирована
// контрактом: схема 00010 не хранит версию у source, поле остаётся нулевым.
type Source struct {
	ID               uuid.UUID
	TreeID           uuid.UUID
	RepositoryID     *uuid.UUID
	Kind             string
	Title            string
	Author           string
	Publication      string
	Year             *int
	URL              string
	ArchiveReference string
	License          string
	AccessTerms      string
	Notes            string
	Version          int64
}

// Citation — точная ссылка внутри источника. Fragment — координаты фрагмента
// на скане (jsonb): валидный JSON или nil (NULL). Version зарезервирована
// контрактом: схема 00010 не хранит версию у citation, поле остаётся нулевым.
type Citation struct {
	ID             uuid.UUID
	TreeID         uuid.UUID
	SourceID       uuid.UUID
	Page           string
	Sheet          string
	Quote          string
	Interpretation string
	Fragment       json.RawMessage
	Version        int64
}

// RepositoryInput — изменяемые поля единицы хранения. Пустой Kind означает
// «other»; ParentID и PlaceID nil очищают родителя и место.
type RepositoryInput struct {
	ParentID      *uuid.UUID
	Kind          string
	Name          string
	ReferenceCode string
	PlaceID       *uuid.UUID
	Notes         string
}

// SourceInput — изменяемые поля источника. Пустой Kind означает «other»,
// RepositoryID nil — источник вне архива, Year nil — год неизвестен.
type SourceInput struct {
	RepositoryID     *uuid.UUID
	Kind             string
	Title            string
	Author           string
	Publication      string
	Year             *int
	URL              string
	ArchiveReference string
	License          string
	AccessTerms      string
	Notes            string
}

// CitationInput — изменяемые поля цитаты. Fragment nil означает NULL;
// источник цитаты после создания не меняется.
type CitationInput struct {
	Page           string
	Sheet          string
	Quote          string
	Interpretation string
	Fragment       json.RawMessage
}

// RoleLookup — проверка роли пользователя в дереве. Интерфейс реализует
// пакет trees; source не обращается к его таблицам напрямую.
//
// Любая ошибка RoleOf трактуется как отсутствие доступа: сервис не отличает
// чужое дерево от несуществующего и не раскрывает их существование наружу.
type RoleLookup interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// Service — доменные операции над архивной иерархией, источниками и
// цитатами.
type Service struct {
	pool    *pgxpool.Pool
	roles   RoleLookup
	history revision.Recorder
}

// NewService создаёт сервис поверх пула PostgreSQL. history может быть nil:
// тогда история не пишется (режим тестов без журнала). В рабочем контуре
// передаётся revision.New(pool).
func NewService(pool *pgxpool.Pool, roles RoleLookup, history revision.Recorder) *Service {
	return &Service{pool: pool, roles: roles, history: history}
}

// requireTree проверяет роль пользователя в дереве и право на действие.
// Ошибка RoleOf означает отсутствие доступа, а не сбой: наружу отдаём
// ErrNotFound, чтобы чужое дерево было неотличимо от несуществующего.
func (s *Service) requireTree(ctx context.Context, userID, treeID uuid.UUID, action authz.Action) error {
	if s.roles == nil {
		return errors.New("source: проверка прав не подключена")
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

// record пишет строку истории в транзакции вызывающего. nil-журнал означает
// «история не подключена» — режим юнит-тестов без базы. Ошибка записи
// отменяет всю операцию: история — часть изменения, а не след после него.
func (s *Service) record(ctx context.Context, tx pgx.Tx, e revision.Entry) error {
	if s.history == nil {
		return nil
	}
	if err := s.history.Record(ctx, tx, e); err != nil {
		return fmt.Errorf("source: записать историю: %w", err)
	}
	return nil
}

// rowQuerier — общий интерфейс пула и транзакции для читающих запросов.
type rowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// sqlState возвращает SQLSTATE ошибки PostgreSQL или пустую строку.
func sqlState(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}

// isForeignKeyViolation — ссылка на отсутствующую строку (SQLSTATE 23503).
func isForeignKeyViolation(err error) bool {
	return sqlState(err) == "23503"
}

// isCheckViolation — нарушение CHECK (SQLSTATE 23514).
func isCheckViolation(err error) bool {
	return sqlState(err) == "23514"
}
