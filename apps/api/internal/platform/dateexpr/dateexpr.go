// Package dateexpr — генеалогические даты LINORIAN: разбор исходной строки и
// вычисление нормализованного интервала earliest/latest.
//
// Дата в LINORIAN никогда не хранится одним полем DATE. Всегда сохраняются
// исходная строка пользователя или документа, точность, календарь, квалификатор
// и вычисленный интервал. Поэтому Expression — это не дата, а утверждение о
// дате: «около 1900» остаётся строкой «ок. 1900», а 1899-01-01…1901-12-31 —
// производные границы, которые можно поправить, не потеряв исходник.
//
// Пакет не ходит в базу и ничего не знает о деревьях: он превращает Input в
// Expression и проверяет наборы значений. Запись в date_expression и чтение из
// неё — дело доменного сервиса событий.
//
// Поддерживаемые формы raw:
//
//	1900                     — год;
//	май 1904, V 1904         — месяц и год (русское название или римское число);
//	12 мая 1904, 12.05.1904   — день, месяц и год;
//	05.1904, 1904-05-12      — месяц года и ISO-дата;
//	ок. 1900, около 1900      — приблизительно (±1 год к границам);
//	до 1900, после 1900       — открытый интервал с одной стороны;
//	1900–1910, между 1900 и 1910 — диапазон с двумя границами.
//
// Неузнанная строка — не ошибка: это дата с точностью unknown и без границ.
// Ошибка ErrInvalid означает, что строка похожа на дату, но разобрать её
// нельзя (32 мая 1904, перевёрнутый диапазон), либо испорчены календарь,
// точность или квалификатор.
package dateexpr

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ErrInvalid — дата не прошла разбор или проверку. HTTP-слой переводит её в
// 400 validation_error.
var ErrInvalid = errors.New("dateexpr: некорректная дата")

// Календари. По умолчанию календарь не угадывается: если клиент его не указал,
// остаётся unknown. Пересчёт старого стиля в новый — отдельное правило страны и
// периода, а не арифметика пакета.
const (
	CalendarGregorian = "gregorian"
	CalendarJulian    = "julian"
	CalendarUnknown   = "unknown"
)

// Точности. decade и century есть в таблице date_expression, но в M2 парсер их
// не выводит: форма «1900-е» и «XIX век» появится отдельной задачей.
const (
	PrecisionDay     = "day"
	PrecisionMonth   = "month"
	PrecisionYear    = "year"
	PrecisionUnknown = "unknown"
)

// Квалификаторы.
const (
	QualifierExact   = "exact"
	QualifierAbout   = "about"
	QualifierBefore  = "before"
	QualifierAfter   = "after"
	QualifierBetween = "between"
	QualifierUnknown = "unknown"
)

// Input — то, что пришло от клиента. Raw обязателен; остальные поля
// необязательны. Явно заданные Earliest/Latest имеют приоритет над выводом из
// Raw: исследователь может поправить границы, сохранив исходную строку.
type Input struct {
	Raw       string
	Calendar  string
	Precision string
	Qualifier string
	Earliest  *time.Time
	Latest    *time.Time
}

// Expression — сохранённая дата. Все поля, кроме Raw, могут быть выведены из
// Raw; Comment — свободная пометка исследователя (парсер её не заполняет).
type Expression struct {
	Raw       string
	Calendar  string
	Precision string
	Qualifier string
	Earliest  *time.Time
	Latest    *time.Time
	Comment   string
}

// ValidCalendar сообщает, входит ли календарь в известный набор.
func ValidCalendar(s string) bool {
	switch s {
	case CalendarGregorian, CalendarJulian, CalendarUnknown:
		return true
	default:
		return false
	}
}

// ValidPrecision сообщает, входит ли точность в набор M2.
func ValidPrecision(s string) bool {
	switch s {
	case PrecisionDay, PrecisionMonth, PrecisionYear, PrecisionUnknown:
		return true
	default:
		return false
	}
}

