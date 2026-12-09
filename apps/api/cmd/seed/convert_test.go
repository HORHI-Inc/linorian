package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/archive"
	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/dateexpr"
	"github.com/google/uuid"
)

// demoFixturePath возвращает путь к демо-набору относительно каталога пакета:
// `go test` запускает тест в apps/api/cmd/seed, поэтому оттуда четыре уровня
// вверх — корень репозитория.
func demoFixturePath(t *testing.T) string {
	t.Helper()
	path := filepath.Join("..", "..", "..", "..", "fixtures", "demo", "romanovs.json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("демо-набор не найден: %v", err)
	}
	return path
}

// loadConvertedDemo читает фикстуру и преобразует её в архив — общая подготовка
// тестов преобразования.
func loadConvertedDemo(t *testing.T) archive.Archive {
	t.Helper()
	demo, err := loadDemoArchive(demoFixturePath(t))
	if err != nil {
		t.Fatalf("loadDemoArchive: %v", err)
	}
	a, err := convertDemo(demo, "Романовы")
	if err != nil {
		t.Fatalf("convertDemo: %v", err)
	}
	return a
}

// TestConvertDemoArchiveCounts проверяет, что из демо-набора перенесены все
// сущности и в тех количествах, которые заявлены в fixtures/demo/README.md.
func TestConvertDemoArchiveCounts(t *testing.T) {
	a := loadConvertedDemo(t)

	if a.SchemaVersion != archive.FormatVersion {
		t.Errorf("schemaVersion = %d, хотим %d", a.SchemaVersion, archive.FormatVersion)
	}
	if a.Tree.Name != "Романовы" {
		t.Errorf("tree.name = %q, хотим %q", a.Tree.Name, "Романовы")
	}
	if a.Tree.Visibility != "private" {
		t.Errorf("tree.visibility = %q, хотим private", a.Tree.Visibility)
	}
	if a.ExportedAt.IsZero() {
		t.Error("exportedAt не заполнен")
	}

	counts := []struct {
		name string
		got  int
		want int
	}{
		{"персон", len(a.Persons), 40},
		{"имён", len(a.Names), 62},
		{"союзов", len(a.Unions), 15},
		{"партнёров", len(a.Partners), 30},
		{"связей", len(a.Links), 46},
		{"событий", len(a.Events), 80},
		{"участников событий", len(a.Participants), 80},
		// 80 событий рождения/смерти + 15 дат начала союзов.
		{"дат", len(a.Dates), 95},
	}
	for _, c := range counts {
		if c.got != c.want {
			t.Errorf("%s: получили %d, хотим %d", c.name, c.got, c.want)
		}
	}
}

