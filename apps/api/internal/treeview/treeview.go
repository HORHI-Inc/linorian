// Package treeview — поиск по именам и срез графа дерева LINORIAN.
//
// Пакет только читает данные: поиск идёт по нормализованному
// person_name.full_text (ILIKE + pg_trgm), а срез графа собирается обходом
// parent_child_link вверх и вниз от центральной персоны. Оба запроса
// ограничены деревом и ролью пользователя: любая ошибка RoleLookup
// трактуется как недоступное дерево (ErrNotFound), а действие проверяется
// матрицей authz (tree.search и tree.graph разрешены всем участникам).
// Живые персоны скрыты от всех, кроме tree_admin: условие из пакета privacy
// добавляется в SQL поиска, рекурсивного обхода и выборки узлов графа.
//
// Граф M2 состоит из узлов-персон и рёбер двух видов: parent-child и partner.
// Рёбер-событий в M2 нет: событие пока не является ребром графа, его показ
// появится отдельным решением вместе с layout и фильтрами. В срез попадают
// центр, его предки и потомки до заданных глубин, а также партнёры всех
// попавших в срез персон (один шаг, без транзитивного расширения через
// партнёров), иначе союзы и второй родитель не были бы видны. Общий размер
// среза ограничен MaxGraphNodes: при превышении лишние узлы отбрасываются, а
// Truncated становится true. Узлы упорядочены по близости к центру, поэтому
// обрезка всегда сохраняет центр.
//
// Display собирается как «Имя Фамилия»: у узла графа — из предпочтительного
// имени персоны (если предпочтительное не отмечено — из первого по порядку
// создания), у результата поиска — из совпавшего имени. Birth и Death —
// ISO-строка (YYYY-MM-DD) нижней границы соответствующего date_expression;
// nil означает, что дата не задана или не имеет границы.
package treeview

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/privacy"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Виды рёбер графа M2. Тип ребра — единственное, что различает связи на
// клиенте; типизация parent_child_link (biological, adoptive, ...) в M2 не
// выносится в ребро, как и события.
const (
	// EdgeKindParentChild — ребро от родителя к ребёнку.
	EdgeKindParentChild = "parent-child"
	// EdgeKindPartner — ненаправленное ребро между партнёрами союза.
	EdgeKindPartner = "partner"
)

// Границы поиска и среза графа.
const (
	// DefaultSearchLimit — размер выдачи поиска по умолчанию.
	DefaultSearchLimit = 20
	// MaxSearchLimit — максимум выдачи поиска.
	MaxSearchLimit = 50
	// DefaultDepth — глубина обхода предков/потомков по умолчанию.
	DefaultDepth = 2
	// MaxDepth — максимальная глубина обхода в каждую сторону.
	MaxDepth = 5
	// MaxGraphNodes — общий лимит узлов среза графа.
	MaxGraphNodes = 500
)

// Ошибки доменного слоя. HTTP-слой переводит их в коды API, не раскрывая
// существование чужих деревьев и персон.
var (
	// ErrNotFound — дерево, персона или имя не найдены либо недоступны.
	ErrNotFound = errors.New("treeview: не найдено")
	// ErrForbidden — пользователь видит дерево, но действие ему не разрешено.
	ErrForbidden = errors.New("treeview: действие запрещено")
	// ErrValidation — некорректные входные данные.
	ErrValidation = errors.New("treeview: некорректные данные")
)

// Hit — результат поиска: персона, совпавшее имя и оценка сходства.
type Hit struct {
	PersonID   uuid.UUID `json:"personId"`
	NameID     uuid.UUID `json:"nameId"`
	Display    string    `json:"display"`
	Surname    string    `json:"surname"`
	Given      string    `json:"given"`
	Patronymic string    `json:"patronymic"`
	Score      float64   `json:"score"`
}

// Node — персона в срезе графа с краткими именем и датами.
type Node struct {
	PersonID uuid.UUID `json:"personId"`
	Display  string    `json:"display"`
	Sex      string    `json:"sex"`
	Birth    *string   `json:"birth"`
	Death    *string   `json:"death"`
}

