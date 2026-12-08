package treeview

import (
	"errors"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/family"
	"github.com/HORHI-Inc/linorian/apps/api/internal/person"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/google/uuid"
)

// romanovFamily — фикстура для среза графа:
//
//	Иван ═ Мария          (дед и бабушка)
//	         │
//	      Алексей ═ Елена, Ольга
//	         │
//	        Пётр
//	         │
//	       Павел
type romanovFamily struct {
	grandpa, grandma person.Person
	dad, mom         person.Person
	spouse2          person.Person
	child            person.Person
	grandchild       person.Person
}

// buildRomanovFamily создаёт персон, союзы и связи в заданном дереве.
func (f *dbFixture) buildRomanovFamily(actor, treeID uuid.UUID) romanovFamily {
	f.t.Helper()
	var familyTree romanovFamily
	familyTree.grandpa = f.newPersonSex(actor, treeID, "Иван", "Романов", "male")
	familyTree.grandma = f.newPersonSex(actor, treeID, "Мария", "Романова", "female")
	familyTree.dad = f.newPersonSex(actor, treeID, "Алексей", "Романов", "male")
	familyTree.mom = f.newPersonSex(actor, treeID, "Елена", "Романова", "female")
	familyTree.spouse2 = f.newPersonSex(actor, treeID, "Ольга", "Романова", "female")
	familyTree.child = f.newPersonSex(actor, treeID, "Пётр", "Романов", "male")
	familyTree.grandchild = f.newPersonSex(actor, treeID, "Павел", "Романов", "male")

	f.union(actor, treeID, familyTree.grandpa.ID, familyTree.grandma.ID)
	f.union(actor, treeID, familyTree.dad.ID, familyTree.mom.ID)
	f.union(actor, treeID, familyTree.dad.ID, familyTree.spouse2.ID)

	f.link(actor, treeID, familyTree.grandpa.ID, familyTree.dad.ID)
	f.link(actor, treeID, familyTree.grandma.ID, familyTree.dad.ID)
	f.link(actor, treeID, familyTree.dad.ID, familyTree.child.ID)
	f.link(actor, treeID, familyTree.mom.ID, familyTree.child.ID)
	f.link(actor, treeID, familyTree.child.ID, familyTree.grandchild.ID)
	return familyTree
}

// setPersonDates записывает даты рождения и смерти через date_expression и
// привязывает их к персоне.
func (f *dbFixture) setPersonDates(personID, treeID uuid.UUID, birth, death string) {
	f.t.Helper()
	ctx := f.t.Context()
	set := func(column, raw string) {
		if raw == "" {
			return
		}
		var dateID uuid.UUID
		err := f.pool.QueryRow(ctx, `
INSERT INTO date_expression
       (tree_id, raw_text, calendar, precision, qualifier, earliest_date, latest_date)
VALUES ($1, $2::text, 'gregorian', 'day', 'exact', ($2::text)::date, ($2::text)::date)
RETURNING id`, treeID, raw).Scan(&dateID)
		if err != nil {
			f.t.Fatalf("создать дату %q: %v", raw, err)
		}
		if _, err := f.pool.Exec(ctx,
			`UPDATE person SET `+column+` = $2 WHERE id = $1`, personID, dateID); err != nil {
			f.t.Fatalf("привязать дату %q: %v", raw, err)
		}
	}
	set("birth_date_id", birth)
	set("death_date_id", death)
}

// findNode ищет узел по идентификатору персоны.
func findNode(graph Graph, id uuid.UUID) (Node, bool) {
	for _, node := range graph.Nodes {
		if node.PersonID == id {
			return node, true
		}
	}
	return Node{}, false
}

