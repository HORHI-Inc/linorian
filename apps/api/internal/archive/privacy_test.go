package archive

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/google/uuid"
)

// livingFixture — идентификаторы живого человека и связанных с ним записей,
// которые должен убрать экспорт для не-админа.
type livingFixture struct {
	personID     uuid.UUID
	nameID       uuid.UUID
	linkID       uuid.UUID
	unionID      uuid.UUID
	eventID      uuid.UUID
	emptyEventID uuid.UUID
	mixedEventID uuid.UUID
	dateID       uuid.UUID
}

// archiveWithLiving дополняет эталонный архив живого человека: его имя, дату
// рождения, связь с умершим отцом, союз с умершим, событие только с живым
// участником, смешанное событие и событие без участников.
func archiveWithLiving() (Archive, livingFixture) {
	a := sampleArchive()
	alexis := a.Persons[2]

	date := Date{
		ID:        uuid.New(),
		Raw:       "1990",
		Calendar:  "gregorian",
		Precision: "year",
		Qualifier: "exact",
		Earliest:  strPtr("1990-01-01"),
		Latest:    strPtr("1990-12-31"),
	}
	living := Person{
		ID:           uuid.New(),
		Sex:          "female",
		LivingStatus: "living",
		Visibility:   "tree",
		BirthDateID:  &date.ID,
	}
	name := Name{
		ID:        uuid.New(),
		PersonID:  living.ID,
		Kind:      "birth",
		Given:     "Анна",
		Surname:   "Романова",
		Preferred: true,
	}
	link := Link{
		ID:        uuid.New(),
		ParentID:  alexis.ID,
		ChildID:   living.ID,
		Kind:      "biological",
		Certainty: "confirmed",
	}
	union := Union{ID: uuid.New(), Kind: "marriage", Status: "current"}
	partners := []Partner{
		{UnionID: union.ID, PersonID: alexis.ID, Role: "partner", Position: 1},
		{UnionID: union.ID, PersonID: living.ID, Role: "partner", Position: 2},
	}
	livingOnly := Event{ID: uuid.New(), Kind: "residence", DateID: &date.ID}
	mixed := Event{ID: uuid.New(), Kind: "marriage"}
	noParticipants := Event{ID: uuid.New(), Kind: "occupation"}
	participants := []Participant{
		{EventID: livingOnly.ID, PersonID: living.ID, Role: "subject", Position: 1},
		{EventID: mixed.ID, PersonID: alexis.ID, Role: "subject", Position: 1},
		{EventID: mixed.ID, PersonID: living.ID, Role: "spouse", Position: 2},
	}

	a.Dates = append(a.Dates, date)
	a.Persons = append(a.Persons, living)
	a.Names = append(a.Names, name)
	a.Links = append(a.Links, link)
	a.Unions = append(a.Unions, union)
	a.Partners = append(a.Partners, partners...)
	a.Events = append(a.Events, livingOnly, mixed, noParticipants)
	a.Participants = append(a.Participants, participants...)

	return a, livingFixture{
		personID:     living.ID,
		nameID:       name.ID,
		linkID:       link.ID,
		unionID:      union.ID,
		eventID:      livingOnly.ID,
		emptyEventID: noParticipants.ID,
		mixedEventID: mixed.ID,
		dateID:       date.ID,
	}
}

