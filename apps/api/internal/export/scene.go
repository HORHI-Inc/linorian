// Package export — экспорт сцены дерева LINORIAN в SVG и PDF.
//
// Пакет работает поверх среза графа treeview: Build проверяет роль
// пользователя в дереве (действие authz.ActionTreeGraph), запрашивает граф
// вокруг центральной персоны и раскладывает узлы по поколениям. Предки уходят
// влево от центра, потомки вправо, супруги стоят рядом в одном поколении.
// Карточки имеют фиксированный размер 180×64, рёбра parent-child и partner
// рисуются между границами карточек.
//
// Рендереры не ходят в базу и ничего не фильтруют: они получают готовую сцену.
// Экранирование имён выполняет рендерер (SVG — XML-экранирование, PDF —
// транслитерация), поэтому Build отдаёт имена как есть.
//
// Приватность: пакет не расширяет выдачу. В сцену попадает только то, что
// вернул treeview.Graph, а Graph доступен лишь участнику дерева с правом
// ActionTreeGraph. Чужие и несуществующие деревья неразличимы (ErrNotFound),
// ошибки наружу отдаются без имён и деталей.
//
// Ограничение PDF: используется встроенный core-шрифт Helvetica (Windows-1252,
// без внешних файлов). Кириллица транслитерируется в латиницу, символы вне
// таблицы заменяются на «?». Полная кириллица в PDF потребовала бы внедрения
// TTF-шрифта и появится отдельной задачей; SVG хранит имена в UTF-8.
package export

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/treeview"
	"github.com/google/uuid"
)

// Геометрия сцены в условных пикселях (1 единица сцены = 1 px SVG).
const (
	// cardWidth и cardHeight — фиксированный размер карточки.
	cardWidth  = 180.0
	cardHeight = 64.0
	// cardHGap — горизонтальный зазор между поколениями.
	cardHGap = 72.0
	// cardVGap — вертикальный зазор между карточками одного поколения.
	cardVGap = 28.0
	// sceneMargin — поля сцены по краям.
	sceneMargin = 48.0
	// titleBandHeight — полоса заголовка над карточками.
	titleBandHeight = 64.0
)

// sceneTitle — заголовок сцены. Отдельного имени дерева в срезе графа нет,
// поэтому заголовок постоянный: он не раскрывает данных о дереве.
const sceneTitle = "LINORIAN — дерево"

// Ошибки доменного слоя. HTTP-слой переводит их в коды API, не раскрывая
// существование чужих деревьев и персон.
var (
	// ErrNotFound — дерево или центральная персона не найдены либо недоступны.
	ErrNotFound = errors.New("export: не найдено")
	// ErrForbidden — пользователь видит дерево, но действие ему не разрешено.
	ErrForbidden = errors.New("export: действие запрещено")
	// ErrValidation — некорректные входные данные.
	ErrValidation = errors.New("export: некорректные данные")
)

// Scene — готовая сцена экспорта: размеры, карточки и рёбра. Координаты
// карточек — левый верхний угол, рёбер — концы отрезков между границами
// карточек.
type Scene struct {
	Width  float64
	Height float64
	Cards  []Card
	Edges  []Edge
}

// Card — карточка персоны на сцене.
type Card struct {
	PersonID   uuid.UUID
	X, Y, W, H float64
	Title      string
	Subtitle   string
	Generation int
}

// Edge — ребро сцены. Kind принимает значения treeview.EdgeKindParentChild и
// treeview.EdgeKindPartner; неизвестные виды рендерер рисует как обычную
// линию.
type Edge struct {
	Kind   string
	X1, Y1 float64
	X2, Y2 float64
}

// GraphProvider — источник среза графа. В сборке это treeview.Service;
// интерфейс позволяет тестировать пакет без PostgreSQL.
type GraphProvider interface {
	Graph(ctx context.Context, userID, treeID, centerID uuid.UUID, up, down int) (treeview.Graph, error)
}

// RoleLookup — проверка роли пользователя в дереве. В сборке это trees.Service.
type RoleLookup interface {
	RoleOf(ctx context.Context, userID, treeID uuid.UUID) (authz.Role, error)
}

// Service — сборка сцены экспорта.
type Service struct {
	graph GraphProvider
	roles RoleLookup
}

