package archive

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/HORHI-Inc/linorian/apps/api/internal/trees"
	"github.com/google/uuid"
)

// sampleArchive собирает небольшое, но полное дерево: три персоны, даты
// рождения/смерти/брака, два имени, союз с двумя партнёрами, две связи и два
// события с участниками. Все даты заданы с границами: так проверка архива не
// зависит от разбора исходных строк.
func sampleArchive() Archive {
	date := func(raw, earliest, latest string) Date {
		return Date{
			ID:        uuid.New(),
			Raw:       raw,
			Calendar:  "gregorian",
			Precision: "day",
			Qualifier: "exact",
			Earliest:  &earliest,
			Latest:    &latest,
		}
	}

	michaelBirth := date("12 июля 1596", "1596-07-12", "1596-07-12")
	michaelDeath := date("13 июля 1645", "1645-07-13", "1645-07-13")
	eudoxiaBirth := date("1600", "1600-01-01", "1600-12-31")
	alexisBirth := date("19 марта 1629", "1629-03-19", "1629-03-19")
	marriage := date("1626", "1626-01-01", "1626-12-31")
	marriage.Earliest = nil
	marriage.Latest = nil
	marriage.Precision = "year"
	marriage.Comment = "границы выводятся при импорте"

	michael := Person{
		ID:           uuid.New(),
		Sex:          "male",
		LivingStatus: "deceased",
		Visibility:   "tree",
		BirthDateID:  &michaelBirth.ID,
		DeathDateID:  &michaelDeath.ID,
		Notes:        "первый царь династии",
	}
	eudoxia := Person{
		ID:           uuid.New(),
		Sex:          "female",
		LivingStatus: "deceased",
		Visibility:   "tree",
		BirthDateID:  &eudoxiaBirth.ID,
	}
	alexis := Person{
		ID:           uuid.New(),
		Sex:          "male",
		LivingStatus: "deceased",
		Visibility:   "private",
		BirthDateID:  &alexisBirth.ID,
		Notes:        "наследник",
	}

	union := Union{
		ID:          uuid.New(),
		Kind:        "marriage",
		Status:      "widowed",
		StartDateID: &marriage.ID,
		PlaceText:   "Москва",
	}
	linkMichael := Link{
		ID:        uuid.New(),
		ParentID:  michael.ID,
		ChildID:   alexis.ID,
		Kind:      "biological",
		Certainty: "confirmed",
	}
	linkEudoxia := Link{
		ID:        uuid.New(),
		ParentID:  eudoxia.ID,
		ChildID:   alexis.ID,
		Kind:      "biological",
		Certainty: "confirmed",
	}
	birthEvent := Event{
		ID:          uuid.New(),
		Kind:        "birth",
		DateID:      &alexisBirth.ID,
		PlaceText:   "Москва",
		Description: "рождение наследника",
	}
	marriageEvent := Event{
		ID:         uuid.New(),
		Kind:       "marriage",
		DateID:     &marriage.ID,
		CustomKind: "",
	}

	return Archive{
		SchemaVersion: FormatVersion,
		ExportedAt:    time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
		Tree:          TreeInfo{Name: "Романовы", Visibility: "private"},
		Persons:       []Person{michael, eudoxia, alexis},
		Names: []Name{
			{ID: uuid.New(), PersonID: michael.ID, Kind: "birth", Given: "Михаил", Surname: "Романов",
				Patronymic: "Фёдорович", Language: "ru", Preferred: true},
			{ID: uuid.New(), PersonID: michael.ID, Kind: "religious", Given: "Филарет", Preferred: false},
			{ID: uuid.New(), PersonID: eudoxia.ID, Kind: "birth", Given: "Евдокия",
				Surname: "Стрешнева", Preferred: true},
			{ID: uuid.New(), PersonID: alexis.ID, Kind: "birth", Given: "Алексей",
				Surname: "Романов", Preferred: true},
		},
		Unions: []Union{union},
		Partners: []Partner{
			{UnionID: union.ID, PersonID: michael.ID, Role: "spouse", Position: 1},
			{UnionID: union.ID, PersonID: eudoxia.ID, Role: "spouse", Position: 2},
		},
		Links:  []Link{linkMichael, linkEudoxia},
		Events: []Event{birthEvent, marriageEvent},
		Participants: []Participant{
			{EventID: birthEvent.ID, PersonID: alexis.ID, Role: "subject", Position: 1},
			{EventID: marriageEvent.ID, PersonID: michael.ID, Role: "spouse", Position: 1},
			{EventID: marriageEvent.ID, PersonID: eudoxia.ID, Role: "spouse", Position: 2},
		},
		Dates: []Date{michaelBirth, michaelDeath, eudoxiaBirth, alexisBirth, marriage},
	}
}