// TestExcludeLiving проверяет состав сокращённого архива: живые персоны и всё,
// что существует только благодаря им, исчезает, а смешанные союзы и события
// остаются с видимыми участниками. Сокращённый архив обязан проходить
// подготовку к импорту.
func TestExcludeLiving(t *testing.T) {
	original, fixture := archiveWithLiving()
	if len(original.Persons) != 4 {
		t.Fatalf("в исходном архиве персон %d, хотим 4", len(original.Persons))
	}

	got := excludeLiving(original)

	if got.Privacy != nil {
		t.Errorf("excludeLiving не должен заполнять privacy: %+v", got.Privacy)
	}
	if archiveHasPerson(got, fixture.personID) {
		t.Error("живая персона осталась в архиве")
	}
	if archiveHasName(got, fixture.nameID) {
		t.Error("имя живой персоны осталось в архиве")
	}
	if archiveHasLink(got, fixture.linkID) {
		t.Error("связь с живой персоной осталась в архиве")
	}
	partnersInUnion := 0
	for _, partner := range got.Partners {
		if partner.PersonID == fixture.personID {
			t.Errorf("живая персона осталась участником союза: %+v", partner)
		}
		if partner.UnionID == fixture.unionID {
			partnersInUnion++
		}
	}
	// Союз с умершим отцом остаётся: живой был не единственным участником,
	// поэтому факт союза не выдаёт скрытую персону.
	if partnersInUnion != 1 {
		t.Errorf("в союзе с живым осталось участников %d, хотим только умершего отца", partnersInUnion)
	}
	for _, event := range got.Events {
		if event.ID == fixture.eventID {
			t.Error("событие только с живым участником осталось в архиве")
		}
	}
	if !archiveHasEvent(got, fixture.mixedEventID) {
		t.Error("смешанное событие потерялось")
	}
	if !archiveHasEvent(got, fixture.emptyEventID) {
		t.Error("событие без участников потерялось: оно не связано с живыми")
	}
	for _, participant := range got.Participants {
		if participant.PersonID == fixture.personID {
			t.Errorf("живая персона осталась участником события: %+v", participant)
		}
		if participant.EventID == fixture.mixedEventID && participant.PersonID != original.Persons[2].ID {
			t.Errorf("в смешанном событии остался лишний участник: %+v", participant)
		}
	}
	if archiveHasDate(got, fixture.dateID) {
		t.Error("дата, на которую ссылалась только живая персона, осталась в архиве")
	}

	// Сокращённый архив должен приниматься импортом без доработок.
	if _, err := prepareArchive(got); err != nil {
		t.Fatalf("сокращённый архив не проходит подготовку к импорту: %v", err)
	}

	// Исходный архив не изменился.
	if len(original.Persons) != 4 || len(original.Names) != 5 || len(original.Events) != 5 {
		t.Errorf("excludeLiving изменил исходный архив: persons=%d names=%d events=%d",
			len(original.Persons), len(original.Names), len(original.Events))
	}
}

// TestExportHidesLivingOnFake проверяет связку Export → политика приватности на
// фейковом хранилище: editor получает сокращённый архив с блоком privacy,
// tree_admin — полный архив без блока.
func TestExportHidesLivingOnFake(t *testing.T) {
	ctx := context.Background()
	treeID := uuid.New()
	a, fixture := archiveWithLiving()
	store := newFakeStore()
	store.trees[treeID] = snapshotFromArchive(a)

	editor := uuid.New()
	roles := fakeRoles{roleKey(editor, treeID): authz.RoleEditor}
	svc := newService(store, roles)

	got, err := svc.Export(ctx, editor, treeID)
	if err != nil {
		t.Fatalf("экспорт редактором: %v", err)
	}
	if got.Privacy == nil || !got.Privacy.LivingExcluded {
		t.Fatalf("privacy редактора = %+v, хотим livingExcluded", got.Privacy)
	}
	if archiveHasPerson(got, fixture.personID) {
		t.Error("редактор получил живую персону")
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("закодировать архив: %v", err)
	}
	if !strings.Contains(string(data), `"privacy":{"livingExcluded":true}`) {
		t.Errorf("в JSON нет блока privacy: %s", data)
	}

	admin := uuid.New()
	roles[roleKey(admin, treeID)] = authz.RoleTreeAdmin
	full, err := svc.Export(ctx, admin, treeID)
	if err != nil {
		t.Fatalf("экспорт администратором: %v", err)
	}
	if full.Privacy != nil {
		t.Errorf("у администратора появился privacy: %+v", full.Privacy)
	}
	if !archiveHasPerson(full, fixture.personID) {
		t.Error("администратор не получил живую персону")
	}
	data, err = json.Marshal(full)
	if err != nil {
		t.Fatalf("закодировать полный архив: %v", err)
	}
	if strings.Contains(string(data), `"privacy"`) {
		t.Errorf("в JSON полного архива есть privacy: %s", data)
	}
}

// archiveHasPerson сообщает, есть ли персона в архиве.
func archiveHasPerson(a Archive, id uuid.UUID) bool {
	for _, person := range a.Persons {
		if person.ID == id {
			return true
		}
	}
	return false
}

// archiveHasName сообщает, есть ли имя в архиве.
func archiveHasName(a Archive, id uuid.UUID) bool {
	for _, name := range a.Names {
		if name.ID == id {
			return true
		}
	}
	return false
}

// archiveHasLink сообщает, есть ли связь в архиве.
func archiveHasLink(a Archive, id uuid.UUID) bool {
	for _, link := range a.Links {
		if link.ID == id {
			return true
		}
	}
	return false
}

// archiveHasEvent сообщает, есть ли событие в архиве.
func archiveHasEvent(a Archive, id uuid.UUID) bool {
	for _, event := range a.Events {
		if event.ID == id {
			return true
		}
	}
	return false
}

// archiveHasDate сообщает, есть ли дата в архиве.
func archiveHasDate(a Archive, id uuid.UUID) bool {
	for _, date := range a.Dates {
		if date.ID == id {
			return true
		}
	}
	return false
}