// NewService собирает сервис экспорта поверх источника графа и проверки ролей.
func NewService(graph GraphProvider, roles RoleLookup) *Service {
	return &Service{graph: graph, roles: roles}
}

// Build проверяет доступ, запрашивает срез графа вокруг centerID и раскладывает
// его в сцену. Глубины приводятся к диапазону 0..treeview.MaxDepth: значения
// больше границы подрезаются, отрицательные означают «не задано» и заменяются
// treeview.DefaultDepth. Пустой граф или отсутствие центра в нём — ErrNotFound.
func (s *Service) Build(ctx context.Context, userID, treeID, centerID uuid.UUID, up, down int) (Scene, error) {
	if err := validateID("пользователя", userID); err != nil {
		return Scene{}, err
	}
	if err := validateID("дерева", treeID); err != nil {
		return Scene{}, err
	}
	if err := validateID("центральной персоны", centerID); err != nil {
		return Scene{}, err
	}
	up = normalizeDepth(up)
	down = normalizeDepth(down)

	if err := s.authorize(ctx, userID, treeID); err != nil {
		return Scene{}, err
	}
	if s.graph == nil {
		return Scene{}, errors.New("export: GraphProvider не подключён")
	}

	graph, err := s.graph.Graph(ctx, userID, treeID, centerID, up, down)
	if err != nil {
		switch {
		case errors.Is(err, treeview.ErrNotFound):
			return Scene{}, ErrNotFound
		case errors.Is(err, treeview.ErrForbidden):
			return Scene{}, ErrForbidden
		case errors.Is(err, treeview.ErrValidation):
			return Scene{}, ErrValidation
		default:
			return Scene{}, fmt.Errorf("export: срез графа: %w", err)
		}
	}
	if len(graph.Nodes) == 0 {
		return Scene{}, ErrNotFound
	}
	centerFound := false
	for _, node := range graph.Nodes {
		if node.PersonID == centerID {
			centerFound = true
			break
		}
	}
	if !centerFound {
		return Scene{}, ErrNotFound
	}

	return buildScene(centerID, graph), nil
}

// authorize проверяет роль пользователя в дереве и действие матрицы authz.
// Любая ошибка RoleLookup трактуется как недоступное дерево: так чужое дерево
// неотличимо от несуществующего.
func (s *Service) authorize(ctx context.Context, userID, treeID uuid.UUID) error {
	if s.roles == nil {
		return errors.New("export: RoleLookup не подключён")
	}
	role, err := s.roles.RoleOf(ctx, userID, treeID)
	if err != nil {
		return ErrNotFound
	}
	if !authz.Can(role, authz.ActionTreeGraph) {
		return ErrForbidden
	}
	return nil
}

// graphEdge — нормализованное ребро графа: оба конца есть среди узлов сцены.
type graphEdge struct {
	kind string
	from uuid.UUID
	to   uuid.UUID
}

