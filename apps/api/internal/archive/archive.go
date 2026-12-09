// Package archive — нативный резервный архив дерева LINORIAN: полный экспорт
// дерева в JSON (формат linorian-archive/1) и импорт архива новым деревом.
//
// Архив — это не GEDCOM и не публикация: он предназначен для переноса и
// восстановления собственного дерева. Внутри — все живые (не мягко удалённые)
// сущности дерева: персоны, варианты имён, семейные союзы и их участники,
// связи родитель–ребёнок, события и их участники, а также выражения дат,
// на которые эти сущности ссылаются. Идентификаторы — исходные UUID, связи —
// по этим идентификаторам, поэтому архив самодостаточен.
//
// Импорт всегда создаёт НОВОЕ дерево текущего пользователя и переносит все
// сущности с новыми идентификаторами, восстанавливая связи по карте
// старый→новый. Один архив можно импортировать многократно: каждый импорт
// даёт независимое дерево и не трогает исходное.
//
// Приватность. Экспорт доступен только участнику с правом tree.update
// (tree_admin и editor): просмотрщик и исследователь получают отказ. Мягко
// удалённые сущности в архив не попадают, как и данные чужих деревьев. Если
// экспорт выполняет не tree_admin, из архива исключаются живые персоны и всё,
// что ссылается только на них; такой архив помечается блоком privacy с
// livingExcluded = true. Импорт не меняется: он принимает и полный, и
// сокращённый архив.
//
// Пакет не знает о HTTP: разбор запросов и коды ответов — в handler.go,
// операции с PostgreSQL — в store.go, проверка целостности архива — здесь.
package archive

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/dateexpr"
	"github.com/google/uuid"
)

// FormatVersion — версия формата архива. Архив с другой версией отклоняется:
// совместимость форматов — явное решение, а не молчаливое угадывание.
const FormatVersion = 1

// MaxPersons — верхняя граница числа персон в одном архиве. Лимит защищает
// импорт от случайного (или злонамеренного) файла, который положит процесс:
// настоящие деревья первого релиза заметно меньше.
const MaxPersons = 100_000

// maxTreeNameLength — предел имени дерева в символах, как в пакете trees.
const maxTreeNameLength = 160

// Ошибки доменного слоя. HTTP-слой переводит их в статусы, не раскрывая
// существование чужих деревьев.
var (
	// ErrNotFound — дерево не найдено или недоступно пользователю.
	ErrNotFound = errors.New("archive: не найдено")
	// ErrForbidden — дерево видно пользователю, но выгружать его нельзя.
	ErrForbidden = errors.New("archive: действие запрещено")
	// ErrValidation — архив или параметры запроса некорректны.
	ErrValidation = errors.New("archive: некорректные данные")
	// ErrConflict — архив противоречит ограничениям хранилища (уникальность).
	ErrConflict = errors.New("archive: конфликт данных")
)

// Archive — содержимое резервного архива. Все сущности принадлежат одному
// дереву, поэтому tree_id внутри них не дублируется.
type Archive struct {
	SchemaVersion int           `json:"schemaVersion"`
	ExportedAt    time.Time     `json:"exportedAt"`
	Tree          TreeInfo      `json:"tree"`
	Privacy       *PrivacyInfo  `json:"privacy,omitempty"`
	Persons       []Person      `json:"persons"`
	Names         []Name        `json:"names"`
	Unions        []Union       `json:"unions"`
	Partners      []Partner     `json:"partners"`
	Links         []Link        `json:"links"`
	Events        []Event       `json:"events"`
	Participants  []Participant `json:"participants"`
	Dates         []Date        `json:"dates"`
}

// PrivacyInfo — ограничения приватности, с которыми собран архив. Блок
// появляется, если экспорт выполнил не tree_admin: живые персоны и связанные
// с ними данные в архив не попали. Администратор дерева получает полный архив
// без этого блока.
type PrivacyInfo struct {
	LivingExcluded bool `json:"livingExcluded"`
}

// TreeInfo — параметры дерева, которые переносятся архивом. Владелец и
// служебные метки не переносятся: при импорте владельцем становится текущий
// пользователь.
type TreeInfo struct {
	Name       string `json:"name"`
	Visibility string `json:"visibility"`
}

