package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/archive"
	"github.com/google/uuid"
)

// Конвертация демо-набора в формат резервного архива LINORIAN.
//
// Демо-набор fixtures/demo/romanovs.json хранит ссылки стабильными строковыми
// ключами (`key` персоны, `parent`/`child`, `partners`), а архив
// linorian-archive/1 — UUID и ссылки по ним. Поэтому конвертация строит карту
// key → новый UUID и переносит все сущности, проверяя, что каждая ссылка
// указывает на существующую персону.
//
// Даты переносятся из демо-схемы как есть: исходная строка (`raw`), календарь,
// точность и квалификатор. Границы earliest/latest не вычисляются — их выводит
// archive.Service.Import тем же разбором dateexpr, что и остальной API.
//
// Функция convertDemo чистая: не читает файлов и не ходит в базу. Чтение файла
// вынесено в loadDemoArchive, чтобы преобразование можно было проверять тестами
// без PostgreSQL.

// demoSet — верхний уровень демо-набора. Описание схемы — fixtures/demo/README.md.
type demoSet struct {
	Title       string       `json:"title"`
	Description string       `json:"description"`
	Persons     []demoPerson `json:"persons"`
	Unions      []demoUnion  `json:"unions"`
	Links       []demoLink   `json:"links"`
}

// demoPerson — персона демо-набора: стабильный ключ, пол, статус, имена и события.
type demoPerson struct {
	Key          string      `json:"key"`
	Sex          string      `json:"sex"`
	LivingStatus string      `json:"livingStatus"`
	Names        []demoName  `json:"names"`
	Events       []demoEvent `json:"events"`
}

// demoName — вариант имени персоны.
type demoName struct {
	Kind       string `json:"kind"`
	Given      string `json:"given"`
	Surname    string `json:"surname"`
	Patronymic string `json:"patronymic"`
	Language   string `json:"language"`
	Preferred  bool   `json:"preferred"`
}

// demoEvent — событие персоны с необязательной датой и местом.
type demoEvent struct {
	Kind  string    `json:"kind"`
	Date  *demoDate `json:"date"`
	Place string    `json:"place"`
}

// demoDate — дата демо-набора. Это не одно поле DATE: исходная строка,
// календарь, точность и квалификатор хранятся раздельно.
type demoDate struct {
	Raw       string `json:"raw"`
	Calendar  string `json:"calendar"`
	Precision string `json:"precision"`
	Qualifier string `json:"qualifier"`
}

// demoUnion — семейный союз: тип, статус, участники и необязательная дата начала.
type demoUnion struct {
	Key      string    `json:"key"`
	Kind     string    `json:"kind"`
	Status   string    `json:"status"`
	Partners []string  `json:"partners"`
	Start    *demoDate `json:"start"`
}

// demoLink — связь родитель–ребёнок, заданная ключами персон.
type demoLink struct {
	Parent    string `json:"parent"`
	Child     string `json:"child"`
	Kind      string `json:"kind"`
	Certainty string `json:"certainty"`
}

// loadDemoArchive читает и разбирает демо-набор с диска. Пустой список персон —
// ошибка: импортировать пустое дерево через seed не нужно, а молчаливое
// «успешно загружено 0 персон» скрыло бы опечатку в пути или схеме.
func loadDemoArchive(path string) (demoSet, error) {
	file, err := os.Open(path)
	if err != nil {
		return demoSet{}, fmt.Errorf("открыть демо-набор: %w", err)
	}
	defer func() { _ = file.Close() }()

	decoder := json.NewDecoder(file)
	var demo demoSet
	if err := decoder.Decode(&demo); err != nil {
		return demoSet{}, fmt.Errorf("разобрать демо-набор %s: %w", path, err)
	}
	// Второй JSON-документ в файле — почти наверняка ошибка склейки: лучше
	// отказаться, чем тихо загрузить только первый.
	var extra json.RawMessage
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return demoSet{}, fmt.Errorf("демо-набор %s: после JSON-объекта есть лишние данные", path)
	}
	if len(demo.Persons) == 0 {
		return demoSet{}, fmt.Errorf("демо-набор %s не содержит персон", path)
	}
	return demo, nil
}