// TestPrepareArchiveAcceptsValidSample проверяет, что полный архив проходит
// проверку и не меняет явно заданные значения.
func TestPrepareArchiveAcceptsValidSample(t *testing.T) {
	original := sampleArchive()
	prepared, err := prepareArchive(original)
	if err != nil {
		t.Fatalf("подготовить корректный архив: %v", err)
	}
	if prepared.Tree != original.Tree {
		t.Errorf("дерево изменилось: %+v → %+v", original.Tree, prepared.Tree)
	}
	if !reflect.DeepEqual(prepared.Persons, original.Persons) {
		t.Errorf("персоны изменились при подготовке архива")
	}
	if len(prepared.Dates) != len(original.Dates) {
		t.Fatalf("дат: получили %d, хотим %d", len(prepared.Dates), len(original.Dates))
	}
	// Явно заданные даты остаются как были.
	for i := 0; i < len(original.Dates)-1; i++ {
		if !reflect.DeepEqual(prepared.Dates[i], original.Dates[i]) {
			t.Errorf("дата %d изменилась: %+v → %+v", i, original.Dates[i], prepared.Dates[i])
		}
	}
	// Последняя дата в образце задана без границ: подготовка выводит их из raw.
	derived := prepared.Dates[len(prepared.Dates)-1]
	if derived.Earliest == nil || *derived.Earliest != "1626-01-01" {
		t.Errorf("выведенный earliest: получили %v, хотим 1626-01-01", derived.Earliest)
	}
	if derived.Latest == nil || *derived.Latest != "1626-12-31" {
		t.Errorf("выведенный latest: получили %v, хотим 1626-12-31", derived.Latest)
	}
}

// TestPrepareArchiveDefaultsAndDerived проверяет подстановку значений по
// умолчанию и вывод производных данных — это нужно архивам, собранным вручную.
func TestPrepareArchiveDefaultsAndDerived(t *testing.T) {
	a := Archive{
		SchemaVersion: FormatVersion,
		Tree:          TreeInfo{Name: "  Демо  "},
		Persons: []Person{{
			ID: uuid.New(),
		}},
		Names: []Name{{
			ID:       uuid.New(),
			PersonID: uuid.New(),
			Given:    "Пётр",
			Surname:  "Романов",
		}},
		Dates: []Date{{
			ID:  uuid.New(),
			Raw: "12 июля 1596",
		}},
	}
	a.Names[0].PersonID = a.Persons[0].ID
	a.Persons[0].BirthDateID = &a.Dates[0].ID

	prepared, err := prepareArchive(a)
	if err != nil {
		t.Fatalf("подготовить архив с умолчаниями: %v", err)
	}
	if prepared.Tree.Name != "Демо" {
		t.Errorf("tree.name: получили %q, хотим %q", prepared.Tree.Name, "Демо")
	}
	if prepared.Tree.Visibility != "private" {
		t.Errorf("tree.visibility: получили %q, хотим private", prepared.Tree.Visibility)
	}
	person := prepared.Persons[0]
	if person.Sex != "unknown" || person.LivingStatus != "unknown" || person.Visibility != "tree" {
		t.Errorf("умолчания персоны не подставлены: %+v", person)
	}
	if prepared.Names[0].Kind != "other" {
		t.Errorf("name.kind: получили %q, хотим other", prepared.Names[0].Kind)
	}
	if prepared.Names[0].FullText != "петр романов" {
		t.Errorf("name.fullText: получили %q, хотим %q", prepared.Names[0].FullText, "петр романов")
	}
	date := prepared.Dates[0]
	if date.Calendar != "unknown" || date.Precision != "unknown" || date.Qualifier != "unknown" {
		t.Errorf("умолчания даты не подставлены: %+v", date)
	}
	// «12 июля 1596» без квалификатора разбирается как точный день.
	if date.Earliest == nil || *date.Earliest != "1596-07-12" {
		t.Errorf("earliest: получили %v, хотим 1596-07-12", date.Earliest)
	}
	if date.Latest == nil || *date.Latest != "1596-07-12" {
		t.Errorf("latest: получили %v, хотим 1596-07-12", date.Latest)
	}
}