// Person — персона дерева. Даты рождения и смерти задаются ссылками на
// элементы Dates; nil — дата не указана.
type Person struct {
	ID           uuid.UUID  `json:"id"`
	Sex          string     `json:"sex"`
	LivingStatus string     `json:"livingStatus"`
	Visibility   string     `json:"visibility"`
	BirthDateID  *uuid.UUID `json:"birthDateId,omitempty"`
	DeathDateID  *uuid.UUID `json:"deathDateId,omitempty"`
	Notes        string     `json:"notes,omitempty"`
}

// Name — вариант имени персоны. FullText — нормализованная строка поиска; если
// её нет в архиве, импорт вычисляет её из частей имени.
type Name struct {
	ID         uuid.UUID `json:"id"`
	PersonID   uuid.UUID `json:"personId"`
	Kind       string    `json:"kind"`
	Given      string    `json:"given,omitempty"`
	Surname    string    `json:"surname,omitempty"`
	Patronymic string    `json:"patronymic,omitempty"`
	Language   string    `json:"language,omitempty"`
	Script     string    `json:"script,omitempty"`
	Preferred  bool      `json:"preferred"`
	FullText   string    `json:"fullText,omitempty"`
}

// Union — семейный союз. Даты начала и окончания — ссылки на элементы Dates.
type Union struct {
	ID          uuid.UUID  `json:"id"`
	Kind        string     `json:"kind"`
	Status      string     `json:"status"`
	StartDateID *uuid.UUID `json:"startDateId,omitempty"`
	EndDateID   *uuid.UUID `json:"endDateId,omitempty"`
	PlaceText   string     `json:"placeText,omitempty"`
	Notes       string     `json:"notes,omitempty"`
}

// Partner — участник союза. Пара (unionId, personId) уникальна, как в базе.
type Partner struct {
	UnionID  uuid.UUID `json:"unionId"`
	PersonID uuid.UUID `json:"personId"`
	Role     string    `json:"role"`
	Position int       `json:"position"`
}

// Link — типизированная связь родитель–ребёнок. Certainty — достоверность
// связи, а не «вероятность истинности».
type Link struct {
	ID        uuid.UUID `json:"id"`
	ParentID  uuid.UUID `json:"parentId"`
	ChildID   uuid.UUID `json:"childId"`
	Kind      string    `json:"kind"`
	Certainty string    `json:"certainty"`
	Notes     string    `json:"notes,omitempty"`
}

// Event — событие дерева. Дата задаётся ссылкой на элемент Dates.
type Event struct {
	ID          uuid.UUID  `json:"id"`
	Kind        string     `json:"kind"`
	CustomKind  string     `json:"customKind,omitempty"`
	DateID      *uuid.UUID `json:"dateId,omitempty"`
	PlaceText   string     `json:"placeText,omitempty"`
	Description string     `json:"description,omitempty"`
}

// Participant — участник события с ролью. Пара (eventId, personId, role)
// уникальна, как в базе.
type Participant struct {
	EventID  uuid.UUID `json:"eventId"`
	PersonID uuid.UUID `json:"personId"`
	Role     string    `json:"role"`
	Position int       `json:"position"`
}

// Date — выражение даты. Raw хранится всегда; Earliest/Latest — нормализованный
// интервал в формате YYYY-MM-DD, если он известен. Импорт сохраняет исходную
// строку и границы, а при их отсутствии выводит границы из Raw тем же
// разбором, что и остальной API.
type Date struct {
	ID        uuid.UUID `json:"id"`
	Raw       string    `json:"raw"`
	Calendar  string    `json:"calendar"`
	Precision string    `json:"precision"`
	Qualifier string    `json:"qualifier"`
	Earliest  *string   `json:"earliest,omitempty"`
	Latest    *string   `json:"latest,omitempty"`
	Comment   string    `json:"comment,omitempty"`
}

// dateLayout — формат дат архива: календарная дата без времени и зоны.
const dateLayout = "2006-01-02"