// TestGraphSliceIntegration проверяет срез вокруг центра: предков, потомков,
// партнёров, рёбра, глубины и краткие данные узлов.
func TestGraphSliceIntegration(t *testing.T) {
	f := newDBFixture(t)
	ctx := f.t.Context()
	owner := f.user()
	viewer := f.user()
	stranger := f.user()

	tree := f.tree(owner, "Граф")
	f.addMember(tree.ID, viewer, authz.RoleViewer)

	rf := f.buildRomanovFamily(owner, tree.ID)
	f.setPersonDates(rf.grandpa.ID, tree.ID, "1900-01-02", "1970-03-04")

	t.Run("срез 1 вверх и 1 вниз", func(t *testing.T) {
		graph, err := f.service.Graph(ctx, viewer, tree.ID, rf.dad.ID, 1, 1)
		if err != nil {
			t.Fatalf("Graph: %v", err)
		}
		if graph.Truncated {
			t.Fatal("truncated = true, хотим false")
		}
		for _, expected := range []struct {
			id    uuid.UUID
			label string
		}{
			{rf.dad.ID, "отец"},
			{rf.mom.ID, "мать"},
			{rf.spouse2.ID, "вторая жена"},
			{rf.grandpa.ID, "дед"},
			{rf.grandma.ID, "бабушка"},
			{rf.child.ID, "сын"},
		} {
			if !hasNode(graph, expected.id) {
				t.Fatalf("в срезе нет персоны %s (%v)", expected.label, expected.id)
			}
		}
		if hasNode(graph, rf.grandchild.ID) {
			t.Fatal("правнук попал в срез глубины 1")
		}
		if len(graph.Nodes) != 6 {
			t.Fatalf("узлов = %d, хотим 6: %+v", len(graph.Nodes), graph.Nodes)
		}
		if graph.Nodes[0].PersonID != rf.dad.ID {
			t.Fatalf("первый узел = %v, хотим центр %v", graph.Nodes[0].PersonID, rf.dad.ID)
		}

		if !hasEdge(graph, EdgeKindParentChild, rf.grandpa.ID, rf.dad.ID) ||
			!hasEdge(graph, EdgeKindParentChild, rf.grandma.ID, rf.dad.ID) ||
			!hasEdge(graph, EdgeKindParentChild, rf.dad.ID, rf.child.ID) ||
			!hasEdge(graph, EdgeKindParentChild, rf.mom.ID, rf.child.ID) {
			t.Fatalf("не хватает рёбер родитель–ребёнок: %+v", graph.Edges)
		}
		if !hasEdge(graph, EdgeKindPartner, rf.grandpa.ID, rf.grandma.ID) ||
			!hasEdge(graph, EdgeKindPartner, rf.dad.ID, rf.mom.ID) ||
			!hasEdge(graph, EdgeKindPartner, rf.dad.ID, rf.spouse2.ID) {
			t.Fatalf("не хватает партнёрских рёбер: %+v", graph.Edges)
		}
		if len(graph.Edges) != 7 {
			t.Fatalf("рёбер = %d, хотим 7: %+v", len(graph.Edges), graph.Edges)
		}
		for _, edge := range graph.Edges {
			if edge.Kind != EdgeKindParentChild && edge.Kind != EdgeKindPartner {
				t.Fatalf("неизвестный вид ребра %q", edge.Kind)
			}
			if !hasNode(graph, edge.From) || !hasNode(graph, edge.To) {
				t.Fatalf("ребро выходит за узлы среза: %+v", edge)
			}
		}

		grandpa, ok := findNode(graph, rf.grandpa.ID)
		if !ok {
			t.Fatal("нет узла деда")
		}
		if grandpa.Display != "Иван Романов" || grandpa.Sex != "male" {
			t.Fatalf("узел деда = %+v", grandpa)
		}
		if grandpa.Birth == nil || *grandpa.Birth != "1900-01-02" {
			t.Fatalf("birth = %v, хотим 1900-01-02", grandpa.Birth)
		}
		if grandpa.Death == nil || *grandpa.Death != "1970-03-04" {
			t.Fatalf("death = %v, хотим 1970-03-04", grandpa.Death)
		}
		dad, ok := findNode(graph, rf.dad.ID)
		if !ok {
			t.Fatal("нет узла отца")
		}
		if dad.Birth != nil || dad.Death != nil {
			t.Fatalf("у персоны без дат birth/death = %v/%v, хотим nil", dad.Birth, dad.Death)
		}
	})

	t.Run("глубина 0", func(t *testing.T) {
		graph, err := f.service.Graph(ctx, owner, tree.ID, rf.dad.ID, 0, 0)
		if err != nil {
			t.Fatalf("Graph: %v", err)
		}
		ids := nodeIDs(graph)
		if len(ids) != 3 || !ids[rf.dad.ID] || !ids[rf.mom.ID] || !ids[rf.spouse2.ID] {
			t.Fatalf("узлы глубины 0 = %+v, хотим центр и двух партнёров", graph.Nodes)
		}
		if len(graph.Edges) != 2 || edgeKindCount(graph, EdgeKindPartner) != 2 {
			t.Fatalf("рёбра глубины 0 = %+v, хотим два partner", graph.Edges)
		}
	})

	t.Run("большая глубина подрезается", func(t *testing.T) {
		graph, err := f.service.Graph(ctx, owner, tree.ID, rf.dad.ID, 99, 99)
		if err != nil {
			t.Fatalf("Graph: %v", err)
		}
		if graph.Truncated {
			t.Fatal("truncated = true на маленьком дереве")
		}
		if !hasNode(graph, rf.grandchild.ID) {
			t.Fatal("при большой глубине не найден правнук")
		}
		if len(graph.Nodes) != 7 {
			t.Fatalf("узлов = %d, хотим 7", len(graph.Nodes))
		}
	})

	t.Run("отрицательная глубина — по умолчанию", func(t *testing.T) {
		graph, err := f.service.Graph(ctx, owner, tree.ID, rf.dad.ID, -1, -1)
		if err != nil {
			t.Fatalf("Graph: %v", err)
		}
		if !hasNode(graph, rf.grandchild.ID) || !hasNode(graph, rf.grandpa.ID) {
			t.Fatalf("глубина по умолчанию не покрывает родственников: %+v", graph.Nodes)
		}
	})

	t.Run("права и чужой центр", func(t *testing.T) {
		if _, err := f.service.Graph(ctx, stranger, tree.ID, rf.dad.ID, 1, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("чужая роль = %v, хотим ErrNotFound", err)
		}
		if _, err := f.service.Graph(ctx, owner, tree.ID, uuid.New(), 1, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("несуществующий центр = %v, хотим ErrNotFound", err)
		}
		other := f.tree(owner, "Другое")
		foreign := f.newPerson(owner, other.ID, "Чужой", "Романов")
		if _, err := f.service.Graph(ctx, owner, tree.ID, foreign.ID, 1, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("чужой центр = %v, хотим ErrNotFound", err)
		}
		if _, err := f.service.Graph(ctx, owner, other.ID, rf.dad.ID, 1, 1); !errors.Is(err, ErrNotFound) {
			t.Fatalf("центр из другого дерева = %v, хотим ErrNotFound", err)
		}
	})
}