// TestPrepareArchiveRejects перечисляет повреждения архива, которые должны
// отклоняться до похода в базу.
func TestPrepareArchiveRejects(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Archive)
		want   string
	}{
		{
			name:   "версия формата",
			mutate: func(a *Archive) { a.SchemaVersion = FormatVersion + 1 },
			want:   "schemaVersion",
		},
		{
			name:   "нулевая версия формата",
			mutate: func(a *Archive) { a.SchemaVersion = 0 },
			want:   "schemaVersion",
		},
		{
			name:   "пустое имя дерева",
			mutate: func(a *Archive) { a.Tree.Name = "   " },
			want:   "tree.name",
		},
		{
			name:   "неизвестная видимость дерева",
			mutate: func(a *Archive) { a.Tree.Visibility = "shared" },
			want:   "tree.visibility",
		},
		{
			name: "превышен лимит персон",
			mutate: func(a *Archive) {
				a.Persons = make([]Person, MaxPersons+1)
			},
			want: "лимита",
		},
		{
			name:   "повторяющийся id персоны",
			mutate: func(a *Archive) { a.Persons[1].ID = a.Persons[0].ID },
			want:   "person: повторяющийся id",
		},
		{
			name:   "пустой id персоны",
			mutate: func(a *Archive) { a.Persons[0].ID = uuid.Nil },
			want:   "person: пустой id",
		},
		{
			name:   "неизвестный пол",
			mutate: func(a *Archive) { a.Persons[0].Sex = "other" },
			want:   "person.sex",
		},
		{
			name:   "ссылка на несуществующую дату рождения",
			mutate: func(a *Archive) { a.Persons[0].BirthDateID = idPtr(uuid.New()) },
			want:   "person.birthDateId",
		},
		{
			name:   "ссылка имени на несуществующую персону",
			mutate: func(a *Archive) { a.Names[0].PersonID = uuid.New() },
			want:   "name.personId",
		},
		{
			name:   "повторяющийся id имени",
			mutate: func(a *Archive) { a.Names[1].ID = a.Names[0].ID },
			want:   "name: повторяющийся id",
		},
		{
			name:   "повторяющийся id союза",
			mutate: func(a *Archive) { a.Unions = append(a.Unions, a.Unions[0]) },
			want:   "union: повторяющийся id",
		},
		{
			name:   "ссылка союза на несуществующую дату",
			mutate: func(a *Archive) { a.Unions[0].StartDateID = idPtr(uuid.New()) },
			want:   "union.startDateId",
		},
		{
			name:   "неизвестный тип союза",
			mutate: func(a *Archive) { a.Unions[0].Kind = "engagement" },
			want:   "union.kind",
		},
		{
			name: "повторный участник союза",
			mutate: func(a *Archive) {
				a.Partners = append(a.Partners, a.Partners[0])
			},
			want: "partner: участник",
		},
		{
			name:   "партнёр без союза",
			mutate: func(a *Archive) { a.Partners[0].UnionID = uuid.New() },
			want:   "partner.unionId",
		},
		{
			name:   "родитель и ребёнок — одна персона",
			mutate: func(a *Archive) { a.Links[0].ChildID = a.Links[0].ParentID },
			want:   "не может быть родителем самой себе",
		},
		{
			name: "повторная связь",
			mutate: func(a *Archive) {
				duplicate := a.Links[0]
				duplicate.ID = uuid.New()
				a.Links = append(a.Links, duplicate)
			},
			want: "link: связь",
		},
		{
			name:   "неизвестная достоверность связи",
			mutate: func(a *Archive) { a.Links[0].Certainty = "maybe" },
			want:   "link.certainty",
		},
		{
			name:   "событие без типа",
			mutate: func(a *Archive) { a.Events[0].Kind = "" },
			want:   "event.kind",
		},
		{
			name:   "неизвестный тип события",
			mutate: func(a *Archive) { a.Events[0].Kind = "coronation" },
			want:   "event.kind",
		},
		{
			name: "custom без customKind",
			mutate: func(a *Archive) {
				a.Events[0].Kind = "custom"
				a.Events[0].CustomKind = " "
			},
			want: "customKind",
		},
		{
			name:   "ссылка события на несуществующую дату",
			mutate: func(a *Archive) { a.Events[0].DateID = idPtr(uuid.New()) },
			want:   "event.dateId",
		},
		{
			name:   "участник без события",
			mutate: func(a *Archive) { a.Participants[0].EventID = uuid.New() },
			want:   "participant.eventId",
		},
		{
			name:   "неизвестная роль участника",
			mutate: func(a *Archive) { a.Participants[0].Role = "guest" },
			want:   "participant.role",
		},
		{
			name: "повторный участник события",
			mutate: func(a *Archive) {
				a.Participants = append(a.Participants, a.Participants[0])
			},
			want: "participant: участник",
		},
		{
			name:   "повторяющийся id даты",
			mutate: func(a *Archive) { a.Dates[1].ID = a.Dates[0].ID },
			want:   "date: повторяющийся id",
		},
		{
			name:   "пустая исходная строка даты",
			mutate: func(a *Archive) { a.Dates[0].Raw = " " },
			want:   "date: пустая исходная строка",
		},
		{
			name:   "неизвестная точность даты",
			mutate: func(a *Archive) { a.Dates[0].Precision = "minute" },
			want:   "date.precision",
		},
		{
			name:   "неизвестный календарь",
			mutate: func(a *Archive) { a.Dates[0].Calendar = "hebrew" },
			want:   "date.calendar",
		},
		{
			name:   "неверный формат границы",
			mutate: func(a *Archive) { a.Dates[0].Earliest = strPtr("1596/07/12") },
			want:   "YYYY-MM-DD",
		},
		{
			name: "границы перевёрнуты",
			mutate: func(a *Archive) {
				a.Dates[0].Earliest = strPtr("1600-01-01")
				a.Dates[0].Latest = strPtr("1596-07-12")
			},
			want: "раньше earliest",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			a := sampleArchive()
			test.mutate(&a)
			_, err := prepareArchive(a)
			if err == nil {
				t.Fatalf("архив принят, хотим ошибку валидации (%s)", test.want)
			}
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("ошибка не является ErrValidation: %v", err)
			}
			if !strings.Contains(err.Error(), test.want) {
				t.Errorf("сообщение %q не содержит %q", err.Error(), test.want)
			}
		})
	}
}