// buildScene раскладывает срез графа в сцену. Функция чистая: одинаковый граф
// всегда даёт одинаковую сцену, включая порядок карточек и рёбер.
func buildScene(centerID uuid.UUID, graph treeview.Graph) Scene {
	nodes := make(map[uuid.UUID]treeview.Node, len(graph.Nodes))
	order := make([]uuid.UUID, 0, len(graph.Nodes))
	for _, node := range graph.Nodes {
		if node.PersonID == uuid.Nil {
			continue
		}
		if _, ok := nodes[node.PersonID]; ok {
			continue
		}
		nodes[node.PersonID] = node
		order = append(order, node.PersonID)
	}
	if _, ok := nodes[centerID]; !ok {
		// Центр не попал в срез — это не сцена для экспорта. Build вызывает
		// buildScene только после проверки непустого графа; для прямого вызова
		// в тестах пустая сцена остаётся валидной.
		return EmptyScene()
	}

	edges := normalizeEdges(graph.Edges, nodes)
	generations := assignGenerations(centerID, nodes, edges)
	minGen, maxGen := generationRange(generations)

	unitsByGen := partnerUnitsByGeneration(order, nodes, edges, generations)
	rows := 0
	for _, units := range unitsByGen {
		count := 0
		for _, unit := range units {
			count += len(unit)
		}
		if count > rows {
			rows = count
		}
	}
	if rows == 0 {
		return EmptyScene()
	}

	contentHeight := float64(rows)*cardHeight + float64(rows-1)*cardVGap
	sceneHeight := titleBandHeight + 2*sceneMargin + contentHeight
	columns := maxGen - minGen + 1
	sceneWidth := 2*sceneMargin + float64(columns)*cardWidth + float64(columns-1)*cardHGap

	yByID := make(map[uuid.UUID]float64, len(nodes))
	placeGeneration := func(generation int, units [][]uuid.UUID) {
		count := 0
		for _, unit := range units {
			count += len(unit)
		}
		if count == 0 {
			return
		}
		blockHeight := float64(count)*cardHeight + float64(count-1)*cardVGap
		y := titleBandHeight + sceneMargin + (contentHeight-blockHeight)/2
		for _, unit := range units {
			for _, id := range unit {
				yByID[id] = y
				y += cardHeight + cardVGap
			}
		}
	}

	// Начальная раскладка — по именам и id, затем два прохода уточнения по
	// барицентру соседей: это уменьшает пересечения линий и держит супругов
	// рядом, не делая результат зависимым от порядка узлов в ответе графа.
	neighbors := make(map[uuid.UUID][]uuid.UUID, len(nodes))
	for _, edge := range edges {
		neighbors[edge.from] = append(neighbors[edge.from], edge.to)
		neighbors[edge.to] = append(neighbors[edge.to], edge.from)
	}
	for generation := minGen; generation <= maxGen; generation++ {
		sortUnits(unitsByGen[generation], nil, nil, nodes)
		placeGeneration(generation, unitsByGen[generation])
	}
	for pass := 0; pass < 2; pass++ {
		for generation := minGen; generation <= maxGen; generation++ {
			sortUnits(unitsByGen[generation], neighbors, yByID, nodes)
			placeGeneration(generation, unitsByGen[generation])
		}
	}

	cards := make([]Card, 0, len(order))
	cardByID := make(map[uuid.UUID]Card, len(order))
	for _, id := range order {
		node := nodes[id]
		generation := generations[id]
		card := Card{
			PersonID:   id,
			X:          sceneMargin + float64(generation-minGen)*(cardWidth+cardHGap),
			Y:          yByID[id],
			W:          cardWidth,
			H:          cardHeight,
			Title:      cardTitle(node),
			Subtitle:   cardSubtitle(node),
			Generation: generation,
		}
		cards = append(cards, card)
		cardByID[id] = card
	}

	sceneCards := make([]Edge, 0, len(edges))
	for _, edge := range edges {
		from, okFrom := cardByID[edge.from]
		to, okTo := cardByID[edge.to]
		if !okFrom || !okTo {
			continue
		}
		x1, y1, x2, y2 := edgeLine(from, to)
		sceneCards = append(sceneCards, Edge{Kind: edge.kind, X1: x1, Y1: y1, X2: x2, Y2: y2})
	}

	return Scene{
		Width:  sceneWidth,
		Height: sceneHeight,
		Cards:  cards,
		Edges:  sceneCards,
	}
}

// EmptyScene возвращает сцену без карточек и рёбер с минимальными размерами.
// Рендереры принимают её и выдают валидный документ (пустое дерево).
func EmptyScene() Scene {
	return Scene{
		Width:  2 * sceneMargin,
		Height: titleBandHeight + 2*sceneMargin,
		Cards:  []Card{},
		Edges:  []Edge{},
	}
}