// ValidQualifier сообщает, входит ли квалификатор в известный набор.
func ValidQualifier(s string) bool {
	switch s {
	case QualifierExact, QualifierAbout, QualifierBefore, QualifierAfter,
		QualifierBetween, QualifierUnknown:
		return true
	default:
		return false
	}
}

// Parse превращает Input в Expression: проверяет наборы, разбирает Raw и
// вычисляет границы. Явно переданные Earliest/Latest заменяют вычисленные;
// отсутствующие выводятся из Raw и квалификатора.
func Parse(in Input) (Expression, error) {
	raw := strings.TrimSpace(in.Raw)
	if raw == "" {
		return Expression{}, fmt.Errorf("%w: пустая исходная строка", ErrInvalid)
	}

	calendar := strings.TrimSpace(in.Calendar)
	if calendar == "" {
		calendar = CalendarUnknown
	}
	if !ValidCalendar(calendar) {
		return Expression{}, fmt.Errorf("%w: неизвестный календарь %q", ErrInvalid, in.Calendar)
	}

	precision := strings.TrimSpace(in.Precision)
	if precision != "" && !ValidPrecision(precision) {
		return Expression{}, fmt.Errorf("%w: неизвестная точность %q", ErrInvalid, in.Precision)
	}
	qualifier := strings.TrimSpace(in.Qualifier)
	if qualifier != "" && !ValidQualifier(qualifier) {
		return Expression{}, fmt.Errorf("%w: неизвестный квалификатор %q", ErrInvalid, in.Qualifier)
	}

	parsed, err := parseRaw(normalizeSpace(raw))
	if err != nil {
		return Expression{}, err
	}

	// Точность и квалификатор из Raw — значения по умолчанию; явные поля
	// клиента их перекрывают. Границы при этом по-прежнему выводятся из Raw:
	// точность — метка, а не источник календарных знаний.
	if precision == "" {
		precision = PrecisionUnknown
		if parsed.ok {
			precision = parsed.precision
		}
	}
	if qualifier == "" {
		qualifier = parsed.qualifier
		if qualifier == "" {
			qualifier = QualifierUnknown
		}
	}

	earliest, latest := bounds(parsed, qualifier)
	if in.Earliest != nil {
		value := dateOnly(*in.Earliest)
		earliest = &value
	}
	if in.Latest != nil {
		value := dateOnly(*in.Latest)
		latest = &value
	}

	if earliest != nil && latest != nil && latest.Before(*earliest) {
		return Expression{}, fmt.Errorf("%w: latest (%s) раньше earliest (%s)",
			ErrInvalid, formatDate(*latest), formatDate(*earliest))
	}

	return Expression{
		Raw:       raw,
		Calendar:  calendar,
		Precision: precision,
		Qualifier: qualifier,
		Earliest:  earliest,
		Latest:    latest,
	}, nil
}

// bounds вычисляет нормализованный интервал по разобранной дате и
// квалификатору. Для exact это сама дата (год — 01.01…31.12, месяц — первое и
// последнее число), для about — тот же интервал ±1 год, для before/after —
// открытый с одной стороны, для between — две границы, для unknown — пусто.
func bounds(p parsed, qualifier string) (earliest, latest *time.Time) {
	if !p.ok {
		return nil, nil
	}
	start, end := p.start, p.end

	switch qualifier {
	case QualifierExact, QualifierBetween:
		return &start, &end
	case QualifierAbout:
		start = start.AddDate(-1, 0, 0)
		end = end.AddDate(1, 0, 0)
		return &start, &end
	case QualifierBefore:
		return nil, &end
	case QualifierAfter:
		return &start, nil
	default:
		return nil, nil
	}
}

// parsed — результат разбора одной даты или диапазона: номинальные границы,
// точность и квалификатор. ok=false означает «строка не похожа на дату».
type parsed struct {
	start     time.Time
	end       time.Time
	precision string
	qualifier string
	ok        bool
}