// Наборы допустимых значений повторяют CHECK-ограничения миграций 00006–00009
// и наборы пакета dateexpr. Пустое значение получает значение по умолчанию —
// так архив, собранный вручную (например, демо-набором), не требует заполнять
// каждое служебное поле.
var (
	treeVisibilities = valueSet("private", "public")

	sexValues           = valueSet("male", "female", "unknown")
	livingStatusValues  = valueSet("living", "deceased", "unknown")
	personVisibilities  = valueSet("tree", "private")
	nameKindValues      = valueSet("birth", "married", "alias", "patronymic", "religious", "other")
	unionKindValues     = valueSet("marriage", "partnership", "cohabitation", "unknown")
	unionStatusValues   = valueSet("current", "divorced", "widowed", "ended", "unknown")
	partnerRoleValues   = valueSet("partner", "spouse", "unknown")
	linkKindValues      = valueSet("biological", "adoptive", "step", "foster", "guardian", "donor", "social", "unknown")
	linkCertaintyValues = valueSet("confirmed", "probable", "disputed", "unknown")
	eventKindValues     = valueSet("birth", "death", "marriage", "divorce", "residence",
		"education", "occupation", "military", "migration", "award", "custom")
	participantRoleValues = valueSet("subject", "spouse", "child", "parent", "witness", "officiant", "other")

	calendarValues  = valueSet("gregorian", "julian", "unknown")
	precisionValues = valueSet("day", "month", "year", "decade", "century", "unknown")
	qualifierValues = valueSet("exact", "about", "before", "after", "between", "unknown")
)

// valueSet собирает набор допустимых значений.
func valueSet(values ...string) map[string]bool {
	set := make(map[string]bool, len(values))
	for _, value := range values {
		set[value] = true
	}
	return set
}

// invalidf возвращает ошибку валидации с подробностью: клиент должен понимать,
// какое место архива исправлять.
func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrValidation, fmt.Sprintf(format, args...))
}

