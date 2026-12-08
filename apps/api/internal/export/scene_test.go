package export

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/treeview"
	"github.com/google/uuid"
)

// findCard возвращает карточку сцены по персоне.
func findCard(t *testing.T, scene Scene, personID uuid.UUID) Card {
	t.Helper()
	for _, card := range scene.Cards {
		if card.PersonID == personID {
			return card
		}
	}
	t.Fatalf("в сцене нет карточки %v", personID)
	return Card{}
}

// onBorder сообщает, лежит ли точка на границе прямоугольника карточки.
func onBorder(card Card, x, y float64) bool {
	const epsilon = 0.01
	insideX := x >= card.X-epsilon && x <= card.X+card.W+epsilon
	insideY := y >= card.Y-epsilon && y <= card.Y+card.H+epsilon
	if !insideX || !insideY {
		return false
	}
	onVertical := math.Abs(x-card.X) < epsilon || math.Abs(x-(card.X+card.W)) < epsilon
	onHorizontal := math.Abs(y-card.Y) < epsilon || math.Abs(y-(card.Y+card.H)) < epsilon
	return onVertical || onHorizontal
}

// TestBuildLayout проверяет раскладку по поколениям: предки слева, потомки
// справа, супруги рядом, карточки фиксированного размера и внутри сцены.
func TestBuildLayout(t *testing.T) {
	roles := &fakeRoles{role: authz.RoleViewer}
	graph := &fakeGraph{graph: sampleGraph()}
	service := NewService(graph, roles)

	scene, err := service.Build(context.Background(), testUser, testTree, testCenter, 2, 2)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !roles.called || roles.userID != testUser || roles.treeID != testTree {
		t.Fatalf("RoleOf получил пользователя %v и дерево %v", roles.userID, roles.treeID)
	}
	if !graph.called || graph.userID != testUser || graph.treeID != testTree || graph.centerID != testCenter {
		t.Fatalf("Graph получил пользователя %v, дерево %v, центр %v", graph.userID, graph.treeID, graph.centerID)
	}
	if graph.up != 2 || graph.down != 2 {
		t.Fatalf("глубины = %d/%d, хотим 2/2", graph.up, graph.down)
	}

	if len(scene.Cards) != 5 {
		t.Fatalf("карточек = %d, хотим 5", len(scene.Cards))
	}
	wantGenerations := map[uuid.UUID]int{
		testFather:  -1,
		testMother:  -1,
		testCenter:  0,
		testPartner: 0,
		testChild:   1,
	}
	for _, card := range scene.Cards {
		if card.W != cardWidth || card.H != cardHeight {
			t.Fatalf("карточка %v имеет размер %.0f×%.0f, хотим %.0f×%.0f",
				card.PersonID, card.W, card.H, cardWidth, cardHeight)
		}
		if want, ok := wantGenerations[card.PersonID]; !ok || card.Generation != want {
			t.Fatalf("поколение %v = %d, хотим %d", card.PersonID, card.Generation, want)
		}
		if card.X < 0 || card.Y < 0 || card.X+card.W > scene.Width || card.Y+card.H > scene.Height {
			t.Fatalf("карточка %v выходит за сцену: %.1f,%.1f %.1f×%.1f при %.1f×%.1f",
				card.PersonID, card.X, card.Y, card.W, card.H, scene.Width, scene.Height)
		}
	}

	father := findCard(t, scene, testFather)
	mother := findCard(t, scene, testMother)
	center := findCard(t, scene, testCenter)
	partner := findCard(t, scene, testPartner)
	child := findCard(t, scene, testChild)

	if father.X != mother.X {
		t.Fatalf("предки в разных колонках: %.1f и %.1f", father.X, mother.X)
	}
	if center.X != partner.X {
		t.Fatalf("супруги в разных колонках: %.1f и %.1f", center.X, partner.X)
	}
	if !(father.X < center.X && center.X < child.X) {
		t.Fatalf("порядок колонок неверный: предки %.1f, центр %.1f, потомок %.1f", father.X, center.X, child.X)
	}
	if distance := math.Abs(center.Y - partner.Y); distance != cardHeight+cardVGap {
		t.Fatalf("супруги не рядом: расстояние по Y = %.1f, хотим %.1f", distance, cardHeight+cardVGap)
	}

	if len(scene.Edges) != 5 {
		t.Fatalf("рёбер = %d, хотим 5", len(scene.Edges))
	}
	parentChild, partnerEdges := 0, 0
	for _, edge := range scene.Edges {
		switch edge.Kind {
		case treeview.EdgeKindParentChild:
			parentChild++
		case treeview.EdgeKindPartner:
			partnerEdges++
		default:
			t.Fatalf("неизвестный вид ребра %q", edge.Kind)
		}
		if !edgeOnScene(scene, edge) {
			t.Fatalf("концы ребра %q не лежат на границах карточек: %+v", edge.Kind, edge)
		}
	}
	if parentChild != 4 || partnerEdges != 1 {
		t.Fatalf("рёбер parent-child/partner = %d/%d, хотим 4/1", parentChild, partnerEdges)
	}

	wantWidth := 2*sceneMargin + 3*cardWidth + 2*cardHGap
	wantHeight := titleBandHeight + 2*sceneMargin + 2*cardHeight + cardVGap
	if scene.Width != wantWidth || scene.Height != wantHeight {
		t.Fatalf("сцена %.1f×%.1f, хотим %.1f×%.1f", scene.Width, scene.Height, wantWidth, wantHeight)
	}
}