// TestConvertDemoArchiveReferences проверяет, что все ссылки архива целы: имена
// принадлежат персонам, партнёры — союзам и персонам, связи — персонам, события
// имеют участника, а даты рождения/смерти существуют.
func TestConvertDemoArchiveReferences(t *testing.T) {
	a := loadConvertedDemo(t)

	personIDs := make(map[uuid.UUID]bool, len(a.Persons))
	for _, person := range a.Persons {
		if person.ID == uuid.Nil {
			t.Fatal("персона с пустым id")
		}
		if personIDs[person.ID] {
			t.Fatalf("повторяющийся id персоны %s", person.ID)
		}
		personIDs[person.ID] = true
	}

	dateIDs := make(map[uuid.UUID]bool, len(a.Dates))
	for _, date := range a.Dates {
		if date.ID == uuid.Nil {
			t.Fatal("дата с пустым id")
		}
		if dateIDs[date.ID] {
			t.Fatalf("повторяющийся id даты %s", date.ID)
		}
		dateIDs[date.ID] = true
	}

	unionIDs := make(map[uuid.UUID]bool, len(a.Unions))
	for _, union := range a.Unions {
		if union.ID == uuid.Nil {
			t.Fatal("союз с пустым id")
		}
		if unionIDs[union.ID] {
			t.Fatalf("повторяющийся id союза %s", union.ID)
		}
		unionIDs[union.ID] = true
		if union.StartDateID != nil && !dateIDs[*union.StartDateID] {
			t.Errorf("союз %s: дата начала %s отсутствует в dates", union.ID, *union.StartDateID)
		}
	}

	eventIDs := make(map[uuid.UUID]bool, len(a.Events))
	for _, event := range a.Events {
		if event.ID == uuid.Nil {
			t.Fatal("событие с пустым id")
		}
		if eventIDs[event.ID] {
			t.Fatalf("повторяющийся id события %s", event.ID)
		}
		eventIDs[event.ID] = true
		if event.DateID != nil && !dateIDs[*event.DateID] {
			t.Errorf("событие %s: дата %s отсутствует в dates", event.ID, *event.DateID)
		}
	}

	preferred := make(map[uuid.UUID]int, len(a.Persons))
	for _, name := range a.Names {
		if !personIDs[name.PersonID] {
			t.Errorf("имя %s ссылается на несуществующую персону %s", name.ID, name.PersonID)
		}
		if name.Preferred {
			preferred[name.PersonID]++
		}
	}
	for _, person := range a.Persons {
		if person.BirthDateID == nil || !dateIDs[*person.BirthDateID] {
			t.Errorf("персона %s: дата рождения не задана или отсутствует", person.ID)
		}
		if person.DeathDateID == nil || !dateIDs[*person.DeathDateID] {
			t.Errorf("персона %s: дата смерти не задана или отсутствует", person.ID)
		}
		if preferred[person.ID] != 1 {
			t.Errorf("персона %s: предпочтительных имён %d, хотим ровно одно",
				person.ID, preferred[person.ID])
		}
	}

	partnerPairs := make(map[string]bool, len(a.Partners))
	for _, partner := range a.Partners {
		if !unionIDs[partner.UnionID] {
			t.Errorf("партнёр: неизвестный союз %s", partner.UnionID)
		}
		if !personIDs[partner.PersonID] {
			t.Errorf("партнёр: неизвестная персона %s", partner.PersonID)
		}
		pair := partner.UnionID.String() + "|" + partner.PersonID.String()
		if partnerPairs[pair] {
			t.Errorf("участник %s повторён в союзе %s", partner.PersonID, partner.UnionID)
		}
		partnerPairs[pair] = true
	}

	linkTriples := make(map[string]bool, len(a.Links))
	for _, link := range a.Links {
		if !personIDs[link.ParentID] {
			t.Errorf("связь %s: неизвестный родитель %s", link.ID, link.ParentID)
		}
		if !personIDs[link.ChildID] {
			t.Errorf("связь %s: неизвестный ребёнок %s", link.ID, link.ChildID)
		}
		if link.ParentID == link.ChildID {
			t.Errorf("связь %s: персона сама себе родитель", link.ID)
		}
		triple := link.ParentID.String() + "|" + link.ChildID.String() + "|" + link.Kind
		if linkTriples[triple] {
			t.Errorf("связь %s → %s (%s) повторена", link.ParentID, link.ChildID, link.Kind)
		}
		linkTriples[triple] = true
	}

	subjects := make(map[uuid.UUID]int, len(a.Events))
	for _, participant := range a.Participants {
		if !eventIDs[participant.EventID] {
			t.Errorf("участник: неизвестное событие %s", participant.EventID)
		}
		if !personIDs[participant.PersonID] {
			t.Errorf("участник: неизвестная персона %s", participant.PersonID)
		}
		if participant.Role == "subject" {
			subjects[participant.EventID]++
		}
	}
	for _, event := range a.Events {
		if subjects[event.ID] != 1 {
			t.Errorf("событие %s: участников subject %d, хотим одного", event.ID, subjects[event.ID])
		}
	}
}