// prepareArchive проверяет целостность архива и приводит его к каноническому
// виду: подставляет значения по умолчанию для пустых служебных полей,
// нормализует даты и вычисляет недостающие производные значения. Исходный
// архив не меняется.
//
// Проверяется: версия формата, непустое имя дерева, уникальность идентификаторов
// и ссылок между сущностями, отсутствие связи персоны с самой собой, лимит
// числа персон, допустимые значения перечислений. Порядок проходов совпадает
// с порядком ссылок: даты → персоны → имена → союзы → партнёры → связи →
// события → участники, поэтому к моменту проверки ссылок нужное множество
// идентификаторов уже собрано.
func prepareArchive(a Archive) (Archive, error) {
	if a.SchemaVersion != FormatVersion {
		return Archive{}, invalidf("schemaVersion: поддерживается только версия %d", FormatVersion)
	}

	out := a
	out.Tree.Name = strings.TrimSpace(a.Tree.Name)
	if out.Tree.Name == "" {
		return Archive{}, invalidf("tree.name не может быть пустым")
	}
	if len([]rune(out.Tree.Name)) > maxTreeNameLength {
		return Archive{}, invalidf("tree.name длиннее %d символов", maxTreeNameLength)
	}
	visibility, err := normalizeEnum(a.Tree.Visibility, "private", treeVisibilities, "tree.visibility")
	if err != nil {
		return Archive{}, err
	}
	out.Tree.Visibility = visibility

	if len(a.Persons) > MaxPersons {
		return Archive{}, invalidf("персон %d больше лимита %d", len(a.Persons), MaxPersons)
	}

	out.Dates = append([]Date(nil), a.Dates...)
	dateIDs := make(map[uuid.UUID]struct{}, len(out.Dates))
	for i := range out.Dates {
		if err := normalizeDate(&out.Dates[i], dateIDs); err != nil {
			return Archive{}, err
		}
	}

	out.Persons = append([]Person(nil), a.Persons...)
	personIDs := make(map[uuid.UUID]struct{}, len(out.Persons))
	for i := range out.Persons {
		p := &out.Persons[i]
		if err := addID(personIDs, p.ID, "person"); err != nil {
			return Archive{}, err
		}
		if p.Sex, err = normalizeEnum(p.Sex, "unknown", sexValues, "person.sex"); err != nil {
			return Archive{}, err
		}
		if p.LivingStatus, err = normalizeEnum(p.LivingStatus, "unknown", livingStatusValues, "person.livingStatus"); err != nil {
			return Archive{}, err
		}
		if p.Visibility, err = normalizeEnum(p.Visibility, "tree", personVisibilities, "person.visibility"); err != nil {
			return Archive{}, err
		}
		if err := requireDateRef(dateIDs, p.BirthDateID, "person.birthDateId"); err != nil {
			return Archive{}, err
		}
		if err := requireDateRef(dateIDs, p.DeathDateID, "person.deathDateId"); err != nil {
			return Archive{}, err
		}
	}

	out.Names = append([]Name(nil), a.Names...)
	nameIDs := make(map[uuid.UUID]struct{}, len(out.Names))
	for i := range out.Names {
		n := &out.Names[i]
		if err := addID(nameIDs, n.ID, "name"); err != nil {
			return Archive{}, err
		}
		if err := requireID(personIDs, n.PersonID, "name.personId"); err != nil {
			return Archive{}, err
		}
		if n.Kind, err = normalizeEnum(n.Kind, "other", nameKindValues, "name.kind"); err != nil {
			return Archive{}, err
		}
		if n.FullText == "" {
			n.FullText = nameFullText(*n)
		}
	}

	out.Unions = append([]Union(nil), a.Unions...)
	unionIDs := make(map[uuid.UUID]struct{}, len(out.Unions))
	for i := range out.Unions {
		u := &out.Unions[i]
		if err := addID(unionIDs, u.ID, "union"); err != nil {
			return Archive{}, err
		}
		if u.Kind, err = normalizeEnum(u.Kind, "unknown", unionKindValues, "union.kind"); err != nil {
			return Archive{}, err
		}
		if u.Status, err = normalizeEnum(u.Status, "unknown", unionStatusValues, "union.status"); err != nil {
			return Archive{}, err
		}
		if err := requireDateRef(dateIDs, u.StartDateID, "union.startDateId"); err != nil {
			return Archive{}, err
		}
		if err := requireDateRef(dateIDs, u.EndDateID, "union.endDateId"); err != nil {
			return Archive{}, err
		}
	}

	out.Partners = append([]Partner(nil), a.Partners...)
	partnerPairs := make(map[string]struct{}, len(out.Partners))
	for i := range out.Partners {
		p := &out.Partners[i]
		if err := requireID(unionIDs, p.UnionID, "partner.unionId"); err != nil {
			return Archive{}, err
		}
		if err := requireID(personIDs, p.PersonID, "partner.personId"); err != nil {
			return Archive{}, err
		}
		if p.Role, err = normalizeEnum(p.Role, "unknown", partnerRoleValues, "partner.role"); err != nil {
			return Archive{}, err
		}
		key := p.UnionID.String() + "|" + p.PersonID.String()
		if _, ok := partnerPairs[key]; ok {
			return Archive{}, invalidf("partner: участник %s повторён в союзе %s", p.PersonID, p.UnionID)
		}
		partnerPairs[key] = struct{}{}
	}

	out.Links = append([]Link(nil), a.Links...)
	linkIDs := make(map[uuid.UUID]struct{}, len(out.Links))
	linkTriples := make(map[string]struct{}, len(out.Links))
	for i := range out.Links {
		l := &out.Links[i]
		if err := addID(linkIDs, l.ID, "link"); err != nil {
			return Archive{}, err
		}
		if err := requireID(personIDs, l.ParentID, "link.parentId"); err != nil {
			return Archive{}, err
		}
		if err := requireID(personIDs, l.ChildID, "link.childId"); err != nil {
			return Archive{}, err
		}
		if l.ParentID == l.ChildID {
			return Archive{}, invalidf("link: персона %s не может быть родителем самой себе", l.ParentID)
		}
		if l.Kind, err = normalizeEnum(l.Kind, "unknown", linkKindValues, "link.kind"); err != nil {
			return Archive{}, err
		}
		if l.Certainty, err = normalizeEnum(l.Certainty, "unknown", linkCertaintyValues, "link.certainty"); err != nil {
			return Archive{}, err
		}
		// UNIQUE (tree_id, parent_id, child_id, kind): дерево у всего архива одно.
		key := l.ParentID.String() + "|" + l.ChildID.String() + "|" + l.Kind
		if _, ok := linkTriples[key]; ok {
			return Archive{}, invalidf("link: связь %s → %s (%s) повторена", l.ParentID, l.ChildID, l.Kind)
		}
		linkTriples[key] = struct{}{}
	}

	out.Events = append([]Event(nil), a.Events...)
	eventIDs := make(map[uuid.UUID]struct{}, len(out.Events))
	for i := range out.Events {
		e := &out.Events[i]
		if err := addID(eventIDs, e.ID, "event"); err != nil {
			return Archive{}, err
		}
		if e.Kind, err = requireEnum(e.Kind, eventKindValues, "event.kind"); err != nil {
			return Archive{}, err
		}
		e.CustomKind = strings.TrimSpace(e.CustomKind)
		if e.Kind == "custom" && e.CustomKind == "" {
			return Archive{}, invalidf("event: для типа custom нужен customKind")
		}
		if err := requireDateRef(dateIDs, e.DateID, "event.dateId"); err != nil {
			return Archive{}, err
		}
	}

	out.Participants = append([]Participant(nil), a.Participants...)
	participantTriples := make(map[string]struct{}, len(out.Participants))
	for i := range out.Participants {
		p := &out.Participants[i]
		if err := requireID(eventIDs, p.EventID, "participant.eventId"); err != nil {
			return Archive{}, err
		}
		if err := requireID(personIDs, p.PersonID, "participant.personId"); err != nil {
			return Archive{}, err
		}
		if p.Role, err = requireEnum(p.Role, participantRoleValues, "participant.role"); err != nil {
			return Archive{}, err
		}
		key := p.EventID.String() + "|" + p.PersonID.String() + "|" + p.Role
		if _, ok := participantTriples[key]; ok {
			return Archive{}, invalidf("participant: участник %s с ролью %s повторён в событии %s",
				p.PersonID, p.Role, p.EventID)
		}
		participantTriples[key] = struct{}{}
	}

	return out, nil
}

