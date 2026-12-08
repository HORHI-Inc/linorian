package export

import (
	"context"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/treeview"
	"github.com/google/uuid"
)

// Общие идентификаторы тестов; конкретные значения не важны, важна
// воспроизводимость.
var (
	testUser    = uuid.MustParse("11111111-1111-1111-1111-111111111111")
	testTree    = uuid.MustParse("22222222-2222-2222-2222-222222222222")
	testCenter  = uuid.MustParse("33333333-3333-3333-3333-333333333333")
	testFather  = uuid.MustParse("44444444-4444-4444-4444-444444444444")
	testMother  = uuid.MustParse("55555555-5555-5555-5555-555555555555")
	testPartner = uuid.MustParse("66666666-6666-6666-6666-666666666666")
	testChild   = uuid.MustParse("77777777-7777-7777-7777-777777777777")
)

// fakeRoles подменяет проверку ролей и запоминает аргументы.
type fakeRoles struct {
	role authz.Role
	err  error

	called bool
	userID uuid.UUID
	treeID uuid.UUID
}

func (f *fakeRoles) RoleOf(_ context.Context, userID, treeID uuid.UUID) (authz.Role, error) {
	f.called = true
	f.userID = userID
	f.treeID = treeID
	return f.role, f.err
}

// fakeGraph подменяет treeview.Service и запоминает аргументы запроса.
type fakeGraph struct {
	graph treeview.Graph
	err   error

	called   bool
	userID   uuid.UUID
	treeID   uuid.UUID
	centerID uuid.UUID
	up       int
	down     int
}

func (f *fakeGraph) Graph(_ context.Context, userID, treeID, centerID uuid.UUID, up, down int) (treeview.Graph, error) {
	f.called = true
	f.userID = userID
	f.treeID = treeID
	f.centerID = centerID
	f.up = up
	f.down = down
	return f.graph, f.err
}

// ptr возвращает указатель на строку.
func ptr(value string) *string { return &value }

// sampleGraph — дерево из пяти персон: отец и мать центра, супруга и общий
// ребёнок. Покрывает оба вида рёбер и три поколения.
func sampleGraph() treeview.Graph {
	return treeview.Graph{
		Nodes: []treeview.Node{
			{PersonID: testCenter, Display: "Иван Романов", Sex: "male", Birth: ptr("1900-01-02"), Death: ptr("1970-03-04")},
			{PersonID: testFather, Display: "Пётр Романов", Sex: "male", Birth: ptr("1870-05-06")},
			{PersonID: testMother, Display: "Анна Романова", Sex: "female", Death: ptr("1940-07-08")},
			{PersonID: testPartner, Display: "Мария Романова", Sex: "female", Birth: ptr("1905-09-10")},
			{PersonID: testChild, Display: "Алексей Романов", Sex: "male"},
		},
		Edges: []treeview.Edge{
			{Kind: treeview.EdgeKindParentChild, From: testFather, To: testCenter},
			{Kind: treeview.EdgeKindParentChild, From: testMother, To: testCenter},
			{Kind: treeview.EdgeKindPartner, From: testCenter, To: testPartner},
			{Kind: treeview.EdgeKindParentChild, From: testCenter, To: testChild},
			{Kind: treeview.EdgeKindParentChild, From: testPartner, To: testChild},
		},
	}
}

// sampleScene собирает сцену из sampleGraph без сервиса и базы.
func sampleScene() Scene {
	return buildScene(testCenter, sampleGraph())
}