// TestConvertDemoArchiveDates проверяет, что каждая дата демо-набора сохранена
// как выражение даты с исходной строкой и разбором dateexpr, а не одной DATE.
func TestConvertDemoArchiveDates(t *testing.T) {
	a := loadConvertedDemo(t)

	for _, date := range a.Dates {
		if strings.TrimSpace(date.Raw) == "" {
			t.Errorf("дата %s: пустая исходная строка", date.ID)
			continue
		}
		if date.Earliest != nil || date.Latest != nil {
			t.Errorf("дата %q: конвертация не должна вычислять границы", date.Raw)
		}
		if date.Calendar != "julian" && date.Calendar != "gregorian" {
			t.Errorf("дата %q: неожиданный календарь %q", date.Raw, date.Calendar)
		}

		expression, err := dateexpr.Parse(dateexpr.Input{
			Raw:       date.Raw,
			Calendar:  date.Calendar,
			Precision: date.Precision,
			Qualifier: date.Qualifier,
		})
		if err != nil {
			t.Errorf("дата %q не разобрана: %v", date.Raw, err)
			continue
		}
		if expression.Earliest == nil || expression.Latest == nil {
			t.Errorf("дата %q: разбор не дал границ (precision %q, qualifier %q)",
				date.Raw, date.Precision, date.Qualifier)
		}
		if expression.Calendar != date.Calendar ||
			expression.Precision != date.Precision ||
			expression.Qualifier != date.Qualifier {
			t.Errorf("дата %q: разбор изменил поля: calendar %q→%q, precision %q→%q, qualifier %q→%q",
				date.Raw,
				date.Calendar, expression.Calendar,
				date.Precision, expression.Precision,
				date.Qualifier, expression.Qualifier)
		}
	}

	// Годовая точность должна давать интервал в календарный год, а не один день.
	yearFound := false
	for _, date := range a.Dates {
		if date.Precision != "year" || date.Qualifier != "exact" {
			continue
		}
		yearFound = true
		expression, err := dateexpr.Parse(dateexpr.Input{
			Raw: date.Raw, Calendar: date.Calendar, Precision: date.Precision, Qualifier: date.Qualifier,
		})
		if err != nil || expression.Earliest == nil || expression.Latest == nil {
			t.Fatalf("дата %q: разбор года: %v", date.Raw, err)
		}
		if expression.Earliest.Year() != expression.Latest.Year() ||
			expression.Earliest.Month() != 1 || expression.Earliest.Day() != 1 ||
			expression.Latest.Month() != 12 || expression.Latest.Day() != 31 {
			t.Errorf("дата %q: границы года %s…%s",
				date.Raw,
				expression.Earliest.Format("2006-01-02"),
				expression.Latest.Format("2006-01-02"))
		}
	}
	if !yearFound {
		t.Error("в демо-наборе не найдено ни одной даты с точностью year")
	}
}

// TestConvertDemoArchiveDateDefaults проверяет значения по умолчанию: пустые
// календарь, точность и квалификатор становятся unknown, а не угадываются.
func TestConvertDemoArchiveDateDefaults(t *testing.T) {
	demo := demoSet{
		Persons: []demoPerson{{
			Key:          "p1",
			Sex:          "male",
			LivingStatus: "deceased",
			Names:        []demoName{{Kind: "birth", Given: "Иван", Preferred: true}},
			Events:       []demoEvent{{Kind: "birth", Date: &demoDate{Raw: "1900"}}},
		}},
	}

	a, err := convertDemo(demo, "Тестовое дерево")
	if err != nil {
		t.Fatalf("convertDemo: %v", err)
	}
	if len(a.Dates) != 1 {
		t.Fatalf("дат %d, хотим одну", len(a.Dates))
	}
	date := a.Dates[0]
	if date.Calendar != "unknown" || date.Precision != "unknown" || date.Qualifier != "unknown" {
		t.Errorf("умолчания даты: calendar=%q precision=%q qualifier=%q, хотим unknown",
			date.Calendar, date.Precision, date.Qualifier)
	}
	if len(a.Persons) != 1 || a.Persons[0].BirthDateID == nil || *a.Persons[0].BirthDateID != date.ID {
		t.Error("дата рождения персоны не ссылается на дату события birth")
	}
}