// parseRaw разбирает строку в диапазон, месяц, год или одиночную дату.
// Порядок важен: сначала «между … и …», потом ISO-дата, потом любой дефис как
// разделитель диапазона, потом словесный квалификатор, потом одиночная дата.
func parseRaw(s string) (parsed, error) {
	if rest, ok := cutPrefix(s, "между"); ok {
		if left, right, ok := splitBetween(rest); ok {
			return parseRange(left, right)
		}
		// «между» без «и» — не диапазон; ниже строка не разберётся и станет
		// датой с точностью unknown, а не ошибкой.
	}

	// ISO-дата проверяется до дефиса: иначе «1904-05-12» распалось бы на
	// «1904» и «05-12».
	if isISODate(s) {
		return parseSingleOrUnknown(s)
	}

	if left, right, ok := splitDash(s); ok {
		if left == "" || right == "" {
			return parsed{}, fmt.Errorf("%w: пустая граница диапазона", ErrInvalid)
		}
		return parseRange(left, right)
	}

	if rest, qualifier, ok := cutQualifier(s); ok {
		p, err := parseSingle(rest)
		if err != nil {
			return parsed{}, err
		}
		if p.ok {
			p.qualifier = qualifier
			return p, nil
		}
		// Квалификатор распознан, а дата — нет: сохраняем намерение
		// («до революции»), но не выдумываем границы.
		return parsed{qualifier: qualifier}, nil
	}

	return parseSingleOrUnknown(s)
}

// parseRange разбирает две границы и собирает из них between. Точность
// диапазона — более грубая из точностей границ: «май 1904 – 1905» остаётся
// годом, а не месяцем.
func parseRange(left, right string) (parsed, error) {
	start, err := parseSingle(left)
	if err != nil {
		return parsed{}, err
	}
	end, err := parseSingle(right)
	if err != nil {
		return parsed{}, err
	}
	if !start.ok || !end.ok {
		// Одна из сторон не дата — это не диапазон, а произвольный текст
		// (например, двойная фамилия через дефис).
		return parsed{}, nil
	}
	return parsed{
		start:     start.start,
		end:       end.end,
		precision: coarser(start.precision, end.precision),
		qualifier: QualifierBetween,
		ok:        true,
	}, nil
}

// parseSingleOrUnknown: одиночная дата либо unknown, но не ошибка.
func parseSingleOrUnknown(s string) (parsed, error) {
	p, err := parseSingle(s)
	if err != nil {
		return parsed{}, err
	}
	if p.ok {
		p.qualifier = QualifierExact
		return p, nil
	}
	return parsed{}, nil
}

// parseSingle разбирает одну дату без квалификатора: год, месяц года или день.
func parseSingle(s string) (parsed, error) {
	s = strings.TrimSpace(strings.Trim(s, ","))
	if s == "" {
		return parsed{}, nil
	}
	s = trimYearSuffix(s)

	// ISO-дата приходит сюда из parseRaw отдельной ветвью: дефисы в ней — не
	// разделитель диапазона.
	if isISODate(s) {
		return buildFromParts(strings.Split(s, "-"))
	}

	if parts, ok := splitNumeric(s); ok {
		return buildFromParts(parts)
	}

	fields := strings.Fields(s)
	for i := range fields {
		fields[i] = strings.Trim(fields[i], ",")
	}

	switch len(fields) {
	case 1:
		if year, ok := parseYear(fields[0]); ok {
			return buildYear(year)
		}
		if isDigits(fields[0]) {
			return parsed{}, fmt.Errorf("%w: год %q вне диапазона 1…9999", ErrInvalid, fields[0])
		}
	case 2:
		if year, ok := parseYear(fields[1]); ok {
			if month, ok := parseMonth(fields[0]); ok {
				return buildMonth(year, month)
			}
			if isDigits(fields[0]) {
				return parsed{}, fmt.Errorf("%w: месяц %q вне диапазона 1…12", ErrInvalid, fields[0])
			}
		}
	case 3:
		if year, ok := parseYear(fields[2]); ok {
			if month, ok := parseMonth(fields[1]); ok {
				day, dayOK := parseDay(fields[0])
				if !dayOK {
					return parsed{}, fmt.Errorf("%w: неверный день %q", ErrInvalid, fields[0])
				}
				return buildDay(year, month, day)
			}
			if isDigits(fields[1]) {
				return parsed{}, fmt.Errorf("%w: месяц %q вне диапазона 1…12", ErrInvalid, fields[1])
			}
		}
	}
	return parsed{}, nil
}