// TestGraphIsolationIntegration проверяет, что связи и партнёры из другого
// дерева не попадают в срез, даже если в базе есть повреждённая кросс-ссылка.
func TestGraphIsolationIntegration(t *testing.T) {
	f := newDBFixture(t)
	ctx := f.t.Context()
	owner := f.user()

	tree := f.tree(owner, "Свои")
	other := f.tree(owner, "Чужие")
	center := f.newPerson(owner, tree.ID, "Иван", "Романов")
	ownChild := f.newPerson(owner, tree.ID, "Пётр", "Романов")
	foreign := f.newPerson(owner, other.ID, "Чужой", "Романов")
	f.link(owner, tree.ID, center.ID, ownChild.ID)

	// Повреждённые данные: связь и партнёрство, ведущие в другое дерево.
	// Доменный сервис такого не создаёт, но чтение графа обязано отфильтровать.
	if _, err := f.pool.Exec(ctx, `
INSERT INTO parent_child_link (tree_id, parent_id, child_id, kind, certainty)
VALUES ($1, $2, $3, 'biological', 'unknown')`, tree.ID, center.ID, foreign.ID); err != nil {
		t.Fatalf("создать кросс-ссылку: %v", err)
	}
	union := f.union(owner, tree.ID, center.ID, ownChild.ID)
	if _, err := f.pool.Exec(ctx, `
INSERT INTO family_partner (union_id, person_id, role) VALUES ($1, $2, 'unknown')`,
		union.ID, foreign.ID); err != nil {
		t.Fatalf("создать кросс-партнёра: %v", err)
	}

	graph, err := f.service.Graph(ctx, owner, tree.ID, center.ID, 1, 1)
	if err != nil {
		t.Fatalf("Graph: %v", err)
	}
	if hasNode(graph, foreign.ID) {
		t.Fatalf("персона другого дерева попала в срез: %+v", graph.Nodes)
	}
	for _, edge := range graph.Edges {
		if edge.From == foreign.ID || edge.To == foreign.ID {
			t.Fatalf("ребро в другое дерево: %+v", edge)
		}
	}
	if !hasNode(graph, center.ID) || !hasNode(graph, ownChild.ID) {
		t.Fatalf("свои персоны потерялись: %+v", graph.Nodes)
	}
	if len(graph.Nodes) != 2 {
		t.Fatalf("узлов = %d, хотим 2: %+v", len(graph.Nodes), graph.Nodes)
	}
}