// Edge — ребро графа. Kind принимает значения EdgeKindParentChild и
// EdgeKindPartner; From/To для partner заданы в порядке возрастания UUID,
// потому что партнёрство ненаправленное.
type Edge struct {
	Kind string    `json:"kind"`
	From uuid.UUID `json:"from"`
	To   uuid.UUID `json:"to"`
}

// Graph — срез графа дерева. Truncated сообщает, что узлов было больше
// MaxGraphNodes и срез обрезан.
type Graph struct {
	Nodes     []Node `json:"nodes"`
	Edges     []Edge `json:"edges"`
	Truncated bool   `json:"truncated"`
}

// RoleLookup — проверка роли пользователя в дереве. В сборке это
// trees.Service; интерфейс позволяет тестировать пакет без таблиц деревьев.
type RoleLookup interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// Service — операции поиска и чтения среза графа.
type Service struct {
	pool   *pgxpool.Pool
	roles  RoleLookup
	policy *privacy.Policy
}

// NewService собирает сервис поверх пула PostgreSQL. roles обязателен: без
// него любая операция вернёт ошибку конфигурации. Политика приватности
// создаётся внутри: сигнатура конструктора не меняется, чтобы сборку API не
// приходилось править.
func NewService(pool *pgxpool.Pool, roles RoleLookup) *Service {
	return &Service{pool: pool, roles: roles, policy: privacy.New()}
}

// Search ищет персоны дерева по имени. Запрос обрезается, пустой запрос —
// ErrValidation; limit по умолчанию DefaultSearchLimit, больше MaxSearchLimit
// подрезается. Для каждой персоны возвращается лучшее совпавшее имя; порядок —
// score по убыванию, затем фамилия и имя. Удалённые персоны не попадают в
// выдачу. Живые персоны скрыты от всех, кроме tree_admin: для остальных
// ролей запрос получает условие privacy.Policy.SQLCondition, а не фильтр в
// памяти — скрытая персона не должна даже участвовать в выдаче.
func (s *Service) Search(ctx context.Context, userID, treeID uuid.UUID, query string, limit int) ([]Hit, error) {
	if err := validateID("пользователя", userID); err != nil {
		return nil, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return nil, err
	}
	normalized, err := normalizeSearchQuery(query)
	if err != nil {
		return nil, err
	}
	limit = normalizeSearchLimit(limit)

	role, err := s.authorizeRole(ctx, userID, treeID, authz.ActionTreeSearch)
	if err != nil {
		return nil, err
	}

	rows, err := s.pool.Query(ctx,
		withPrivacy(searchSQL, s.policy, s.policy.HidesLiving(role), "p"),
		treeID, normalized, likePattern(normalized), limit)
	if err != nil {
		return nil, fmt.Errorf("treeview: поиск по именам: %w", err)
	}
	defer rows.Close()

	hits := make([]Hit, 0, limit)
	for rows.Next() {
		var hit Hit
		if err := rows.Scan(&hit.PersonID, &hit.NameID, &hit.Given, &hit.Surname,
			&hit.Patronymic, &hit.Score); err != nil {
			return nil, fmt.Errorf("treeview: прочитать результат поиска: %w", err)
		}
		hit.Display = formatDisplay(hit.Given, hit.Surname)
		hits = append(hits, hit)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("treeview: поиск по именам: %w", err)
	}
	return hits, nil
}