// edgeOnScene проверяет, что оба конца ребра лежат на границах карточек.
func edgeOnScene(scene Scene, edge Edge) bool {
	fromOK, toOK := false, false
	for _, card := range scene.Cards {
		if onBorder(card, edge.X1, edge.Y1) {
			fromOK = true
		}
		if onBorder(card, edge.X2, edge.Y2) {
			toOK = true
		}
	}
	return fromOK && toOK
}

// TestBuildSeveralPartners проверяет, что блок поколения с несколькими
// супругами центрируется по фактическому числу карточек, а не по числу групп,
// и не выходит за нижнюю границу сцены.
func TestBuildSeveralPartners(t *testing.T) {
	partners := []uuid.UUID{
		uuid.MustParse("a1111111-1111-1111-1111-111111111111"),
		uuid.MustParse("a2222222-2222-2222-2222-222222222222"),
		uuid.MustParse("a3333333-3333-3333-3333-333333333333"),
	}
	graph := treeview.Graph{
		Nodes: []treeview.Node{
			{PersonID: testCenter, Display: "Иван Романов"},
		},
	}
	for i, partner := range partners {
		graph.Nodes = append(graph.Nodes, treeview.Node{PersonID: partner, Display: fmt.Sprintf("Супруга %d", i+1)})
		graph.Edges = append(graph.Edges, treeview.Edge{Kind: treeview.EdgeKindPartner, From: testCenter, To: partner})
	}
	scene := buildScene(testCenter, graph)
	if len(scene.Cards) != 4 {
		t.Fatalf("карточек = %d, хотим 4", len(scene.Cards))
	}

	contentHeight := 4*cardHeight + 3*cardVGap
	wantHeight := titleBandHeight + 2*sceneMargin + contentHeight
	wantWidth := 2*sceneMargin + cardWidth
	if scene.Width != wantWidth || scene.Height != wantHeight {
		t.Fatalf("сцена %.1f×%.1f, хотим %.1f×%.1f", scene.Width, scene.Height, wantWidth, wantHeight)
	}

	minY, maxBottom := math.Inf(1), math.Inf(-1)
	for _, card := range scene.Cards {
		minY = math.Min(minY, card.Y)
		maxBottom = math.Max(maxBottom, card.Y+card.H)
	}
	if minY != titleBandHeight+sceneMargin {
		t.Fatalf("верх блока = %.1f, хотим %.1f", minY, titleBandHeight+sceneMargin)
	}
	if maxBottom != scene.Height-sceneMargin {
		t.Fatalf("низ блока = %.1f, хотим %.1f (сцена %.1f)", maxBottom, scene.Height-sceneMargin, scene.Height)
	}
}