// TestArchiveJSONRoundTrip проверяет, что формат архива переживает сериализацию
// без потери полей и что в JSON нет лишних treeId.
func TestArchiveJSONRoundTrip(t *testing.T) {
	original := sampleArchive()
	data, err := json.Marshal(original)
	if err != nil {
		t.Fatalf("закодировать архив: %v", err)
	}

	var decoded Archive
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("разобрать архив: %v", err)
	}
	if !decoded.ExportedAt.Equal(original.ExportedAt) {
		t.Errorf("exportedAt: получили %v, хотим %v", decoded.ExportedAt, original.ExportedAt)
	}
	decoded.ExportedAt = original.ExportedAt
	if !reflect.DeepEqual(decoded, original) {
		t.Errorf("архив изменился после JSON-круга:\nполучили %+v\nхотим %+v", decoded, original)
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatalf("разобрать архив как объект: %v", err)
	}
	for _, key := range []string{"schemaVersion", "exportedAt", "tree", "persons", "names",
		"unions", "partners", "links", "events", "participants", "dates"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("в JSON нет обязательного поля %q", key)
		}
	}
	if strings.Contains(string(data), "treeId") {
		t.Errorf("в архив попал treeId: сущности принадлежат одному дереву")
	}
}

// TestServiceExportAccess проверяет права экспорта: владелец и редактор видят
// архив, просмотрщик получает отказ, посторонний — «не найдено».
func TestServiceExportAccess(t *testing.T) {
	user := uuid.New()
	stranger := uuid.New()
	treeID := uuid.New()
	roles := fakeRoles{
		roleKey(user, treeID): authz.RoleEditor,
	}
	store := newFakeStore()
	store.trees[treeID] = snapshotFromArchive(sampleArchive())
	svc := newService(store, roles)

	if _, err := svc.Export(context.Background(), user, treeID); err != nil {
		t.Fatalf("редактор не смог экспортировать дерево: %v", err)
	}

	roles[roleKey(user, treeID)] = authz.RoleViewer
	if _, err := svc.Export(context.Background(), user, treeID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("просмотрщик: получили %v, хотим ErrForbidden", err)
	}

	roles[roleKey(user, treeID)] = authz.RoleResearcher
	if _, err := svc.Export(context.Background(), user, treeID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("исследователь: получили %v, хотим ErrForbidden", err)
	}

	if _, err := svc.Export(context.Background(), stranger, treeID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("посторонний: получили %v, хотим ErrNotFound", err)
	}

	if _, err := svc.Export(context.Background(), uuid.Nil, treeID); !errors.Is(err, ErrValidation) {
		t.Fatalf("пустой пользователь: получили %v, хотим ErrValidation", err)
	}
}