// Graph возвращает срез графа вокруг centerID: предков до ancestorDepth и
// потомков до descendantDepth, партнёров попавших в срез персон и рёбра между
// выбранными узлами. Глубина 0 допустима (только центр и его партнёры),
// значения больше MaxDepth подрезаются, отрицательные трактуются как
// отсутствующее значение. Несуществующая, удалённая или чужая центральная
// персона даёт ErrNotFound. Живые персоны скрыты от всех, кроме tree_admin:
// условие privacy.Policy.SQLCondition попадает и в обход, и в выборку узлов,
// поэтому живой центр для остальных ролей неотличим от несуществующего и даёт
// ErrNotFound, а живой предок или партнёр не тянет за собой своих
// родственников.
func (s *Service) Graph(ctx context.Context, userID, treeID, centerID uuid.UUID, ancestorDepth, descendantDepth int) (Graph, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Graph{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Graph{}, err
	}
	if err := validateID("центральной персоны", centerID); err != nil {
		return Graph{}, err
	}
	ancestorDepth = normalizeDepth(ancestorDepth)
	descendantDepth = normalizeDepth(descendantDepth)

	role, err := s.authorizeRole(ctx, userID, treeID, authz.ActionTreeGraph)
	if err != nil {
		return Graph{}, err
	}
	hidesLiving := s.policy.HidesLiving(role)

	candidates, err := s.graphCandidates(ctx, treeID, centerID, ancestorDepth, descendantDepth, hidesLiving)
	if err != nil {
		return Graph{}, err
	}
	if len(candidates) == 0 {
		// Пустой обход означает, что центр не принадлежит этому дереву,
		// удалён, не существует или скрыт политикой приватности: снаружи это
		// одно и то же.
		return Graph{}, ErrNotFound
	}

	truncated := len(candidates) > MaxGraphNodes
	if truncated {
		candidates = candidates[:MaxGraphNodes]
	}

	ids := make([]uuid.UUID, len(candidates))
	for i, candidate := range candidates {
		ids[i] = candidate.personID
	}

	details, err := s.loadNodes(ctx, treeID, ids, hidesLiving)
	if err != nil {
		return Graph{}, err
	}

	graph := Graph{
		Nodes:     make([]Node, 0, len(ids)),
		Edges:     make([]Edge, 0),
		Truncated: truncated,
	}
	nodeIDs := make([]uuid.UUID, 0, len(ids))
	for _, candidate := range candidates {
		node, ok := details[candidate.personID]
		if !ok {
			// Персону могли мягко удалить между запросами; срез не должен
			// содержать узел без данных. Ребро на неё тоже не попадёт.
			continue
		}
		graph.Nodes = append(graph.Nodes, node)
		nodeIDs = append(nodeIDs, candidate.personID)
	}
	if len(nodeIDs) == 0 {
		return Graph{}, ErrNotFound
	}

	graph.Edges, err = s.loadEdges(ctx, treeID, nodeIDs)
	if err != nil {
		return Graph{}, err
	}
	return graph, nil
}

// candidate — узел-кандидат с расстоянием от центра. Расстояние нужно, чтобы
// обрезка сохраняла центр и ближайших родственников.
type candidate struct {
	personID uuid.UUID
	distance int
}

// graphCandidates собирает предков, потомков и партнёров персон, попавших в
// обход. Обход ограничен глубиной и лимитом MaxGraphNodes+1: лишняя строка
// нужна только для того, чтобы отличить «ровно лимит» от «больше лимита».
// hidesLiving добавляет условие скрытия живых к каждой ссылке на person в
// рекурсивном CTE: скрытая персона не попадает в срез и не становится мостом
// к своим видимым родственникам.
func (s *Service) graphCandidates(ctx context.Context, treeID, centerID uuid.UUID, ancestorDepth, descendantDepth int, hidesLiving bool) ([]candidate, error) {
	rows, err := s.pool.Query(ctx,
		withPrivacy(graphCandidatesSQL, s.policy, hidesLiving, "p", "parent", "child", "partner"),
		treeID, centerID, ancestorDepth, descendantDepth, MaxGraphNodes+1)
	if err != nil {
		return nil, fmt.Errorf("treeview: обход графа: %w", err)
	}
	defer rows.Close()

	candidates := make([]candidate, 0, MaxGraphNodes+1)
	for rows.Next() {
		var c candidate
		if err := rows.Scan(&c.personID, &c.distance); err != nil {
			return nil, fmt.Errorf("treeview: прочитать узел графа: %w", err)
		}
		candidates = append(candidates, c)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("treeview: обход графа: %w", err)
	}
	return candidates, nil
}