// TestBuildSubtitles проверяет подписи годов жизни на карточках.
func TestBuildSubtitles(t *testing.T) {
	scene := sampleScene()
	tests := map[uuid.UUID]string{
		testCenter:  "1900-1970",
		testFather:  "род. 1870",
		testMother:  "ум. 1940",
		testPartner: "род. 1905",
		testChild:   "",
	}
	for personID, want := range tests {
		if got := findCard(t, scene, personID).Subtitle; got != want {
			t.Fatalf("подпись %v = %q, хотим %q", personID, got, want)
		}
	}
	if title := findCard(t, scene, testCenter).Title; title != "Иван Романов" {
		t.Fatalf("имя центра = %q", title)
	}
}

// TestBuildDeterministic проверяет, что порядок узлов в ответе провайдера не
// влияет на сцену: два вызова дают одинаковый результат.
func TestBuildDeterministic(t *testing.T) {
	service := NewService(&fakeGraph{graph: sampleGraph()}, &fakeRoles{role: authz.RoleViewer})
	first, err := service.Build(context.Background(), testUser, testTree, testCenter, 2, 2)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	shuffled := sampleGraph()
	shuffled.Nodes[0], shuffled.Nodes[4] = shuffled.Nodes[4], shuffled.Nodes[0]
	service = NewService(&fakeGraph{graph: shuffled}, &fakeRoles{role: authz.RoleViewer})
	second, err := service.Build(context.Background(), testUser, testTree, testCenter, 2, 2)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	if first.Width != second.Width || first.Height != second.Height || len(first.Cards) != len(second.Cards) {
		t.Fatalf("размеры сцены зависят от порядка узлов: %+v и %+v", first, second)
	}
	positions := make(map[uuid.UUID][2]float64, len(first.Cards))
	for _, card := range first.Cards {
		positions[card.PersonID] = [2]float64{card.X, card.Y}
	}
	for _, card := range second.Cards {
		want, ok := positions[card.PersonID]
		if !ok || want != [2]float64{card.X, card.Y} {
			t.Fatalf("позиция %v зависит от порядка узлов: %v и %v", card.PersonID, want, [2]float64{card.X, card.Y})
		}
	}
}

// TestBuildAuthorization проверяет, что сцену получает только участник с
// правом tree.graph, а чужие деревья неотличимы от несуществующих.
func TestBuildAuthorization(t *testing.T) {
	t.Run("участник-просмотрщик", func(t *testing.T) {
		graph := &fakeGraph{graph: sampleGraph()}
		service := NewService(graph, &fakeRoles{role: authz.RoleViewer})
		if _, err := service.Build(context.Background(), testUser, testTree, testCenter, 2, 2); err != nil {
			t.Fatalf("Build: %v", err)
		}
		if !graph.called {
			t.Fatal("граф не запрошен для участника")
		}
	})
	t.Run("неизвестная роль", func(t *testing.T) {
		graph := &fakeGraph{graph: sampleGraph()}
		service := NewService(graph, &fakeRoles{role: authz.Role("guest")})
		if _, err := service.Build(context.Background(), testUser, testTree, testCenter, 2, 2); !errors.Is(err, ErrForbidden) {
			t.Fatalf("err = %v, хотим ErrForbidden", err)
		}
		if graph.called {
			t.Fatal("граф не должен запрашиваться без права")
		}
	})
	t.Run("чужая роль", func(t *testing.T) {
		service := NewService(&fakeGraph{graph: sampleGraph()}, &fakeRoles{err: errors.New("нет участия")})
		if _, err := service.Build(context.Background(), testUser, testTree, testCenter, 2, 2); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, хотим ErrNotFound", err)
		}
	})
	t.Run("роли не подключены", func(t *testing.T) {
		if _, err := NewService(&fakeGraph{graph: sampleGraph()}, nil).
			Build(context.Background(), testUser, testTree, testCenter, 2, 2); err == nil {
			t.Fatal("ожидали ошибку конфигурации без RoleLookup")
		}
	})
}