// buildFromParts собирает дату из частей, разделённых точкой или слэшем.
// Поддержаны день.месяц.год, год-месяц-день (ISO-подобная запись),
// месяц.год и римский месяц в средней позиции (12.V.1904).
func buildFromParts(parts []string) (parsed, error) {
	switch len(parts) {
	case 3:
		if year, ok := parseYear(parts[0]); ok {
			month, monthOK := parseMonth(parts[1])
			day, dayOK := parseDay(parts[2])
			if !monthOK || !dayOK {
				return parsed{}, fmt.Errorf("%w: неверный день или месяц в %q", ErrInvalid, strings.Join(parts, "."))
			}
			return buildDay(year, month, day)
		}
		day, dayOK := parseDay(parts[0])
		month, monthOK := parseMonth(parts[1])
		year, yearOK := parseYear(parts[2])
		if yearOK && (!dayOK || !monthOK) {
			return parsed{}, fmt.Errorf("%w: неверный день или месяц в %q", ErrInvalid, strings.Join(parts, "."))
		}
		if dayOK && monthOK && yearOK {
			return buildDay(year, month, day)
		}
	case 2:
		if year, ok := parseYear(parts[1]); ok {
			month, monthOK := parseMonth(parts[0])
			if !monthOK {
				return parsed{}, fmt.Errorf("%w: неверный месяц в %q", ErrInvalid, strings.Join(parts, "."))
			}
			return buildMonth(year, month)
		}
		if year, ok := parseYear(parts[0]); ok {
			month, monthOK := parseMonth(parts[1])
			if !monthOK {
				return parsed{}, fmt.Errorf("%w: неверный месяц в %q", ErrInvalid, strings.Join(parts, "."))
			}
			return buildMonth(year, month)
		}
	}
	return parsed{}, nil
}

// buildYear собирает год: границы 01.01 и 31.12.
func buildYear(year int) (parsed, error) {
	if year < 1 || year > 9999 {
		return parsed{}, fmt.Errorf("%w: год %d вне диапазона 1…9999", ErrInvalid, year)
	}
	return parsed{
		start:     time.Date(year, time.January, 1, 0, 0, 0, 0, time.UTC),
		end:       time.Date(year, time.December, 31, 0, 0, 0, 0, time.UTC),
		precision: PrecisionYear,
		ok:        true,
	}, nil
}

// buildMonth собирает месяц: первое и последнее число.
func buildMonth(year int, month time.Month) (parsed, error) {
	if year < 1 || year > 9999 {
		return parsed{}, fmt.Errorf("%w: год %d вне диапазона 1…9999", ErrInvalid, year)
	}
	if month < time.January || month > time.December {
		return parsed{}, fmt.Errorf("%w: месяц %d вне диапазона 1…12", ErrInvalid, int(month))
	}
	return parsed{
		start:     time.Date(year, month, 1, 0, 0, 0, 0, time.UTC),
		end:       time.Date(year, month+1, 0, 0, 0, 0, 0, time.UTC),
		precision: PrecisionMonth,
		ok:        true,
	}, nil
}

// buildDay собирает точный день. Невозможная дата (31 февраля) — ошибка, а не
// молчаливая нормализация временем.
func buildDay(year int, month time.Month, day int) (parsed, error) {
	if year < 1 || year > 9999 {
		return parsed{}, fmt.Errorf("%w: год %d вне диапазона 1…9999", ErrInvalid, year)
	}
	value := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	if value.Year() != year || value.Month() != month || value.Day() != day {
		return parsed{}, fmt.Errorf("%w: нет даты %02d.%02d.%04d", ErrInvalid, day, int(month), year)
	}
	return parsed{start: value, end: value, precision: PrecisionDay, ok: true}, nil
}