// TestServiceImportValidation проверяет, что импорт отклоняет битый архив до
// обращения к хранилищу.
func TestServiceImportValidation(t *testing.T) {
	store := newFakeStore()
	svc := newService(store, fakeRoles{})
	a := sampleArchive()
	a.Persons[0].BirthDateID = idPtr(uuid.New())

	if _, _, err := svc.Import(context.Background(), uuid.New(), a); !errors.Is(err, ErrValidation) {
		t.Fatalf("битый архив: получили %v, хотим ErrValidation", err)
	}
	if len(store.trees) != 0 {
		t.Fatalf("после отклонённого импорта создано %d деревьев", len(store.trees))
	}

	if _, _, err := svc.Import(context.Background(), uuid.Nil, sampleArchive()); !errors.Is(err, ErrValidation) {
		t.Fatalf("пустой пользователь: получили %v, хотим ErrValidation", err)
	}
}

// TestServiceRoundTripOnFake — главный тест без базы: архив импортируется в
// новое дерево, экспортируется, импортируется снова и экспортируется ещё раз.
// Содержимое двух экспортов должно совпадать с точностью до идентификаторов.
func TestServiceRoundTripOnFake(t *testing.T) {
	ctx := context.Background()
	user := uuid.New()
	store := newFakeStore()
	roles := fakeRoles{}
	svc := newService(store, roles)

	original := sampleArchive()
	started := time.Now().Add(-time.Second)

	firstTree, firstStats, err := svc.Import(ctx, user, original)
	if err != nil {
		t.Fatalf("первый импорт: %v", err)
	}
	if firstTree.OwnerUserID != user {
		t.Errorf("владелец импортированного дерева: получили %s, хотим %s", firstTree.OwnerUserID, user)
	}
	if firstTree.Name != original.Tree.Name || firstTree.Visibility != original.Tree.Visibility {
		t.Errorf("параметры дерева: получили %+v", firstTree)
	}
	if firstStats != (ImportStats{Persons: 3, Unions: 1, Links: 2, Events: 2}) {
		t.Errorf("статистика импорта: получили %+v", firstStats)
	}

	roles[roleKey(user, firstTree.ID)] = authz.RoleTreeAdmin
	firstArchive, err := svc.Export(ctx, user, firstTree.ID)
	if err != nil {
		t.Fatalf("экспорт первого дерева: %v", err)
	}
	assertArchiveMetadata(t, firstArchive, started)
	if firstArchive.Tree != original.Tree {
		t.Errorf("дерево в архиве: получили %+v, хотим %+v", firstArchive.Tree, original.Tree)
	}
	assertNewIDs(t, original, firstArchive)

	secondTree, secondStats, err := svc.Import(ctx, user, firstArchive)
	if err != nil {
		t.Fatalf("второй импорт: %v", err)
	}
	if secondStats != firstStats {
		t.Errorf("статистика второго импорта: получили %+v, хотим %+v", secondStats, firstStats)
	}
	if secondTree.ID == firstTree.ID {
		t.Errorf("второй импорт переиспользовал id дерева %s", secondTree.ID)
	}

	roles[roleKey(user, secondTree.ID)] = authz.RoleTreeAdmin
	secondArchive, err := svc.Export(ctx, user, secondTree.ID)
	if err != nil {
		t.Fatalf("экспорт второго дерева: %v", err)
	}
	assertArchiveMetadata(t, secondArchive, time.Now().Add(-time.Second))

	firstPrint := archiveFingerprint(t, firstArchive)
	secondPrint := archiveFingerprint(t, secondArchive)
	if !slices.Equal(firstPrint, secondPrint) {
		t.Errorf("round-trip потерял данные:\nпервый:  %v\nвторой: %v", firstPrint, secondPrint)
	}
	if len(firstPrint) == 0 {
		t.Fatal("отпечаток архива пуст")
	}
}

