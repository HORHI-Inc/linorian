package treeview

import (
	"errors"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/person"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/google/uuid"
)

// newPersonWithStatus создаёт персону с заданным статусом жизни. Фикстура
// treeview создаёт всех персон умершими; для проверки приватности нужны
// living и unknown.
func (f *dbFixture) newPersonWithStatus(actor, treeID uuid.UUID, given, surname, status string) person.Person {
	f.t.Helper()
	p, err := f.persons.Create(f.t.Context(), actor, treeID, person.CreateInput{
		Name:         person.NameInput{Given: given, Surname: surname},
		Sex:          "unknown",
		LivingStatus: status,
	})
	if err != nil {
		f.t.Fatalf("создать персону %q %q со статусом %q: %v", given, surname, status, err)
	}
	return p
}

// searchIDs собирает идентификаторы найденных персон.
func searchIDs(hits []Hit) map[uuid.UUID]struct{} {
	ids := make(map[uuid.UUID]struct{}, len(hits))
	for _, hit := range hits {
		ids[hit.PersonID] = struct{}{}
	}
	return ids
}

// roleMembers добавляет по пользователю на каждую роль дерева и возвращает
// пары «роль — пользователь».
func (f *dbFixture) roleMembers(treeID uuid.UUID) []struct {
	role authz.Role
	user uuid.UUID
} {
	f.t.Helper()
	members := []struct {
		role authz.Role
		user uuid.UUID
	}{
		{authz.RoleEditor, f.user()},
		{authz.RoleResearcher, f.user()},
		{authz.RoleViewer, f.user()},
	}
	for _, member := range members {
		f.addMember(treeID, member.user, member.role)
	}
	return members
}

// TestSearchHidesLivingIntegration проверяет, что живые персоны не находятся
// поиском у editor/researcher/viewer, но находятся у tree_admin; умершие и
// персоны с неизвестным статусом видны всем.
func TestSearchHidesLivingIntegration(t *testing.T) {
	f := newDBFixture(t)
	ctx := f.t.Context()
	owner := f.user()

	tree := f.tree(owner, "Приватность поиска")
	members := f.roleMembers(tree.ID)

	living := f.newPersonWithStatus(owner, tree.ID, "Живой", "Романов", "living")
	deceased := f.newPersonWithStatus(owner, tree.ID, "Умерший", "Романов", "deceased")
	unknown := f.newPersonWithStatus(owner, tree.ID, "Неизвестный", "Романов", "unknown")

	t.Run("не-админы не находят живую персону", func(t *testing.T) {
		for _, member := range members {
			hits, err := f.service.Search(ctx, member.user, tree.ID, "романов", MaxSearchLimit)
			if err != nil {
				t.Fatalf("%s: Search: %v", member.role, err)
			}
			ids := searchIDs(hits)
			if _, ok := ids[living.ID]; ok {
				t.Fatalf("%s: живая персона попала в поиск: %+v", member.role, hits)
			}
			if _, ok := ids[deceased.ID]; !ok {
				t.Fatalf("%s: умершая персона не найдена: %+v", member.role, hits)
			}
			if _, ok := ids[unknown.ID]; !ok {
				t.Fatalf("%s: персона с неизвестным статусом не найдена: %+v", member.role, hits)
			}

			// Точный запрос по имени живой персоны тоже не должен ничего найти:
			// скрытая персона не участвует в выдаче вообще.
			hits, err = f.service.Search(ctx, member.user, tree.ID, "живой", MaxSearchLimit)
			if err != nil {
				t.Fatalf("%s: Search по имени живой персоны: %v", member.role, err)
			}
			if len(hits) != 0 {
				t.Fatalf("%s: точный запрос нашёл скрытую персону: %+v", member.role, hits)
			}
		}
	})

	t.Run("tree_admin видит всех", func(t *testing.T) {
		hits, err := f.service.Search(ctx, owner, tree.ID, "романов", MaxSearchLimit)
		if err != nil {
			t.Fatalf("Search: %v", err)
		}
		ids := searchIDs(hits)
		for _, expected := range []struct {
			id   uuid.UUID
			name string
		}{
			{living.ID, "живая"},
			{deceased.ID, "умершая"},
			{unknown.ID, "с неизвестным статусом"},
		} {
			if _, ok := ids[expected.id]; !ok {
				t.Fatalf("tree_admin не нашёл персону %s: %+v", expected.name, hits)
			}
		}
	})
}