// normalizeEdges оставляет рёбра, оба конца которых есть в срезе, убирает
// петли и дубли. Порядок исходного графа сохраняется.
func normalizeEdges(raw []treeview.Edge, nodes map[uuid.UUID]treeview.Node) []graphEdge {
	edges := make([]graphEdge, 0, len(raw))
	seen := make(map[string]bool, len(raw))
	for _, edge := range raw {
		if edge.From == edge.To {
			continue
		}
		if _, ok := nodes[edge.From]; !ok {
			continue
		}
		if _, ok := nodes[edge.To]; !ok {
			continue
		}
		key := edge.Kind + "|" + edge.From.String() + "|" + edge.To.String()
		if edge.Kind == treeview.EdgeKindPartner && edge.To.String() < edge.From.String() {
			key = edge.Kind + "|" + edge.To.String() + "|" + edge.From.String()
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		edges = append(edges, graphEdge{kind: edge.Kind, from: edge.From, to: edge.To})
	}
	return edges
}

// assignGenerations размечает узлы по поколениям: центр — 0, родитель на
// единицу левее ребёнка, партнёры в одном поколении. Противоречивые
// ограничения (данные с циклом) не перезаписывают уже назначенное поколение.
func assignGenerations(centerID uuid.UUID, nodes map[uuid.UUID]treeview.Node, edges []graphEdge) map[uuid.UUID]int {
	type link struct {
		from  uuid.UUID
		to    uuid.UUID
		delta int
	}
	links := make([]link, 0, len(edges))
	for _, edge := range edges {
		switch edge.kind {
		case treeview.EdgeKindParentChild:
			links = append(links, link{from: edge.from, to: edge.to, delta: 1})
		case treeview.EdgeKindPartner:
			links = append(links, link{from: edge.from, to: edge.to, delta: 0})
		}
	}

	generations := make(map[uuid.UUID]int, len(nodes))
	if _, ok := nodes[centerID]; ok {
		generations[centerID] = 0
	}
	for pass := 0; pass <= len(links); pass++ {
		changed := false
		for _, l := range links {
			fromGen, fromKnown := generations[l.from]
			toGen, toKnown := generations[l.to]
			switch {
			case fromKnown && !toKnown:
				generations[l.to] = fromGen + l.delta
				changed = true
			case toKnown && !fromKnown:
				generations[l.from] = toGen - l.delta
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	for id := range nodes {
		if _, ok := generations[id]; !ok {
			// Узел без связей с центром (партнёр партнёра и подобное) ставим
			// в поколение центра, чтобы он не потерялся на сцене.
			generations[id] = 0
		}
	}
	return generations
}

// generationRange возвращает минимальное и максимальное поколение сцены.
func generationRange(generations map[uuid.UUID]int) (int, int) {
	first := true
	minGen, maxGen := 0, 0
	for _, generation := range generations {
		if first {
			minGen, maxGen = generation, generation
			first = false
			continue
		}
		if generation < minGen {
			minGen = generation
		}
		if generation > maxGen {
			maxGen = generation
		}
	}
	return minGen, maxGen
}

// partnerUnitsByGeneration группирует узлы каждого поколения в блоки: супруги
// попадают в один блок и на сцене стоят рядом. Порядок блоков внутри
// поколения задаёт sortUnits.
func partnerUnitsByGeneration(order []uuid.UUID, nodes map[uuid.UUID]treeview.Node, edges []graphEdge, generations map[uuid.UUID]int) map[int][][]uuid.UUID {
	partners := make(map[uuid.UUID][]uuid.UUID, len(nodes))
	for _, edge := range edges {
		if edge.kind != treeview.EdgeKindPartner {
			continue
		}
		if generations[edge.from] != generations[edge.to] {
			continue
		}
		partners[edge.from] = append(partners[edge.from], edge.to)
		partners[edge.to] = append(partners[edge.to], edge.from)
	}
	for id := range partners {
		sort.Slice(partners[id], func(i, j int) bool {
			return nodeSortKey(nodes[partners[id][i]]) < nodeSortKey(nodes[partners[id][j]])
		})
	}

	byGen := make(map[int][][]uuid.UUID)
	visited := make(map[uuid.UUID]bool, len(order))
	for _, id := range order {
		if visited[id] {
			continue
		}
		generation := generations[id]
		unit := make([]uuid.UUID, 0, 2)
		queue := []uuid.UUID{id}
		visited[id] = true
		for len(queue) > 0 {
			current := queue[0]
			queue = queue[1:]
			unit = append(unit, current)
			for _, partner := range partners[current] {
				if visited[partner] {
					continue
				}
				visited[partner] = true
				queue = append(queue, partner)
			}
		}
		sort.Slice(unit, func(i, j int) bool {
			return nodeSortKey(nodes[unit[i]]) < nodeSortKey(nodes[unit[j]])
		})
		byGen[generation] = append(byGen[generation], unit)
	}
	return byGen
}

// sortUnits упорядочивает блоки поколения по барицентру уже разложенных
// соседей. neighbors == nil — начальный проход, блоки сортируются по именам.
func sortUnits(units [][]uuid.UUID, neighbors map[uuid.UUID][]uuid.UUID, yByID map[uuid.UUID]float64, nodes map[uuid.UUID]treeview.Node) {
	type unitKey struct {
		barycenter float64
		known      bool
		name       string
	}
	type sortableUnit struct {
		unit []uuid.UUID
		key  unitKey
	}
	sorted := make([]sortableUnit, len(units))
	for i, unit := range units {
		key := unitKey{name: nodeSortKey(nodes[unit[0]])}
		if neighbors != nil {
			member := make(map[uuid.UUID]bool, len(unit))
			for _, id := range unit {
				member[id] = true
			}
			sum, count := 0.0, 0
			for _, id := range unit {
				for _, neighbor := range neighbors[id] {
					if member[neighbor] {
						continue
					}
					if y, ok := yByID[neighbor]; ok {
						sum += y + cardHeight/2
						count++
					}
				}
			}
			if count > 0 {
				key.barycenter, key.known = sum/float64(count), true
			}
		}
		sorted[i] = sortableUnit{unit: unit, key: key}
	}
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i].key, sorted[j].key
		if a.known != b.known {
			return a.known
		}
		if a.known && a.barycenter != b.barycenter {
			return a.barycenter < b.barycenter
		}
		return a.name < b.name
	})
	for i := range sorted {
		units[i] = sorted[i].unit
	}
}

// nodeSortKey — стабильный ключ сортировки: имя для показа, затем UUID.
func nodeSortKey(node treeview.Node) string {
	title := cardTitle(node)
	return title + "\x00" + node.PersonID.String()
}

// cardTitle возвращает подпись карточки. Пустое имя показывается явно, чтобы
// карточка не оставалась без текста.
func cardTitle(node treeview.Node) string {
	title := strings.Join(strings.Fields(node.Display), " ")
	if title == "" {
		return "Без имени"
	}
	return title
}

// cardSubtitle собирает годы жизни: «1900-1918» при обеих датах, «род. 1900»
// или «ум. 1918» при одной. Даты приходят ISO-строками YYYY-MM-DD.
func cardSubtitle(node treeview.Node) string {
	birth := yearOf(node.Birth)
	death := yearOf(node.Death)
	switch {
	case birth != "" && death != "":
		return birth + "-" + death
	case birth != "":
		return "род. " + birth
	case death != "":
		return "ум. " + death
	default:
		return ""
	}
}

// yearOf берёт год из ISO-даты. Неполная или кривая дата даёт пустую строку:
// карточка показывает только то, что удалось разобрать.
func yearOf(raw *string) string {
	if raw == nil {
		return ""
	}
	value := strings.TrimSpace(*raw)
	if len(value) < 4 {
		return ""
	}
	year := value[:4]
	for _, r := range year {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return year
}

// edgeLine проводит отрезок между границами двух карточек: концы лежат на
// прямоугольниках, а не в центрах, чтобы линия не заходила под карточку.
func edgeLine(from, to Card) (x1, y1, x2, y2 float64) {
	fromX, fromY := from.X+from.W/2, from.Y+from.H/2
	toX, toY := to.X+to.W/2, to.Y+to.H/2
	dx, dy := toX-fromX, toY-fromY
	if dx == 0 && dy == 0 {
		return fromX, fromY, toX, toY
	}
	x1, y1 = rectExit(from, dx, dy)
	x2, y2 = rectExit(to, -dx, -dy)
	return x1, y1, x2, y2
}

// rectExit возвращает точку на границе карточки на луче из её центра в
// направлении (dx, dy).
func rectExit(card Card, dx, dy float64) (float64, float64) {
	centerX, centerY := card.X+card.W/2, card.Y+card.H/2
	tx, ty := math.Inf(1), math.Inf(1)
	if dx != 0 {
		tx = (card.W / 2) / math.Abs(dx)
	}
	if dy != 0 {
		ty = (card.H / 2) / math.Abs(dy)
	}
	t := math.Min(tx, ty)
	if math.IsInf(t, 1) {
		return centerX, centerY
	}
	return centerX + dx*t, centerY + dy*t
}

// normalizeDepth приводит глубину к диапазону 0..treeview.MaxDepth.
// Отрицательное значение означает «не задано».
func normalizeDepth(depth int) int {
	if depth < 0 {
		return treeview.DefaultDepth
	}
	if depth > treeview.MaxDepth {
		return treeview.MaxDepth
	}
	return depth
}

// validateID проверяет, что идентификатор не нулевой.
func validateID(what string, id uuid.UUID) error {
	if id == uuid.Nil {
		return fmt.Errorf("%w: пустой идентификатор %s", ErrValidation, what)
	}
	return nil
}