// normalizeDate проверяет и канонизирует одно выражение даты. Если обе границы
// отсутствуют, они выводятся из Raw тем же разбором dateexpr, что использует
// API: импорт демо-архива с одной исходной строкой получает нормализованный
// интервал. Неразобранная строка не ошибка — исходная форма важнее вычислений.
func normalizeDate(d *Date, ids map[uuid.UUID]struct{}) error {
	if err := addID(ids, d.ID, "date"); err != nil {
		return err
	}
	d.Raw = strings.TrimSpace(d.Raw)
	if d.Raw == "" {
		return invalidf("date: пустая исходная строка (raw)")
	}
	var err error
	if d.Calendar, err = normalizeEnum(d.Calendar, "unknown", calendarValues, "date.calendar"); err != nil {
		return err
	}
	if d.Precision, err = normalizeEnum(d.Precision, "unknown", precisionValues, "date.precision"); err != nil {
		return err
	}
	if d.Qualifier, err = normalizeEnum(d.Qualifier, "unknown", qualifierValues, "date.qualifier"); err != nil {
		return err
	}

	earliest, err := parseDateValue(d.Earliest)
	if err != nil {
		return err
	}
	latest, err := parseDateValue(d.Latest)
	if err != nil {
		return err
	}

	if earliest == nil && latest == nil {
		// Границы выводятся тем же разбором, что и в API. Явные «unknown»
		// precision/qualifier не передаются: пустое значение означает «как в
		// исходной строке», а unknown — «не указано», и тогда границы не
		// вычисляются. Для архивов, собранных вручную, это ожидаемое поведение.
		input := dateexpr.Input{Raw: d.Raw, Calendar: d.Calendar}
		if precision := strings.TrimSpace(d.Precision); precision != "" && precision != "unknown" {
			input.Precision = precision
		}
		if qualifier := strings.TrimSpace(d.Qualifier); qualifier != "" && qualifier != "unknown" {
			input.Qualifier = qualifier
		}
		if expression, parseErr := dateexpr.Parse(input); parseErr == nil {
			earliest = expression.Earliest
			latest = expression.Latest
		}
	}

	if earliest != nil && latest != nil && latest.Before(*earliest) {
		return invalidf("date %s: latest (%s) раньше earliest (%s)",
			d.ID, formatDateValue(*latest), formatDateValue(*earliest))
	}
	d.Earliest = formatDatePtr(earliest)
	d.Latest = formatDatePtr(latest)
	return nil
}