// coarser возвращает менее точную из двух точностей.
func coarser(a, b string) string {
	if precisionRank(a) <= precisionRank(b) {
		return a
	}
	return b
}

// precisionRank задаёт порядок точности: day точнее month, month точнее year.
func precisionRank(p string) int {
	switch p {
	case PrecisionDay:
		return 3
	case PrecisionMonth:
		return 2
	case PrecisionYear:
		return 1
	default:
		return 0
	}
}

// splitBetween делит «1900 и 1910» на две части по союзу «и».
func splitBetween(s string) (left, right string, ok bool) {
	parts := strings.Split(s, " и ")
	if len(parts) != 2 {
		return "", "", false
	}
	left = strings.TrimSpace(parts[0])
	right = strings.TrimSpace(parts[1])
	if left == "" || right == "" {
		return "", "", false
	}
	return left, right, true
}

// splitDash делит строку по первому и единственному тире. Несколько тире —
// не диапазон (например, составное имя), и строка останется unknown.
func splitDash(s string) (left, right string, ok bool) {
	idx := strings.IndexAny(s, "–—-")
	if idx < 0 {
		return "", "", false
	}
	dashes := 0
	for _, r := range s {
		if r == '–' || r == '—' || r == '-' {
			dashes++
		}
	}
	if dashes != 1 {
		return "", "", false
	}
	_, size := utf8.DecodeRuneInString(s[idx:])
	return strings.TrimSpace(s[:idx]), strings.TrimSpace(s[idx+size:]), true
}

// splitNumeric разбирает запись с точкой или слэшем на 2–3 части.
func splitNumeric(s string) ([]string, bool) {
	if strings.ContainsAny(s, " \t") {
		return nil, false
	}
	separator := ""
	switch {
	case strings.Contains(s, "."):
		separator = "."
	case strings.Contains(s, "/"):
		separator = "/"
	default:
		return nil, false
	}
	parts := strings.Split(s, separator)
	if len(parts) < 2 || len(parts) > 3 {
		return nil, false
	}
	for _, part := range parts {
		if part == "" {
			return nil, false
		}
	}
	return parts, true
}

// cutQualifier отделяет словесный квалификатор: «ок. 1900», «до 1900»,
// «после 1900». Возвращает остаток строки и квалификатор.
func cutQualifier(s string) (rest, qualifier string, ok bool) {
	if strings.HasPrefix(s, "~") {
		return strings.TrimSpace(s[len("~"):]), QualifierAbout, true
	}
	for _, item := range qualifierPrefixes {
		if remainder, ok := cutPrefix(s, item.prefix); ok {
			return remainder, item.qualifier, true
		}
	}
	return "", "", false
}

// qualifierPrefix — словесный маркер и квалификатор, который он задаёт.
type qualifierPrefix struct {
	prefix    string
	qualifier string
}

// qualifierPrefixes перечислены от длинных к коротким: «около» должно
// проверяться раньше «ок.», а «не позднее» — раньше «позднее».
var qualifierPrefixes = []qualifierPrefix{
	{"не позднее", QualifierBefore},
	{"не ранее", QualifierAfter},
	{"приблизительно", QualifierAbout},
	{"примерно", QualifierAbout},
	{"около", QualifierAbout},
	{"прибл.", QualifierAbout},
	{"позднее", QualifierAfter},
	{"ранее", QualifierBefore},
	{"после", QualifierAfter},
	{"ок.", QualifierAbout},
	{"до", QualifierBefore},
	{"ок", QualifierAbout},
}

// cutPrefix отрезает словесный префикс, если после него стоит пробел или строка
// закончилась. Без проверки границы «долина» принималась бы за «до».
func cutPrefix(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return "", false
	}
	rest := s[len(prefix):]
	if rest != "" {
		r, _ := utf8.DecodeRuneInString(rest)
		if !unicode.IsSpace(r) {
			return "", false
		}
	}
	return strings.TrimSpace(rest), true
}

