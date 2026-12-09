package archive

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/authz"
	"github.com/google/uuid"
)

// privacySeed — идентификаторы сущностей дерева с живой, умершей и
// unknown-персонами.
type privacySeed struct {
	deceased, living, unknown             uuid.UUID
	deceasedName, livingName, unknownName uuid.UUID

	linkToLiving, linkToUnknown uuid.UUID
	unionWithLiving             uuid.UUID
	unionWithUnknown            uuid.UUID

	livingOnlyEvent   uuid.UUID
	mixedEvent        uuid.UUID
	deceasedOnlyEvent uuid.UUID
	emptyEvent        uuid.UUID

	livingDate, deceasedDate, unknownDate uuid.UUID
}

// insertPrivacyPerson создаёт персону с одним именем напрямую в таблицах:
// доменные сервисы person/family в пакете архивов не используются, а состав
// статусов нужен точный.
func (f *dbFixture) insertPrivacyPerson(treeID uuid.UUID, given, surname, status string) (uuid.UUID, uuid.UUID) {
	f.t.Helper()
	ctx := f.t.Context()
	personID, nameID := uuid.New(), uuid.New()

	if _, err := f.pool.Exec(ctx, `
INSERT INTO person (id, tree_id, sex, living_status, visibility)
VALUES ($1, $2, 'unknown', $3, 'tree')`, personID, treeID, status); err != nil {
		f.t.Fatalf("создать персону %q: %v", given, err)
	}
	fullText := strings.ToLower(given + " " + surname)
	if _, err := f.pool.Exec(ctx, `
INSERT INTO person_name (id, tree_id, person_id, kind, given, surname, is_preferred, full_text)
VALUES ($1, $2, $3, 'birth', $4, $5, true, $6)`,
		nameID, treeID, personID, given, surname, fullText); err != nil {
		f.t.Fatalf("создать имя персоны %q: %v", given, err)
	}
	return personID, nameID
}

// insertPrivacyDate создаёт выражение даты с точностью до года.
func (f *dbFixture) insertPrivacyDate(treeID uuid.UUID, raw string) uuid.UUID {
	f.t.Helper()
	id := uuid.New()
	if _, err := f.pool.Exec(f.t.Context(), `
INSERT INTO date_expression
       (id, tree_id, raw_text, calendar, precision, qualifier, earliest_date, latest_date)
VALUES ($1, $2, $3, 'gregorian', 'year', 'exact', ($3::text)::date, ($3::text)::date)`,
		id, treeID, raw); err != nil {
		f.t.Fatalf("создать дату %q: %v", raw, err)
	}
	return id
}

// seedPrivacyTree засевает дерево тремя персонами и всеми видами связей с
// живой персоной: имя, дата, связь, союз, событие только с живым участником и
// смешанное событие.
func (f *dbFixture) seedPrivacyTree(treeID uuid.UUID) privacySeed {
	f.t.Helper()
	ctx := f.t.Context()

	var seed privacySeed
	seed.deceased, seed.deceasedName = f.insertPrivacyPerson(treeID, "Умерший", "Романов", "deceased")
	seed.living, seed.livingName = f.insertPrivacyPerson(treeID, "Живой", "Секретов", "living")
	seed.unknown, seed.unknownName = f.insertPrivacyPerson(treeID, "Неизвестный", "Романов", "unknown")

	seed.livingDate = f.insertPrivacyDate(treeID, "1990-01-01")
	seed.deceasedDate = f.insertPrivacyDate(treeID, "1950-01-01")
	seed.unknownDate = f.insertPrivacyDate(treeID, "1985-01-01")
	for _, update := range []struct {
		personID uuid.UUID
		column   string
		dateID   uuid.UUID
	}{
		{seed.living, "birth_date_id", seed.livingDate},
		{seed.deceased, "death_date_id", seed.deceasedDate},
		{seed.unknown, "birth_date_id", seed.unknownDate},
	} {
		if _, err := f.pool.Exec(ctx,
			`UPDATE person SET `+update.column+` = $2 WHERE id = $1`, update.personID, update.dateID); err != nil {
			f.t.Fatalf("привязать дату к персоне: %v", err)
		}
	}

	insertLink := func(parentID, childID uuid.UUID) uuid.UUID {
		id := uuid.New()
		if _, err := f.pool.Exec(ctx, `
INSERT INTO parent_child_link (id, tree_id, parent_id, child_id, kind, certainty)
VALUES ($1, $2, $3, $4, 'biological', 'confirmed')`, id, treeID, parentID, childID); err != nil {
			f.t.Fatalf("создать связь: %v", err)
		}
		return id
	}
	seed.linkToLiving = insertLink(seed.deceased, seed.living)
	seed.linkToUnknown = insertLink(seed.deceased, seed.unknown)

	insertUnion := func(partners ...uuid.UUID) uuid.UUID {
		unionID := uuid.New()
		if _, err := f.pool.Exec(ctx, `
INSERT INTO family_union (id, tree_id, kind, status)
VALUES ($1, $2, 'marriage', 'current')`, unionID, treeID); err != nil {
			f.t.Fatalf("создать союз: %v", err)
		}
		for position, personID := range partners {
			if _, err := f.pool.Exec(ctx, `
INSERT INTO family_partner (union_id, person_id, role, position)
VALUES ($1, $2, 'partner', $3)`, unionID, personID, position+1); err != nil {
				f.t.Fatalf("добавить участника союза: %v", err)
			}
		}
		return unionID
	}
	seed.unionWithLiving = insertUnion(seed.deceased, seed.living)
	seed.unionWithUnknown = insertUnion(seed.deceased, seed.unknown)

	insertEvent := func(kind string, dateID *uuid.UUID, description string) uuid.UUID {
		eventID := uuid.New()
		if _, err := f.pool.Exec(ctx, `
INSERT INTO genealogy_event (id, tree_id, kind, date_id, description)
VALUES ($1, $2, $3, $4, $5)`, eventID, treeID, kind, dateID, description); err != nil {
			f.t.Fatalf("создать событие %q: %v", kind, err)
		}
		return eventID
	}
	seed.livingOnlyEvent = insertEvent("residence", &seed.livingDate, "событие только живого")
	seed.mixedEvent = insertEvent("marriage", &seed.deceasedDate, "смешанное событие")
	seed.deceasedOnlyEvent = insertEvent("death", nil, "событие умершего")
	seed.emptyEvent = insertEvent("occupation", nil, "событие без участников")

	insertParticipant := func(eventID, personID uuid.UUID, role string, position int) {
		if _, err := f.pool.Exec(ctx, `
INSERT INTO event_participant (event_id, person_id, role, position)
VALUES ($1, $2, $3, $4)`, eventID, personID, role, position); err != nil {
			f.t.Fatalf("добавить участника события: %v", err)
		}
	}
	insertParticipant(seed.livingOnlyEvent, seed.living, "subject", 1)
	insertParticipant(seed.mixedEvent, seed.deceased, "spouse", 1)
	insertParticipant(seed.mixedEvent, seed.living, "spouse", 2)
	insertParticipant(seed.deceasedOnlyEvent, seed.deceased, "subject", 1)

	return seed
}