// TestGraphHidesLivingIntegration проверяет, что живые персоны не попадают в
// срез графа у editor/researcher/viewer, не служат мостом к своим видимым
// родственникам, а живой центр для них неотличим от несуществующего. Умершие и
// персоны с неизвестным статусом остаются видны, у tree_admin видны все.
func TestGraphHidesLivingIntegration(t *testing.T) {
	f := newDBFixture(t)
	ctx := f.t.Context()
	owner := f.user()

	tree := f.tree(owner, "Приватность графа")
	members := f.roleMembers(tree.ID)

	deceasedGrandpa := f.newPersonWithStatus(owner, tree.ID, "Умерший", "Старший", "deceased")
	livingParent := f.newPersonWithStatus(owner, tree.ID, "Живая", "Мать", "living")
	center := f.newPersonWithStatus(owner, tree.ID, "Центр", "Романов", "deceased")
	livingPartner := f.newPersonWithStatus(owner, tree.ID, "Живой", "Партнёр", "living")
	unknownPartner := f.newPersonWithStatus(owner, tree.ID, "Неизвестный", "Партнёр", "unknown")

	f.link(owner, tree.ID, deceasedGrandpa.ID, livingParent.ID)
	f.link(owner, tree.ID, livingParent.ID, center.ID)
	f.union(owner, tree.ID, center.ID, livingPartner.ID)
	f.union(owner, tree.ID, center.ID, unknownPartner.ID)

	t.Run("живые скрыты, неизвестные видны", func(t *testing.T) {
		for _, member := range members {
			graph, err := f.service.Graph(ctx, member.user, tree.ID, center.ID, 2, 0)
			if err != nil {
				t.Fatalf("%s: Graph: %v", member.role, err)
			}
			ids := nodeIDs(graph)
			for _, hidden := range []struct {
				id   uuid.UUID
				name string
			}{
				{livingParent.ID, "живая мать"},
				{deceasedGrandpa.ID, "умерший дед за живой матерью"},
				{livingPartner.ID, "живой партнёр"},
			} {
				if ids[hidden.id] {
					t.Fatalf("%s: в срезе есть %s: %+v", member.role, hidden.name, graph.Nodes)
				}
			}
			if !ids[center.ID] {
				t.Fatalf("%s: в срезе нет центра: %+v", member.role, graph.Nodes)
			}
			if !ids[unknownPartner.ID] {
				t.Fatalf("%s: партнёр с неизвестным статусом не попал в срез: %+v", member.role, graph.Nodes)
			}
			if hasEdge(graph, EdgeKindPartner, center.ID, livingPartner.ID) {
				t.Fatalf("%s: ребро к живому партнёру осталось: %+v", member.role, graph.Edges)
			}
			if !hasEdge(graph, EdgeKindPartner, center.ID, unknownPartner.ID) {
				t.Fatalf("%s: нет ребра к партнёру с неизвестным статусом: %+v", member.role, graph.Edges)
			}
		}
	})

	t.Run("живой центр — не найдено", func(t *testing.T) {
		for _, member := range members {
			if _, err := f.service.Graph(ctx, member.user, tree.ID, livingParent.ID, 2, 2); !errors.Is(err, ErrNotFound) {
				t.Fatalf("%s: живой центр = %v, хотим ErrNotFound", member.role, err)
			}
		}
	})

	t.Run("tree_admin видит всех", func(t *testing.T) {
		graph, err := f.service.Graph(ctx, owner, tree.ID, center.ID, 2, 0)
		if err != nil {
			t.Fatalf("Graph: %v", err)
		}
		for _, expected := range []struct {
			id   uuid.UUID
			name string
		}{
			{center.ID, "центр"},
			{livingParent.ID, "живая мать"},
			{deceasedGrandpa.ID, "умерший дед"},
			{livingPartner.ID, "живой партнёр"},
			{unknownPartner.ID, "партнёр с неизвестным статусом"},
		} {
			if !hasNode(graph, expected.id) {
				t.Fatalf("tree_admin: в срезе нет персоны %s: %+v", expected.name, graph.Nodes)
			}
		}
		if !hasEdge(graph, EdgeKindParentChild, livingParent.ID, center.ID) ||
			!hasEdge(graph, EdgeKindParentChild, deceasedGrandpa.ID, livingParent.ID) {
			t.Fatalf("tree_admin: нет рёбер родитель–ребёнок: %+v", graph.Edges)
		}
		if !hasEdge(graph, EdgeKindPartner, center.ID, livingPartner.ID) {
			t.Fatalf("tree_admin: нет ребра к живому партнёру: %+v", graph.Edges)
		}

		graph, err = f.service.Graph(ctx, owner, tree.ID, livingParent.ID, 2, 1)
		if err != nil {
			t.Fatalf("Graph вокруг живой персоны: %v", err)
		}
		if !hasNode(graph, livingParent.ID) || !hasNode(graph, deceasedGrandpa.ID) {
			t.Fatalf("tree_admin: живой центр или его предок потерялись: %+v", graph.Nodes)
		}
	})
}