// TestConvertDemoArchiveOtherEvents проверяет, что переносятся не только
// birth/death: остальные события персоны остаются событиями с участником.
func TestConvertDemoArchiveOtherEvents(t *testing.T) {
	demo := demoSet{
		Persons: []demoPerson{{
			Key:          "p1",
			Sex:          "female",
			LivingStatus: "deceased",
			Names:        []demoName{{Kind: "birth", Given: "Анна", Preferred: true}},
			Events: []demoEvent{
				{Kind: "birth", Date: &demoDate{Raw: "1700", Calendar: "julian", Precision: "year", Qualifier: "exact"}},
				{Kind: "residence", Date: &demoDate{Raw: "1720", Calendar: "julian", Precision: "year", Qualifier: "exact"}, Place: "Санкт-Петербург"},
			},
		}},
	}

	a, err := convertDemo(demo, "Тестовое дерево")
	if err != nil {
		t.Fatalf("convertDemo: %v", err)
	}
	if len(a.Events) != 2 {
		t.Fatalf("событий %d, хотим два", len(a.Events))
	}
	if a.Events[1].Kind != "residence" || a.Events[1].PlaceText != "Санкт-Петербург" {
		t.Errorf("дополнительное событие потеряно: %+v", a.Events[1])
	}
	if a.Events[0].Kind != "birth" || a.Persons[0].BirthDateID == nil ||
		*a.Persons[0].BirthDateID != *a.Events[0].DateID {
		t.Error("дата рождения не связана с событием birth")
	}
	if a.Persons[0].DeathDateID != nil {
		t.Error("у персоны без события death появилась дата смерти")
	}
	if len(a.Participants) != 2 {
		t.Errorf("участников событий %d, хотим два", len(a.Participants))
	}
}

// TestConvertDemoArchiveRejectsBrokenData проверяет, что конвертация не
// пропускает битые ссылки и явно называет место ошибки.
func TestConvertDemoArchiveRejectsBrokenData(t *testing.T) {
	person := func(key string) demoPerson {
		return demoPerson{
			Key:          key,
			Sex:          "male",
			LivingStatus: "deceased",
			Names:        []demoName{{Kind: "birth", Given: "Иван", Preferred: true}},
		}
	}

	tests := []struct {
		name string
		demo demoSet
		want string
	}{
		{
			name: "пустой key персоны",
			demo: demoSet{Persons: []demoPerson{person("")}},
			want: "пустой key",
		},
		{
			name: "повтор key персоны",
			demo: demoSet{Persons: []demoPerson{person("p1"), person("p1")}},
			want: "key повторяется",
		},
		{
			name: "неизвестный партнёр союза",
			demo: demoSet{
				Persons: []demoPerson{person("p1")},
				Unions:  []demoUnion{{Key: "u1", Kind: "marriage", Status: "current", Partners: []string{"p1", "nobody"}}},
			},
			want: `неизвестная персона "nobody"`,
		},
		{
			name: "партнёр повторён в союзе",
			demo: demoSet{
				Persons: []demoPerson{person("p1")},
				Unions:  []demoUnion{{Key: "u1", Kind: "marriage", Status: "current", Partners: []string{"p1", "p1"}}},
			},
			want: "указана дважды",
		},
		{
			name: "неизвестный родитель",
			demo: demoSet{
				Persons: []demoPerson{person("p1")},
				Links:   []demoLink{{Parent: "nobody", Child: "p1", Kind: "biological", Certainty: "confirmed"}},
			},
			want: "неизвестный родитель",
		},
		{
			name: "неизвестный ребёнок",
			demo: demoSet{
				Persons: []demoPerson{person("p1")},
				Links:   []demoLink{{Parent: "p1", Child: "nobody", Kind: "biological", Certainty: "confirmed"}},
			},
			want: "неизвестный ребёнок",
		},
		{
			name: "связь персоны с самой собой",
			demo: demoSet{
				Persons: []demoPerson{person("p1")},
				Links:   []demoLink{{Parent: "p1", Child: "p1", Kind: "biological", Certainty: "confirmed"}},
			},
			want: "родителем самой себе",
		},
		{
			name: "пустой kind события",
			demo: demoSet{Persons: []demoPerson{{
				Key:          "p1",
				Sex:          "male",
				LivingStatus: "deceased",
				Events:       []demoEvent{{Kind: ""}},
			}}},
			want: "пустой kind",
		},
		{
			name: "пустая строка даты",
			demo: demoSet{Persons: []demoPerson{{
				Key:          "p1",
				Sex:          "male",
				LivingStatus: "deceased",
				Events:       []demoEvent{{Kind: "birth", Date: &demoDate{}}},
			}}},
			want: "пустая исходная строка даты",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := convertDemo(tc.demo, "Тестовое дерево")
			if err == nil {
				t.Fatal("ожидали ошибку, получили nil")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("ошибка %q не содержит %q", err, tc.want)
			}
		})
	}
}