// loadNodes читает краткие данные выбранных персон: имя для показа, пол и
// границы дат рождения и смерти. Карта, а не срез: порядок узлов задаёт обход.
// Условие скрытия живых повторяется и здесь: если персона стала живой между
// обходом и выборкой данных, узел не должен появиться без пары в обходе.
func (s *Service) loadNodes(ctx context.Context, treeID uuid.UUID, ids []uuid.UUID, hidesLiving bool) (map[uuid.UUID]Node, error) {
	rows, err := s.pool.Query(ctx,
		withPrivacy(nodesSQL, s.policy, hidesLiving, "p"), ids, treeID)
	if err != nil {
		return nil, fmt.Errorf("treeview: прочитать узлы графа: %w", err)
	}
	defer rows.Close()

	nodes := make(map[uuid.UUID]Node, len(ids))
	for rows.Next() {
		var (
			node    Node
			given   string
			surname string
			birth   *string
			death   *string
		)
		if err := rows.Scan(&node.PersonID, &node.Sex, &given, &surname, &birth, &death); err != nil {
			return nil, fmt.Errorf("treeview: прочитать узел графа: %w", err)
		}
		node.Display = formatDisplay(given, surname)
		node.Birth = birth
		node.Death = death
		nodes[node.PersonID] = node
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("treeview: прочитать узлы графа: %w", err)
	}
	return nodes, nil
}

// loadEdges читает рёбра между выбранными узлами: parent-child из
// parent_child_link и partner из family_partner. Событий среди рёбер M2 нет.
func (s *Service) loadEdges(ctx context.Context, treeID uuid.UUID, ids []uuid.UUID) ([]Edge, error) {
	rows, err := s.pool.Query(ctx, edgesSQL, treeID, ids)
	if err != nil {
		return nil, fmt.Errorf("treeview: прочитать рёбра графа: %w", err)
	}
	defer rows.Close()

	edges := make([]Edge, 0)
	for rows.Next() {
		var edge Edge
		if err := rows.Scan(&edge.Kind, &edge.From, &edge.To); err != nil {
			return nil, fmt.Errorf("treeview: прочитать ребро графа: %w", err)
		}
		edges = append(edges, edge)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("treeview: прочитать рёбра графа: %w", err)
	}
	return edges, nil
}

// authorizeRole проверяет роль пользователя в дереве и действие матрицы authz,
// возвращая роль: поиску и графу она нужна, чтобы решить, скрывать ли живых.
// Любая ошибка RoleLookup трактуется как недоступное дерево: так чужое дерево
// неотличимо от несуществующего.
func (s *Service) authorizeRole(ctx context.Context, userID, treeID uuid.UUID, action authz.Action) (authz.Role, error) {
	if s.roles == nil {
		return "", errors.New("treeview: RoleLookup не подключён")
	}
	role, err := s.roles.RoleOf(ctx, userID, treeID)
	if err != nil {
		return "", ErrNotFound
	}
	if !authz.Can(role, action) {
		return "", ErrForbidden
	}
	return role, nil
}

// authorize проверяет роль пользователя в дереве и действие матрицы authz.
// Оставлен для вызовов, которым роль после проверки не нужна.
func (s *Service) authorize(ctx context.Context, userID, treeID uuid.UUID, action authz.Action) error {
	_, err := s.authorizeRole(ctx, userID, treeID, action)
	return err
}

// privacyMarker ограничивает место в SQL, куда подставляется условие скрытия
// живых для конкретного алиаса person. Маркер — комментарий SQL, поэтому даже
// забытая подстановка не ломает запрос, а тест проверяет, что маркеров не
// осталось.
func privacyMarker(alias string) string {
	return "/*privacy:" + alias + "*/"
}

// withPrivacy подставляет в запрос условия «живые скрыты» для перечисленных
// алиасов person. Если роль видит живых, маркеры просто удаляются, и запрос
// остаётся прежним. Сами условия берутся из privacy.Policy — единого правила,
// а не дублируются по запросам.
func withPrivacy(query string, policy *privacy.Policy, hidesLiving bool, aliases ...string) string {
	for _, alias := range aliases {
		condition := ""
		if hidesLiving {
			condition = policy.SQLCondition(alias)
		}
		query = strings.ReplaceAll(query, privacyMarker(alias), condition)
	}
	return query
}

// normalizeSearchQuery обрезает запрос, схлопывает пробелы, приводит к нижнему
// регистру и заменяет ё на е — в том же виде, в каком приложение хранит
// person_name.full_text. Пустой запрос — ErrValidation.
func normalizeSearchQuery(raw string) (string, error) {
	query := normalizeSpaces(raw)
	if query == "" {
		return "", fmt.Errorf("%w: пустой поисковый запрос", ErrValidation)
	}
	query = strings.ToLower(query)
	return strings.ReplaceAll(query, "ё", "е"), nil
}