// TestExportPrivacyDB проверяет экспорт на реальной PostgreSQL: редактор
// получает архив без живых персон и связанных с ними данных, администратор —
// полный архив. Сокращённый архив помечен privacy.livingExcluded и
// импортируется без живых персон.
func TestExportPrivacyDB(t *testing.T) {
	f := newDBFixture(t)
	ctx := f.t.Context()
	owner := f.user()
	tree := f.tree(owner, "Приватность архива")
	seed := f.seedPrivacyTree(tree.ID)

	editor := f.user()
	f.addMember(tree.ID, editor, authz.RoleEditor)
	viewer := f.user()
	f.addMember(tree.ID, viewer, authz.RoleViewer)
	researcher := f.user()
	f.addMember(tree.ID, researcher, authz.RoleResearcher)

	t.Run("tree_admin получает полный архив", func(t *testing.T) {
		full, err := f.service.Export(ctx, owner, tree.ID)
		if err != nil {
			t.Fatalf("экспорт администратором: %v", err)
		}
		if full.Privacy != nil {
			t.Errorf("у администратора появился privacy: %+v", full.Privacy)
		}
		if !archiveHasPerson(full, seed.living) {
			t.Fatal("живая персона не попала в полный архив")
		}
		if !archiveHasName(full, seed.livingName) {
			t.Fatal("имя живой персоны не попало в полный архив")
		}
		if !archiveHasLink(full, seed.linkToLiving) {
			t.Fatal("связь с живой персоной не попала в полный архив")
		}
		if !archiveHasEvent(full, seed.livingOnlyEvent) {
			t.Fatal("событие только живого не попало в полный архив")
		}
		if !archiveHasDate(full, seed.livingDate) {
			t.Fatal("дата живой персоны не попала в полный архив")
		}
		if len(full.Persons) != 3 || len(full.Names) != 3 || len(full.Links) != 2 ||
			len(full.Unions) != 2 || len(full.Partners) != 4 || len(full.Events) != 4 ||
			len(full.Participants) != 4 || len(full.Dates) != 3 {
			t.Errorf("состав полного архива: persons=%d names=%d links=%d unions=%d partners=%d events=%d participants=%d dates=%d",
				len(full.Persons), len(full.Names), len(full.Links), len(full.Unions),
				len(full.Partners), len(full.Events), len(full.Participants), len(full.Dates))
		}
	})

	var filtered Archive
	t.Run("editor получает архив без живых", func(t *testing.T) {
		var err error
		filtered, err = f.service.Export(ctx, editor, tree.ID)
		if err != nil {
			t.Fatalf("экспорт редактором: %v", err)
		}
		if filtered.Privacy == nil || !filtered.Privacy.LivingExcluded {
			t.Fatalf("privacy редактора = %+v, хотим livingExcluded", filtered.Privacy)
		}
		if archiveHasPerson(filtered, seed.living) {
			t.Error("живая персона попала в архив редактора")
		}
		if archiveHasName(filtered, seed.livingName) {
			t.Error("имя живой персоны попало в архив редактора")
		}
		if archiveHasLink(filtered, seed.linkToLiving) {
			t.Error("связь с живой персоной попала в архив редактора")
		}
		if archiveHasEvent(filtered, seed.livingOnlyEvent) {
			t.Error("событие только живого попало в архив редактора")
		}
		if archiveHasDate(filtered, seed.livingDate) {
			t.Error("дата живой персоны попала в архив редактора")
		}
		for _, participant := range filtered.Participants {
			if participant.PersonID == seed.living {
				t.Errorf("живая персона осталась участником события: %+v", participant)
			}
		}
		for _, partner := range filtered.Partners {
			if partner.PersonID == seed.living {
				t.Errorf("живая персона осталась участником союза: %+v", partner)
			}
		}

		// Видимые персоны, их имена и данные остаются.
		for _, expected := range []struct {
			name string
			id   uuid.UUID
		}{
			{"умершая персона", seed.deceased},
			{"персона с неизвестным статусом", seed.unknown},
		} {
			if !archiveHasPerson(filtered, expected.id) {
				t.Errorf("%s потерялась из архива", expected.name)
			}
		}
		if !archiveHasName(filtered, seed.unknownName) {
			t.Error("имя персоны с неизвестным статусом потерялось")
		}
		if !archiveHasLink(filtered, seed.linkToUnknown) {
			t.Error("связь с персоной неизвестного статуса потерялась")
		}
		for _, eventID := range []uuid.UUID{seed.mixedEvent, seed.deceasedOnlyEvent, seed.emptyEvent} {
			if !archiveHasEvent(filtered, eventID) {
				t.Errorf("видимое событие %s потерялось", eventID)
			}
		}
		if len(filtered.Persons) != 2 || len(filtered.Names) != 2 || len(filtered.Links) != 1 ||
			len(filtered.Unions) != 2 || len(filtered.Partners) != 3 || len(filtered.Events) != 3 ||
			len(filtered.Participants) != 2 || len(filtered.Dates) != 2 {
			t.Errorf("состав сокращённого архива: persons=%d names=%d links=%d unions=%d partners=%d events=%d participants=%d dates=%d",
				len(filtered.Persons), len(filtered.Names), len(filtered.Links), len(filtered.Unions),
				len(filtered.Partners), len(filtered.Events), len(filtered.Participants), len(filtered.Dates))
		}

		// Ни имени, ни фамилии живой персоны нет ни в одном поле архива.
		data, err := json.Marshal(filtered)
		if err != nil {
			t.Fatalf("закодировать сокращённый архив: %v", err)
		}
		if strings.Contains(string(data), "Секретов") || strings.Contains(string(data), "Живой") {
			t.Errorf("в JSON сокращённого архива остались данные живой персоны: %s", data)
		}

		// Сокращённый архив целостен: подготовка к импорту не находит битых
		// ссылок.
		if _, err := prepareArchive(filtered); err != nil {
			t.Fatalf("сокращённый архив не готов к импорту: %v", err)
		}
	})

	t.Run("viewer и researcher не получают архив", func(t *testing.T) {
		for _, member := range []struct {
			role authz.Role
			user uuid.UUID
		}{
			{authz.RoleViewer, viewer},
			{authz.RoleResearcher, researcher},
		} {
			if _, err := f.service.Export(ctx, member.user, tree.ID); !errors.Is(err, ErrForbidden) {
				t.Fatalf("%s: экспорт = %v, хотим ErrForbidden", member.role, err)
			}
		}
	})

	t.Run("сокращённый архив импортируется без живых", func(t *testing.T) {
		importer := f.user()
		imported, stats, err := f.service.Import(ctx, importer, filtered)
		if err != nil {
			t.Fatalf("импорт сокращённого архива: %v", err)
		}
		f.treeIDs = append(f.treeIDs, imported.ID)

		if stats.Persons != len(filtered.Persons) || stats.Events != len(filtered.Events) {
			t.Errorf("статистика импорта не совпала с сокращённым архивом: %+v", stats)
		}
		var living int
		if err := f.pool.QueryRow(ctx, `
SELECT count(*) FROM person WHERE tree_id = $1 AND living_status = 'living'`,
			imported.ID).Scan(&living); err != nil {
			t.Fatalf("посчитать живых в новом дереве: %v", err)
		}
		if living != 0 {
			t.Errorf("в импортированном дереве живых персон %d, хотим 0", living)
		}
		var livingNames int
		if err := f.pool.QueryRow(ctx, `
SELECT count(*) FROM person_name WHERE tree_id = $1 AND given = 'Живой' AND surname = 'Секретов'`,
			imported.ID).Scan(&livingNames); err != nil {
			t.Fatalf("посчитать имена живой персоны в новом дереве: %v", err)
		}
		if livingNames != 0 {
			t.Errorf("в импортированном дереве осталось имён живой персоны: %d", livingNames)
		}
	})
}