// assertArchiveMetadata проверяет метаданные экспортированного архива.
func assertArchiveMetadata(t *testing.T, a Archive, notBefore time.Time) {
	t.Helper()
	if a.SchemaVersion != FormatVersion {
		t.Errorf("schemaVersion: получили %d, хотим %d", a.SchemaVersion, FormatVersion)
	}
	if a.ExportedAt.IsZero() {
		t.Error("exportedAt не заполнен")
	}
	if a.ExportedAt.Location() != time.UTC {
		t.Errorf("exportedAt не в UTC: %v", a.ExportedAt.Location())
	}
	if a.ExportedAt.Before(notBefore) {
		t.Errorf("exportedAt %v раньше начала теста %v", a.ExportedAt, notBefore)
	}
}

// assertNewIDs проверяет, что импорт выдал новые идентификаторы всем
// сущностям и не переиспользовал исходные.
func assertNewIDs(t *testing.T, original, imported Archive) {
	t.Helper()
	old := make(map[uuid.UUID]struct{})
	for _, d := range original.Dates {
		old[d.ID] = struct{}{}
	}
	for _, p := range original.Persons {
		old[p.ID] = struct{}{}
	}
	for _, n := range original.Names {
		old[n.ID] = struct{}{}
	}
	for _, u := range original.Unions {
		old[u.ID] = struct{}{}
	}
	for _, l := range original.Links {
		old[l.ID] = struct{}{}
	}
	for _, e := range original.Events {
		old[e.ID] = struct{}{}
	}

	check := func(kind string, ids ...uuid.UUID) {
		for _, id := range ids {
			if _, ok := old[id]; ok {
				t.Errorf("%s: импорт переиспользовал исходный id %s", kind, id)
			}
		}
	}
	for _, p := range imported.Persons {
		check("person", p.ID)
	}
	for _, n := range imported.Names {
		check("name", n.ID)
	}
	for _, u := range imported.Unions {
		check("union", u.ID)
	}
	for _, l := range imported.Links {
		check("link", l.ID)
	}
	for _, e := range imported.Events {
		check("event", e.ID)
	}
	for _, d := range imported.Dates {
		check("date", d.ID)
	}
}

// archiveFingerprint строит сортируемый отпечаток содержимого архива без
// идентификаторов: связи выражены через содержимое связанных сущностей. Два
// архива с одинаковым отпечатком несут одинаковые данные (в пределах
// разнообразия тестовых данных).
func archiveFingerprint(t *testing.T, a Archive) []string {
	t.Helper()

	dateByID := make(map[uuid.UUID]string, len(a.Dates))
	for _, d := range a.Dates {
		dateByID[d.ID] = fmt.Sprintf("date|%s|%s|%s|%s|%s|%s|%s",
			d.Raw, d.Calendar, d.Precision, d.Qualifier,
			derefString(d.Earliest), derefString(d.Latest), d.Comment)
	}
	dateRef := func(id *uuid.UUID) string {
		if id == nil {
			return ""
		}
		value, ok := dateByID[*id]
		if !ok {
			t.Fatalf("ссылка на отсутствующую дату %s", *id)
		}
		return value
	}

	personFP := make(map[uuid.UUID]string, len(a.Persons))
	for _, p := range a.Persons {
		personFP[p.ID] = fmt.Sprintf("person|%s|%s|%s|%s|%s|%s",
			p.Sex, p.LivingStatus, p.Visibility, p.Notes, dateRef(p.BirthDateID), dateRef(p.DeathDateID))
	}
	personRef := func(id uuid.UUID) string {
		value, ok := personFP[id]
		if !ok {
			t.Fatalf("ссылка на отсутствующую персону %s", id)
		}
		return value
	}

	partners := make(map[uuid.UUID][]string)
	for _, partner := range a.Partners {
		partners[partner.UnionID] = append(partners[partner.UnionID],
			fmt.Sprintf("%s|%s|%d", personRef(partner.PersonID), partner.Role, partner.Position))
	}
	participants := make(map[uuid.UUID][]string)
	for _, participant := range a.Participants {
		participants[participant.EventID] = append(participants[participant.EventID],
			fmt.Sprintf("%s|%s|%d", personRef(participant.PersonID), participant.Role, participant.Position))
	}

	var out []string
	for _, p := range a.Persons {
		out = append(out, personFP[p.ID])
	}
	for _, n := range a.Names {
		out = append(out, fmt.Sprintf("name|%s|%s|%s|%s|%s|%s|%s|%t|%s",
			personRef(n.PersonID), n.Kind, n.Given, n.Surname, n.Patronymic,
			n.Language, n.Script, n.Preferred, n.FullText))
	}
	for _, union := range a.Unions {
		list := sortedCopy(partners[union.ID])
		out = append(out, fmt.Sprintf("union|%s|%s|%s|%s|%s|%s|%s",
			union.Kind, union.Status, dateRef(union.StartDateID), dateRef(union.EndDateID),
			union.PlaceText, union.Notes, strings.Join(list, ",")))
	}
	for _, link := range a.Links {
		out = append(out, fmt.Sprintf("link|%s|%s|%s|%s|%s",
			personRef(link.ParentID), personRef(link.ChildID), link.Kind, link.Certainty, link.Notes))
	}
	for _, event := range a.Events {
		list := sortedCopy(participants[event.ID])
		out = append(out, fmt.Sprintf("event|%s|%s|%s|%s|%s|%s",
			event.Kind, event.CustomKind, dateRef(event.DateID),
			event.PlaceText, event.Description, strings.Join(list, ",")))
	}
	for _, d := range a.Dates {
		out = append(out, dateByID[d.ID])
	}
	sort.Strings(out)
	return out
}