// TestBuildValidation проверяет обязательные идентификаторы и диапазон глубин.
func TestBuildValidation(t *testing.T) {
	tests := []struct {
		name     string
		userID   uuid.UUID
		treeID   uuid.UUID
		centerID uuid.UUID
	}{
		{"без пользователя", uuid.Nil, testTree, testCenter},
		{"без дерева", testUser, uuid.Nil, testCenter},
		{"без центра", testUser, testTree, uuid.Nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			roles := &fakeRoles{role: authz.RoleViewer}
			graph := &fakeGraph{graph: sampleGraph()}
			_, err := NewService(graph, roles).Build(context.Background(), tt.userID, tt.treeID, tt.centerID, 2, 2)
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("err = %v, хотим ErrValidation", err)
			}
			if roles.called || graph.called {
				t.Fatal("проверки не должны ходить в зависимости")
			}
		})
	}

	t.Run("глубины подрезаются", func(t *testing.T) {
		graph := &fakeGraph{graph: sampleGraph()}
		service := NewService(graph, &fakeRoles{role: authz.RoleViewer})
		if _, err := service.Build(context.Background(), testUser, testTree, testCenter, 9, -1); err != nil {
			t.Fatalf("Build: %v", err)
		}
		if graph.up != treeview.MaxDepth || graph.down != treeview.DefaultDepth {
			t.Fatalf("глубины = %d/%d, хотим %d/%d", graph.up, graph.down, treeview.MaxDepth, treeview.DefaultDepth)
		}
	})
	t.Run("нулевая глубина сохраняется", func(t *testing.T) {
		graph := &fakeGraph{graph: sampleGraph()}
		service := NewService(graph, &fakeRoles{role: authz.RoleViewer})
		if _, err := service.Build(context.Background(), testUser, testTree, testCenter, 0, 0); err != nil {
			t.Fatalf("Build: %v", err)
		}
		if graph.up != 0 || graph.down != 0 {
			t.Fatalf("глубины = %d/%d, хотим 0/0", graph.up, graph.down)
		}
	})
}

// TestBuildGraphErrors проверяет перевод ошибок провайдера графа и пустой срез.
func TestBuildGraphErrors(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want error
	}{
		{"не найдено", treeview.ErrNotFound, ErrNotFound},
		{"запрещено", treeview.ErrForbidden, ErrForbidden},
		{"валидация", treeview.ErrValidation, ErrValidation},
		{"обёрнутая ошибка", fmt.Errorf("обёртка: %w", treeview.ErrNotFound), ErrNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := NewService(&fakeGraph{err: tt.err}, &fakeRoles{role: authz.RoleViewer})
			_, err := service.Build(context.Background(), testUser, testTree, testCenter, 2, 2)
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, хотим %v", err, tt.want)
			}
		})
	}

	t.Run("внутренняя ошибка", func(t *testing.T) {
		service := NewService(&fakeGraph{err: errors.New("база недоступна")}, &fakeRoles{role: authz.RoleViewer})
		_, err := service.Build(context.Background(), testUser, testTree, testCenter, 2, 2)
		if err == nil || errors.Is(err, ErrNotFound) || errors.Is(err, ErrForbidden) || errors.Is(err, ErrValidation) {
			t.Fatalf("внутренняя ошибка не должна маскироваться: %v", err)
		}
	})
	t.Run("пустой граф", func(t *testing.T) {
		service := NewService(&fakeGraph{graph: treeview.Graph{}}, &fakeRoles{role: authz.RoleViewer})
		if _, err := service.Build(context.Background(), testUser, testTree, testCenter, 2, 2); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, хотим ErrNotFound", err)
		}
	})
	t.Run("центра нет в срезе", func(t *testing.T) {
		graph := sampleGraph()
		graph.Nodes = graph.Nodes[1:]
		service := NewService(&fakeGraph{graph: graph}, &fakeRoles{role: authz.RoleViewer})
		if _, err := service.Build(context.Background(), testUser, testTree, testCenter, 2, 2); !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v, хотим ErrNotFound", err)
		}
	})
	t.Run("провайдер не подключён", func(t *testing.T) {
		if _, err := NewService(nil, &fakeRoles{role: authz.RoleViewer}).
			Build(context.Background(), testUser, testTree, testCenter, 2, 2); err == nil {
			t.Fatal("ожидали ошибку конфигурации без GraphProvider")
		}
	})
}