// normalizeEnum обрезает строку, подставляет значение по умолчанию для пустой
// строки и отклоняет неизвестное непустое значение.
func normalizeEnum(raw, fallback string, allowed map[string]bool, what string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return fallback, nil
	}
	if !allowed[value] {
		return "", invalidf("%s: неизвестное значение %q", what, raw)
	}
	return value, nil
}

// requireEnum — как normalizeEnum, но значение обязательно: пустая строка
// отклоняется.
func requireEnum(raw string, allowed map[string]bool, what string) (string, error) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", invalidf("%s: значение обязательно", what)
	}
	if !allowed[value] {
		return "", invalidf("%s: неизвестное значение %q", what, raw)
	}
	return value, nil
}

// addID проверяет, что идентификатор не пустой и не повторяется.
func addID(ids map[uuid.UUID]struct{}, id uuid.UUID, what string) error {
	if id == uuid.Nil {
		return invalidf("%s: пустой id", what)
	}
	if _, ok := ids[id]; ok {
		return invalidf("%s: повторяющийся id %s", what, id)
	}
	ids[id] = struct{}{}
	return nil
}

// requireID проверяет ссылку на существующий идентификатор.
func requireID(ids map[uuid.UUID]struct{}, id uuid.UUID, what string) error {
	if _, ok := ids[id]; !ok {
		return invalidf("%s: ссылка на несуществующий id %s", what, id)
	}
	return nil
}

// requireDateRef проверяет необязательную ссылку на дату.
func requireDateRef(dates map[uuid.UUID]struct{}, id *uuid.UUID, what string) error {
	if id == nil {
		return nil
	}
	return requireID(dates, *id, what)
}

// parseDateValue разбирает необязательную дату архива. Принимаются календарная
// дата YYYY-MM-DD и RFC 3339 (время отбрасывается): архив пишет первый формат,
// второй удобен при ручной сборке.
func parseDateValue(raw *string) (*time.Time, error) {
	if raw == nil {
		return nil, nil
	}
	value := strings.TrimSpace(*raw)
	if value == "" {
		return nil, nil
	}
	if parsed, err := time.Parse(dateLayout, value); err == nil {
		return &parsed, nil
	}
	if parsed, err := time.Parse(time.RFC3339, value); err == nil {
		date := time.Date(parsed.Year(), parsed.Month(), parsed.Day(), 0, 0, 0, 0, time.UTC)
		return &date, nil
	}
	return nil, invalidf("дата %q: нужен формат YYYY-MM-DD", value)
}

// formatDateValue печатает дату в формате архива.
func formatDateValue(value time.Time) string {
	return value.Format(dateLayout)
}

// formatDatePtr превращает необязательную дату в строку архива.
func formatDatePtr(value *time.Time) *string {
	if value == nil {
		return nil
	}
	formatted := formatDateValue(*value)
	return &formatted
}

// nameFullText собирает нормализованную строку поиска так же, как пакет person:
// нижний регистр, ё приводится к е, пробелы схлопываются. Импорт вычисляет её
// только для имён, где fullText в архиве отсутствует.
func nameFullText(n Name) string {
	parts := make([]string, 0, 3)
	for _, part := range []string{n.Given, n.Surname, n.Patronymic} {
		if part = strings.Join(strings.Fields(part), " "); part != "" {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return ""
	}
	text := strings.ToLower(strings.Join(parts, " "))
	return strings.ReplaceAll(text, "ё", "е")
}