// TestGraphCyclesIntegration проверяет, что цикл связей не ломает обход и не
// размножает узлы.
func TestGraphCyclesIntegration(t *testing.T) {
	f := newDBFixture(t)
	ctx := f.t.Context()
	owner := f.user()
	tree := f.tree(owner, "Цикл")

	a := f.newPerson(owner, tree.ID, "Анна", "Романова")
	b := f.newPerson(owner, tree.ID, "Борис", "Романов")
	f.link(owner, tree.ID, a.ID, b.ID)
	f.link(owner, tree.ID, b.ID, a.ID)

	graph, err := f.service.Graph(ctx, owner, tree.ID, a.ID, 5, 5)
	if err != nil {
		t.Fatalf("Graph: %v", err)
	}
	if len(graph.Nodes) != 2 || !hasNode(graph, a.ID) || !hasNode(graph, b.ID) {
		t.Fatalf("узлы цикла = %+v, хотим ровно две персоны", graph.Nodes)
	}
	if graph.Truncated {
		t.Fatal("truncated = true на цикле")
	}
	if edgeKindCount(graph, EdgeKindParentChild) != 2 {
		t.Fatalf("рёбер = %+v, хотим две связи в обе стороны", graph.Edges)
	}

	// Глубина 0 в цикле не должна подтягивать вторую персону.
	graph, err = f.service.Graph(ctx, owner, tree.ID, a.ID, 0, 0)
	if err != nil {
		t.Fatalf("Graph depth 0: %v", err)
	}
	if len(graph.Nodes) != 1 || len(graph.Edges) != 0 {
		t.Fatalf("глубина 0 на цикле = %+v, %+v", graph.Nodes, graph.Edges)
	}
}

// TestGraphDeletedIntegration проверяет, что мягко удалённые персоны, связи и
// союзы не попадают в срез.
func TestGraphDeletedIntegration(t *testing.T) {
	f := newDBFixture(t)
	ctx := f.t.Context()
	owner := f.user()
	tree := f.tree(owner, "Удаления")

	center := f.newPerson(owner, tree.ID, "Иван", "Романов")
	parent := f.newPerson(owner, tree.ID, "Алексей", "Романов")
	partner := f.newPerson(owner, tree.ID, "Мария", "Романова")
	f.union(owner, tree.ID, center.ID, partner.ID)
	link, err := f.family.CreateLink(ctx, owner, tree.ID, family.LinkInput{
		ParentID: parent.ID, ChildID: center.ID, Kind: "biological", Certainty: "confirmed",
	})
	if err != nil {
		t.Fatalf("создать связь: %v", err)
	}

	graph, err := f.service.Graph(ctx, owner, tree.ID, center.ID, 1, 1)
	if err != nil {
		t.Fatalf("Graph: %v", err)
	}
	if !hasNode(graph, parent.ID) || !hasNode(graph, partner.ID) {
		t.Fatalf("до удаления нет родственников: %+v", graph.Nodes)
	}

	if err := f.persons.Delete(ctx, owner, partner.ID); err != nil {
		t.Fatalf("удалить партнёра: %v", err)
	}
	graph, err = f.service.Graph(ctx, owner, tree.ID, center.ID, 1, 1)
	if err != nil {
		t.Fatalf("Graph после удаления партнёра: %v", err)
	}
	if hasNode(graph, partner.ID) {
		t.Fatal("удалённый партнёр попал в срез")
	}
	if hasEdge(graph, EdgeKindPartner, center.ID, partner.ID) {
		t.Fatal("ребро к удалённому партнёру осталось")
	}

	if err := f.family.DeleteLink(ctx, owner, link.ID); err != nil {
		t.Fatalf("удалить связь: %v", err)
	}
	graph, err = f.service.Graph(ctx, owner, tree.ID, center.ID, 1, 1)
	if err != nil {
		t.Fatalf("Graph после удаления связи: %v", err)
	}
	if hasNode(graph, parent.ID) {
		t.Fatal("родитель по удалённой связи попал в срез")
	}
	if len(graph.Nodes) != 1 {
		t.Fatalf("узлов = %d, хотим только центр: %+v", len(graph.Nodes), graph.Nodes)
	}

	if err := f.persons.Delete(ctx, owner, center.ID); err != nil {
		t.Fatalf("удалить центр: %v", err)
	}
	if _, err := f.service.Graph(ctx, owner, tree.ID, center.ID, 1, 1); !errors.Is(err, ErrNotFound) {
		t.Fatalf("удалённый центр = %v, хотим ErrNotFound", err)
	}

	// Отдельная проверка удалённого союза: партнёр остаётся живой персоной,
	// но без союза в срез не попадает.
	otherCenter := f.newPerson(owner, tree.ID, "Пётр", "Романов")
	otherPartner := f.newPerson(owner, tree.ID, "Ольга", "Романова")
	otherUnion := f.union(owner, tree.ID, otherCenter.ID, otherPartner.ID)
	graph, err = f.service.Graph(ctx, owner, tree.ID, otherCenter.ID, 0, 0)
	if err != nil {
		t.Fatalf("Graph: %v", err)
	}
	if len(graph.Nodes) != 2 || !hasEdge(graph, EdgeKindPartner, otherCenter.ID, otherPartner.ID) {
		t.Fatalf("союз не отражён в графе: %+v, %+v", graph.Nodes, graph.Edges)
	}
	if err := f.family.DeleteUnion(ctx, owner, otherUnion.ID); err != nil {
		t.Fatalf("удалить союз: %v", err)
	}
	graph, err = f.service.Graph(ctx, owner, tree.ID, otherCenter.ID, 0, 0)
	if err != nil {
		t.Fatalf("Graph после удаления союза: %v", err)
	}
	if len(graph.Nodes) != 1 || hasNode(graph, otherPartner.ID) || len(graph.Edges) != 0 {
		t.Fatalf("удалённый союз остался в графе: %+v, %+v", graph.Nodes, graph.Edges)
	}
}