// convertDemo превращает демо-набор в архив для archive.Service.Import.
// Имя дерева приходит извне; владельца задаёт импорт, а видимость по умолчанию
// приватная — публиковать демо-данные молча нельзя.
func convertDemo(demo demoSet, treeName string) (archive.Archive, error) {
	a := archive.Archive{
		SchemaVersion: archive.FormatVersion,
		ExportedAt:    time.Now().UTC(),
		Tree: archive.TreeInfo{
			Name:       strings.TrimSpace(treeName),
			Visibility: "private",
		},
	}

	personIDs := make(map[string]uuid.UUID, len(demo.Persons))

	for i, dp := range demo.Persons {
		key := strings.TrimSpace(dp.Key)
		if key == "" {
			return archive.Archive{}, fmt.Errorf("персона #%d: пустой key", i+1)
		}
		if _, exists := personIDs[key]; exists {
			return archive.Archive{}, fmt.Errorf("персона %q: key повторяется", key)
		}

		person := archive.Person{
			ID:           uuid.New(),
			Sex:          strings.TrimSpace(dp.Sex),
			LivingStatus: strings.TrimSpace(dp.LivingStatus),
			Visibility:   "tree",
		}
		personIDs[key] = person.ID

		for _, dn := range dp.Names {
			a.Names = append(a.Names, archive.Name{
				ID:         uuid.New(),
				PersonID:   person.ID,
				Kind:       strings.TrimSpace(dn.Kind),
				Given:      strings.TrimSpace(dn.Given),
				Surname:    strings.TrimSpace(dn.Surname),
				Patronymic: strings.TrimSpace(dn.Patronymic),
				Language:   strings.TrimSpace(dn.Language),
				Preferred:  dn.Preferred,
			})
		}

		birthSeen, deathSeen := false, false
		for j, de := range dp.Events {
			kind := strings.TrimSpace(de.Kind)
			if kind == "" {
				return archive.Archive{}, fmt.Errorf("персона %q, событие #%d: пустой kind", key, j+1)
			}

			event := archive.Event{
				ID:        uuid.New(),
				Kind:      kind,
				PlaceText: strings.TrimSpace(de.Place),
			}
			if de.Date != nil {
				date, err := demoDateToArchive(*de.Date,
					fmt.Sprintf("персона %q, событие %q", key, kind))
				if err != nil {
					return archive.Archive{}, err
				}
				a.Dates = append(a.Dates, date)
				event.DateID = uuidPtr(date.ID)
			}

			switch kind {
			case "birth":
				if birthSeen {
					return archive.Archive{}, fmt.Errorf("персона %q: больше одного события birth", key)
				}
				birthSeen = true
				person.BirthDateID = event.DateID
			case "death":
				if deathSeen {
					return archive.Archive{}, fmt.Errorf("персона %q: больше одного события death", key)
				}
				deathSeen = true
				person.DeathDateID = event.DateID
			}

			a.Events = append(a.Events, event)
			a.Participants = append(a.Participants, archive.Participant{
				EventID:  event.ID,
				PersonID: person.ID,
				Role:     "subject",
				Position: 0,
			})
		}

		a.Persons = append(a.Persons, person)
	}

	for i, du := range demo.Unions {
		key := strings.TrimSpace(du.Key)
		if key == "" {
			return archive.Archive{}, fmt.Errorf("союз #%d: пустой key", i+1)
		}

		union := archive.Union{
			ID:     uuid.New(),
			Kind:   strings.TrimSpace(du.Kind),
			Status: strings.TrimSpace(du.Status),
		}
		if du.Start != nil {
			date, err := demoDateToArchive(*du.Start, fmt.Sprintf("союз %q, дата начала", key))
			if err != nil {
				return archive.Archive{}, err
			}
			a.Dates = append(a.Dates, date)
			union.StartDateID = uuidPtr(date.ID)
		}
		a.Unions = append(a.Unions, union)

		role := "partner"
		if union.Kind == "marriage" {
			role = "spouse"
		}
		seenPartners := make(map[string]bool, len(du.Partners))
		for position, rawPartner := range du.Partners {
			partnerKey := strings.TrimSpace(rawPartner)
			personID, ok := personIDs[partnerKey]
			if !ok {
				return archive.Archive{}, fmt.Errorf("союз %q: неизвестная персона %q", key, rawPartner)
			}
			if seenPartners[partnerKey] {
				return archive.Archive{}, fmt.Errorf("союз %q: персона %q указана дважды", key, partnerKey)
			}
			seenPartners[partnerKey] = true
			a.Partners = append(a.Partners, archive.Partner{
				UnionID:  union.ID,
				PersonID: personID,
				Role:     role,
				Position: position,
			})
		}
	}

	for i, dl := range demo.Links {
		parentKey := strings.TrimSpace(dl.Parent)
		childKey := strings.TrimSpace(dl.Child)
		parentID, ok := personIDs[parentKey]
		if !ok {
			return archive.Archive{}, fmt.Errorf("связь #%d: неизвестный родитель %q", i+1, dl.Parent)
		}
		childID, ok := personIDs[childKey]
		if !ok {
			return archive.Archive{}, fmt.Errorf("связь #%d: неизвестный ребёнок %q", i+1, dl.Child)
		}
		if parentID == childID {
			return archive.Archive{}, fmt.Errorf("связь #%d: персона %q не может быть родителем самой себе",
				i+1, parentKey)
		}
		a.Links = append(a.Links, archive.Link{
			ID:        uuid.New(),
			ParentID:  parentID,
			ChildID:   childID,
			Kind:      strings.TrimSpace(dl.Kind),
			Certainty: strings.TrimSpace(dl.Certainty),
		})
	}

	return a, nil
}

// demoDateToArchive переносит дату демо-набора в архив. Пустые календарь,
// точность и квалификатор получают "unknown": домен не угадывает значения.
func demoDateToArchive(d demoDate, what string) (archive.Date, error) {
	raw := strings.TrimSpace(d.Raw)
	if raw == "" {
		return archive.Date{}, fmt.Errorf("%s: пустая исходная строка даты (raw)", what)
	}
	return archive.Date{
		ID:        uuid.New(),
		Raw:       raw,
		Calendar:  enumOrDefault(d.Calendar),
		Precision: enumOrDefault(d.Precision),
		Qualifier: enumOrDefault(d.Qualifier),
	}, nil
}

// enumOrDefault обрезает строку и подставляет "unknown" для пустого значения.
func enumOrDefault(raw string) string {
	if value := strings.TrimSpace(raw); value != "" {
		return value
	}
	return "unknown"
}

// uuidPtr возвращает указатель на идентификатор для необязательных ссылок архива.
func uuidPtr(id uuid.UUID) *uuid.UUID {
	return &id
}