// normalizeSearchLimit приводит лимит поиска к диапазону 1..MaxSearchLimit.
// Нулевое и отрицательное значение означают «не задан».
func normalizeSearchLimit(limit int) int {
	if limit <= 0 {
		return DefaultSearchLimit
	}
	if limit > MaxSearchLimit {
		return MaxSearchLimit
	}
	return limit
}

// normalizeDepth приводит глубину обхода к диапазону 0..MaxDepth.
// Отрицательное значение означает «не задано».
func normalizeDepth(depth int) int {
	if depth < 0 {
		return DefaultDepth
	}
	if depth > MaxDepth {
		return MaxDepth
	}
	return depth
}

// normalizeSpaces схлопывает любые последовательности пробельных символов в
// один пробел и обрезает края.
func normalizeSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// formatDisplay собирает «Имя Фамилия» из непустых частей. Отчество в краткое
// отображение не входит: для карточки графа достаточно имени и фамилии.
func formatDisplay(given, surname string) string {
	parts := make([]string, 0, 2)
	for _, part := range []string{given, surname} {
		if part = normalizeSpaces(part); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, " ")
}

// likePattern строит шаблон ILIKE с экранированием спецсимволов LIKE; в SQL
// он используется вместе с ESCAPE '\'. Запрос уже нормализован.
func likePattern(query string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return "%" + replacer.Replace(query) + "%"
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}

// searchSQL ищет совпадения по всем именам дерева и оставляет лучшее имя
// каждой персоны. Оценка — сходство триграмм плюс небольшой бонус за вхождение
// подстроки, но не больше единицы; так точное вхождение фамилии обгоняет
// дальние триграммные совпадения. Фильтр — ILIKE или порог pg_trgm (%).
// Маркер privacy:p — место условия скрытия живых, подставляемого withPrivacy.
const searchSQL = `
WITH matches AS (
    SELECT n.id AS name_id,
           n.person_id,
           n.given,
           n.surname,
           n.patronymic,
           n.is_preferred,
           LEAST(1.0::float8,
                 similarity(n.full_text, $2)::float8
                 + CASE WHEN n.full_text ILIKE $3 ESCAPE '\' THEN 0.25::float8 ELSE 0::float8 END
           ) AS score
    FROM person_name n
    JOIN person p ON p.id = n.person_id
    WHERE n.tree_id = $1
      AND p.tree_id = $1
      AND p.deleted_at IS NULL
      /*privacy:p*/
      AND n.full_text <> ''
      AND (n.full_text ILIKE $3 ESCAPE '\' OR n.full_text % $2)
),
best AS (
    SELECT DISTINCT ON (person_id)
           person_id,
           name_id,
           coalesce(given, '') AS given,
           coalesce(surname, '') AS surname,
           coalesce(patronymic, '') AS patronymic,
           score
    FROM matches
    ORDER BY person_id, score DESC, is_preferred DESC, surname, given, name_id
)
SELECT person_id, name_id, given, surname, patronymic, score
FROM best
ORDER BY score DESC, surname, given, person_id
LIMIT $4`