// sortedCopy возвращает отсортированную копию среза.
func sortedCopy(values []string) []string {
	copied := append([]string(nil), values...)
	sort.Strings(copied)
	return copied
}

// derefString разыменовывает необязательную строку для отпечатка.
func derefString(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// idPtr возвращает указатель на идентификатор.
func idPtr(id uuid.UUID) *uuid.UUID {
	return &id
}

// strPtr возвращает указатель на строку.
func strPtr(value string) *string {
	return &value
}

// snapshotFromArchive превращает архив в снимок для фейкового хранилища.
func snapshotFromArchive(a Archive) snapshot {
	return snapshot{
		Tree:         a.Tree,
		Persons:      a.Persons,
		Names:        a.Names,
		Unions:       a.Unions,
		Partners:     a.Partners,
		Links:        a.Links,
		Events:       a.Events,
		Participants: a.Participants,
		Dates:        a.Dates,
	}
}

// fakeStore — хранилище в памяти для round-trip без PostgreSQL.
type fakeStore struct {
	trees map[uuid.UUID]snapshot
}

// newFakeStore создаёт пустое хранилище.
func newFakeStore() *fakeStore {
	return &fakeStore{trees: make(map[uuid.UUID]snapshot)}
}

// Snapshot возвращает сохранённый снимок дерева.
func (f *fakeStore) Snapshot(_ context.Context, treeID uuid.UUID) (snapshot, error) {
	snap, ok := f.trees[treeID]
	if !ok {
		return snapshot{}, ErrNotFound
	}
	return snap, nil
}

// Import сохраняет новое дерево по плану импорта и возвращает его описание.
func (f *fakeStore) Import(_ context.Context, userID uuid.UUID, plan *importPlan) (trees.Tree, error) {
	id := uuid.New()
	snap := plan.apply()
	f.trees[id] = snap
	return trees.Tree{
		ID:          id,
		Name:        snap.Tree.Name,
		OwnerUserID: userID,
		Visibility:  snap.Tree.Visibility,
	}, nil
}

// fakeRoles — роли участия в памяти для проверки прав без базы.
type fakeRoles map[string]authz.Role

// roleKey собирает ключ «пользователь + дерево».
func roleKey(userID, treeID uuid.UUID) string {
	return userID.String() + "/" + treeID.String()
}

// RoleOf возвращает роль или «не найдено», как trees.Service.
func (f fakeRoles) RoleOf(_ context.Context, userID, treeID uuid.UUID) (authz.Role, error) {
	if role, ok := f[roleKey(userID, treeID)]; ok {
		return role, nil
	}
	return "", trees.ErrNotFound
}