// TestGraphTruncatedIntegration проверяет лимит узлов: 501 ребёнок даёт
// усечённый срез из 500 узлов и Truncated=true.
func TestGraphTruncatedIntegration(t *testing.T) {
	f := newDBFixture(t)
	ctx := f.t.Context()
	owner := f.user()
	tree := f.tree(owner, "Лимит")

	center := f.newPerson(owner, tree.ID, "Иван", "Романов")
	children := f.bulkChildren(tree.ID, center.ID, MaxGraphNodes+1)

	graph, err := f.service.Graph(ctx, owner, tree.ID, center.ID, 0, 1)
	if err != nil {
		t.Fatalf("Graph: %v", err)
	}
	if !graph.Truncated {
		t.Fatal("truncated = false, хотим true при 501 ребёнке")
	}
	if len(graph.Nodes) != MaxGraphNodes {
		t.Fatalf("узлов = %d, хотим %d", len(graph.Nodes), MaxGraphNodes)
	}
	if graph.Nodes[0].PersonID != center.ID {
		t.Fatal("центр потерялся при обрезке")
	}
	if edgeKindCount(graph, EdgeKindParentChild) != MaxGraphNodes-1 {
		t.Fatalf("рёбер parent-child = %d, хотим %d",
			edgeKindCount(graph, EdgeKindParentChild), MaxGraphNodes-1)
	}
	if len(children) != MaxGraphNodes+1 {
		t.Fatalf("создано детей = %d", len(children))
	}

	// Глубина 0 не тянет детей: 501 потомок не мешает вернуть только центр.
	graph, err = f.service.Graph(ctx, owner, tree.ID, center.ID, 0, 0)
	if err != nil {
		t.Fatalf("Graph depth 0: %v", err)
	}
	if graph.Truncated || len(graph.Nodes) != 1 || len(graph.Edges) != 0 {
		t.Fatalf("глубина 0: truncated=%v, nodes=%d, edges=%d",
			graph.Truncated, len(graph.Nodes), len(graph.Edges))
	}
}

// bulkChildren создаёт count персон-детей и связывает их с родителем.
func (f *dbFixture) bulkChildren(treeID, parentID uuid.UUID, count int) []uuid.UUID {
	f.t.Helper()
	ctx := f.t.Context()

	rows, err := f.pool.Query(ctx, `
WITH inserted AS (
    INSERT INTO person (tree_id, sex)
    SELECT $1, 'unknown' FROM generate_series(1, $2)
    RETURNING id
)
INSERT INTO person_name
       (tree_id, person_id, kind, given, surname, is_preferred, full_text)
SELECT $1, id, 'birth', 'Ребёнок', 'Массовый', true, 'ребенок массовый'
FROM inserted
RETURNING person_id`, treeID, count)
	if err != nil {
		f.t.Fatalf("создать детей: %v", err)
	}
	ids := make([]uuid.UUID, 0, count)
	for rows.Next() {
		var id uuid.UUID
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			f.t.Fatalf("прочитать ребёнка: %v", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		f.t.Fatalf("создать детей: %v", err)
	}
	rows.Close()
	if len(ids) != count {
		f.t.Fatalf("создано детей = %d, хотим %d", len(ids), count)
	}

	if _, err := f.pool.Exec(ctx, `
INSERT INTO parent_child_link (tree_id, parent_id, child_id, kind, certainty)
SELECT $1, $2, person_id, 'biological', 'unknown'
FROM person_name
WHERE person_id = ANY($3::uuid[])`, treeID, parentID, ids); err != nil {
		f.t.Fatalf("связать детей с родителем: %v", err)
	}
	return ids
}