// graphCandidatesSQL обходит предков и потомков центра рекурсивно, добавляет
// партнёров всех найденных персон и возвращает ближайшие узлы первыми.
// UNION (а не UNION ALL) в рекурсивной части не даёт обходу размножаться на
// циклах: одна и та же пара (персона, глубина) встречается один раз, а глубина
// ограничена параметром. Партнёры добавляются одним шагом и повторно не
// раскрываются. Маркеры privacy:<алиас> — места условий скрытия живых,
// подставляемых withPrivacy; они стоят у каждой ссылки на person, включая
// центр, поэтому живой центр не даёт обхода вовсе.
const graphCandidatesSQL = `
WITH RECURSIVE
up(person_id, distance) AS (
    SELECT p.id, 0
    FROM person p
    WHERE p.id = $2 AND p.tree_id = $1 AND p.deleted_at IS NULL
      /*privacy:p*/
  UNION
    SELECT l.parent_id, up.distance + 1
    FROM up
    JOIN parent_child_link l
      ON l.child_id = up.person_id
     AND l.tree_id = $1
     AND l.deleted_at IS NULL
    JOIN person parent
      ON parent.id = l.parent_id
     AND parent.tree_id = $1
     AND parent.deleted_at IS NULL
     /*privacy:parent*/
    WHERE up.distance < $3
),
down(person_id, distance) AS (
    SELECT p.id, 0
    FROM person p
    WHERE p.id = $2 AND p.tree_id = $1 AND p.deleted_at IS NULL
      /*privacy:p*/
  UNION
    SELECT l.child_id, down.distance + 1
    FROM down
    JOIN parent_child_link l
      ON l.parent_id = down.person_id
     AND l.tree_id = $1
     AND l.deleted_at IS NULL
    JOIN person child
      ON child.id = l.child_id
     AND child.tree_id = $1
     AND child.deleted_at IS NULL
     /*privacy:child*/
    WHERE down.distance < $4
),
base AS (
    SELECT person_id, min(distance) AS distance
    FROM (
        SELECT person_id, distance FROM up
        UNION ALL
        SELECT person_id, distance FROM down
    ) paths
    GROUP BY person_id
),
partners AS (
    SELECT fp2.person_id, min(base.distance) AS distance
    FROM base
    JOIN family_partner fp1 ON fp1.person_id = base.person_id
    JOIN family_union u
      ON u.id = fp1.union_id
     AND u.tree_id = $1
     AND u.deleted_at IS NULL
    JOIN family_partner fp2 ON fp2.union_id = u.id
    JOIN person partner
      ON partner.id = fp2.person_id
     AND partner.tree_id = $1
     AND partner.deleted_at IS NULL
     /*privacy:partner*/
    GROUP BY fp2.person_id
)
SELECT person_id, min(distance) AS distance
FROM (
    SELECT person_id, distance FROM base
    UNION ALL
    SELECT person_id, distance FROM partners
) all_nodes
GROUP BY person_id
ORDER BY distance, (person_id = $2) DESC, person_id
LIMIT $5`

// nodesSQL читает краткие данные узлов. Предпочтительное имя — первым,
// fallback — самое старое имя персоны. Даты берутся из date_expression только
// того же дерева; NULL остаётся nil. Маркер privacy:p — место условия скрытия
// живых, подставляемого withPrivacy.
const nodesSQL = `
SELECT p.id,
       p.sex,
       coalesce(name.given, ''),
       coalesce(name.surname, ''),
       to_char(birth.earliest_date, 'YYYY-MM-DD'),
       to_char(death.earliest_date, 'YYYY-MM-DD')
FROM person p
LEFT JOIN LATERAL (
    SELECT n.given, n.surname
    FROM person_name n
    WHERE n.person_id = p.id
    ORDER BY n.is_preferred DESC, n.created_at, n.id
    LIMIT 1
) name ON true
LEFT JOIN date_expression birth
       ON birth.id = p.birth_date_id
      AND birth.tree_id = p.tree_id
LEFT JOIN date_expression death
       ON death.id = p.death_date_id
      AND death.tree_id = p.tree_id
WHERE p.id = ANY($1::uuid[])
  AND p.tree_id = $2
  AND p.deleted_at IS NULL
  /*privacy:p*/`

// edgesSQL читает рёбра между выбранными узлами. Пара партнёров встречается
// один раз (a.person_id < b.person_id), даже если у людей несколько союзов;
// ребро parent-child дедуплицируется по паре независимо от вида связи.
const edgesSQL = `
SELECT kind, from_id, to_id
FROM (
    SELECT 'parent-child'::text AS kind,
           l.parent_id AS from_id,
           l.child_id AS to_id
    FROM parent_child_link l
    WHERE l.tree_id = $1
      AND l.deleted_at IS NULL
      AND l.parent_id = ANY($2::uuid[])
      AND l.child_id = ANY($2::uuid[])
    UNION
    SELECT 'partner'::text AS kind,
           a.person_id AS from_id,
           b.person_id AS to_id
    FROM family_partner a
    JOIN family_partner b
      ON b.union_id = a.union_id
     AND b.person_id > a.person_id
    JOIN family_union u
      ON u.id = a.union_id
     AND u.tree_id = $1
     AND u.deleted_at IS NULL
    WHERE a.person_id = ANY($2::uuid[])
      AND b.person_id = ANY($2::uuid[])
) edges
ORDER BY kind, from_id, to_id`