// isISODate сообщает, что строка целиком похожа на YYYY-MM-DD.
func isISODate(s string) bool {
	if len(s) != len("2006-01-02") {
		return false
	}
	for i, r := range s {
		if i == 4 || i == 7 {
			if r != '-' {
				return false
			}
			continue
		}
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// normalizeSpace сворачивает повторные пробелы: разбор не зависит от
// форматирования, а Raw сохраняется как пришёл (без крайних пробелов).
func normalizeSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// trimYearSuffix убирает привычные русские пометки года: «1904 г.», «1904 год».
func trimYearSuffix(s string) string {
	lower := strings.ToLower(s)
	for _, suffix := range []string{" года", " гг.", " г.", " год", " гг", " г"} {
		if strings.HasSuffix(lower, suffix) {
			return strings.TrimSpace(s[:len(s)-len(suffix)])
		}
	}
	return s
}

// parseYear принимает ровно четыре цифры: год 0000 не существует.
func parseYear(s string) (int, bool) {
	if len(s) != 4 || !isDigits(s) {
		return 0, false
	}
	year, err := strconv.Atoi(s)
	if err != nil || year == 0 {
		return 0, false
	}
	return year, true
}

// isDigits сообщает, что строка непустая и состоит только из цифр.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// parseDay принимает 1–2 цифры; календарную допустимость проверяет buildDay.
func parseDay(s string) (int, bool) {
	if len(s) == 0 || len(s) > 2 {
		return 0, false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	day, err := strconv.Atoi(s)
	if err != nil || day < 1 || day > 31 {
		return 0, false
	}
	return day, true
}

// parseMonth принимает число 1–12, римское число I–XII или русское название.
func parseMonth(s string) (time.Month, bool) {
	s = strings.TrimSpace(strings.Trim(s, ","))
	s = strings.TrimSuffix(s, ".")
	if s == "" {
		return 0, false
	}
	if month, err := strconv.Atoi(s); err == nil {
		if month >= 1 && month <= 12 {
			return time.Month(month), true
		}
		return 0, false
	}
	if month, ok := romanMonths[strings.ToUpper(s)]; ok {
		return month, true
	}
	if month, ok := monthNames[strings.ToLower(s)]; ok {
		return month, true
	}
	return 0, false
}

// romanMonths — римские числа месяцев.
var romanMonths = map[string]time.Month{
	"I": time.January, "II": time.February, "III": time.March,
	"IV": time.April, "V": time.May, "VI": time.June,
	"VII": time.July, "VIII": time.August, "IX": time.September,
	"X": time.October, "XI": time.November, "XII": time.December,
}

// monthNames — русские названия месяцев в именительном и родительном падежах,
// а также употребительные сокращения. Ключи — в нижнем регистре.
var monthNames = map[string]time.Month{
	"январь": time.January, "января": time.January, "янв": time.January,
	"февраль": time.February, "февраля": time.February, "фев": time.February, "февр": time.February,
	"март": time.March, "марта": time.March, "мар": time.March,
	"апрель": time.April, "апреля": time.April, "апр": time.April,
	"май": time.May, "мая": time.May,
	"июнь": time.June, "июня": time.June, "июн": time.June,
	"июль": time.July, "июля": time.July, "июл": time.July,
	"август": time.August, "августа": time.August, "авг": time.August,
	"сентябрь": time.September, "сентября": time.September, "сен": time.September, "сент": time.September,
	"октябрь": time.October, "октября": time.October, "окт": time.October,
	"ноябрь": time.November, "ноября": time.November, "ноя": time.November, "нояб": time.November,
	"декабрь": time.December, "декабря": time.December, "дек": time.December,
}

// dateOnly приводит момент к дате в UTC: границы date_expression — это даты,
// а не моменты времени.
func dateOnly(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// formatDate печатает дату для текста ошибки.
func formatDate(t time.Time) string {
	return t.Format("2006-01-02")
}