// TestBuildUnknownEdges проверяет, что рёбра на узлы вне среза не попадают в
// сцену и не ломают раскладку.
func TestBuildUnknownEdges(t *testing.T) {
	graph := sampleGraph()
	unknown := uuid.MustParse("88888888-8888-8888-8888-888888888888")
	graph.Edges = append(graph.Edges, treeview.Edge{Kind: treeview.EdgeKindParentChild, From: testChild, To: unknown})
	scene := buildScene(testCenter, graph)
	if len(scene.Edges) != 5 {
		t.Fatalf("рёбер = %d, хотим 5: ребро на узел вне среза не должно попадать в сцену", len(scene.Edges))
	}
	if len(scene.Cards) != 5 {
		t.Fatalf("карточек = %d, хотим 5", len(scene.Cards))
	}
}

// TestEdgeLine проверяет, что линия выходит из центров на границы карточек.
func TestEdgeLine(t *testing.T) {
	t.Run("горизонтально", func(t *testing.T) {
		left := Card{PersonID: testFather, X: 100, Y: 100, W: 180, H: 64}
		right := Card{PersonID: testChild, X: 400, Y: 100, W: 180, H: 64}
		x1, y1, x2, y2 := edgeLine(left, right)
		if x1 != 280 || y1 != 132 || x2 != 400 || y2 != 132 {
			t.Fatalf("линия = %.1f,%.1f → %.1f,%.1f", x1, y1, x2, y2)
		}
	})
	t.Run("вертикально", func(t *testing.T) {
		top := Card{PersonID: testCenter, X: 100, Y: 100, W: 180, H: 64}
		bottom := Card{PersonID: testPartner, X: 100, Y: 300, W: 180, H: 64}
		x1, y1, x2, y2 := edgeLine(top, bottom)
		if x1 != 190 || y1 != 164 || x2 != 190 || y2 != 300 {
			t.Fatalf("линия = %.1f,%.1f → %.1f,%.1f", x1, y1, x2, y2)
		}
	})
	t.Run("совпадающие центры", func(t *testing.T) {
		card := Card{PersonID: testCenter, X: 100, Y: 100, W: 180, H: 64}
		x1, y1, x2, y2 := edgeLine(card, card)
		if x1 != 190 || y1 != 132 || x2 != 190 || y2 != 132 {
			t.Fatalf("линия = %.1f,%.1f → %.1f,%.1f", x1, y1, x2, y2)
		}
	})
}

// TestEmptyScene проверяет минимальную сцену без карточек.
func TestEmptyScene(t *testing.T) {
	scene := EmptyScene()
	if scene.Width <= 0 || scene.Height <= 0 {
		t.Fatalf("размеры пустой сцены = %.1f×%.1f", scene.Width, scene.Height)
	}
	if len(scene.Cards) != 0 || len(scene.Edges) != 0 {
		t.Fatalf("пустая сцена содержит карточки или рёбра: %+v", scene)
	}
}
