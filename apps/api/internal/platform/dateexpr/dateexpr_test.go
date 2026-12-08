package dateexpr_test

import (
	"errors"
	"testing"
	"time"

	"github.com/HORHI-Inc/linorian/apps/api/internal/platform/dateexpr"
)

// day возвращает дату в UTC или падает: тестовая таблица не должна содержать
// опечаток в датах.
func day(t *testing.T, value string) time.Time {
	t.Helper()
	parsed, err := time.Parse("2006-01-02", value)
	if err != nil {
		t.Fatalf("дата %q в тесте: %v", value, err)
	}
	return parsed
}

// datePtr — указатель на дату для ожидаемых границ.
func datePtr(t *testing.T, value string) *time.Time {
	t.Helper()
	if value == "" {
		return nil
	}
	d := day(t, value)
	return &d
}

// checkExpression сравнивает всё, кроме Comment: парсер его не заполняет.
func checkExpression(t *testing.T, got, want dateexpr.Expression) {
	t.Helper()
	if got.Raw != want.Raw {
		t.Errorf("Raw = %q, хотим %q", got.Raw, want.Raw)
	}
	if got.Calendar != want.Calendar {
		t.Errorf("Calendar = %q, хотим %q", got.Calendar, want.Calendar)
	}
	if got.Precision != want.Precision {
		t.Errorf("Precision = %q, хотим %q", got.Precision, want.Precision)
	}
	if got.Qualifier != want.Qualifier {
		t.Errorf("Qualifier = %q, хотим %q", got.Qualifier, want.Qualifier)
	}
	checkDate := func(name string, got, want *time.Time) {
		t.Helper()
		switch {
		case got == nil && want == nil:
		case got == nil:
			t.Errorf("%s = nil, хотим %s", name, want.Format("2006-01-02"))
		case want == nil:
			t.Errorf("%s = %s, хотим nil", name, got.Format("2006-01-02"))
		case !got.Equal(*want):
			t.Errorf("%s = %s, хотим %s", name, got.Format("2006-01-02"), want.Format("2006-01-02"))
		}
	}
	checkDate("Earliest", got.Earliest, want.Earliest)
	checkDate("Latest", got.Latest, want.Latest)
}

func TestParseForms(t *testing.T) {
	tests := []struct {
		name  string
		input dateexpr.Input
		want  dateexpr.Expression
	}{
		{
			name:  "год",
			input: dateexpr.Input{Raw: "1900"},
			want: dateexpr.Expression{
				Raw: "1900", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1900-01-01"), Latest: datePtr(t, "1900-12-31"),
			},
		},
		{
			name:  "год с пометкой",
			input: dateexpr.Input{Raw: "1900 г."},
			want: dateexpr.Expression{
				Raw: "1900 г.", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1900-01-01"), Latest: datePtr(t, "1900-12-31"),
			},
		},
		{
			name:  "крайние пробелы обрезаются",
			input: dateexpr.Input{Raw: "  1900  "},
			want: dateexpr.Expression{
				Raw: "1900", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1900-01-01"), Latest: datePtr(t, "1900-12-31"),
			},
		},
		{
			name:  "месяц русским названием",
			input: dateexpr.Input{Raw: "май 1904"},
			want: dateexpr.Expression{
				Raw: "май 1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionMonth, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-01"), Latest: datePtr(t, "1904-05-31"),
			},
		},
		{
			name:  "месяц в родительном падеже",
			input: dateexpr.Input{Raw: "мая 1904"},
			want: dateexpr.Expression{
				Raw: "мая 1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionMonth, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-01"), Latest: datePtr(t, "1904-05-31"),
			},
		},
		{
			name:  "римский месяц",
			input: dateexpr.Input{Raw: "V 1904"},
			want: dateexpr.Expression{
				Raw: "V 1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionMonth, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-01"), Latest: datePtr(t, "1904-05-31"),
			},
		},
		{
			name:  "римский месяц с точкой",
			input: dateexpr.Input{Raw: "XII.1904"},
			want: dateexpr.Expression{
				Raw: "XII.1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionMonth, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-12-01"), Latest: datePtr(t, "1904-12-31"),
			},
		},
		{
			name:  "день, месяц и год",
			input: dateexpr.Input{Raw: "12 мая 1904"},
			want: dateexpr.Expression{
				Raw: "12 мая 1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-12"), Latest: datePtr(t, "1904-05-12"),
			},
		},
		{
			name:  "день с именительным падежом",
			input: dateexpr.Input{Raw: "12 май 1904"},
			want: dateexpr.Expression{
				Raw: "12 май 1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-12"), Latest: datePtr(t, "1904-05-12"),
			},
		},
		{
			name:  "день с пометкой года",
			input: dateexpr.Input{Raw: "12 мая 1904 г."},
			want: dateexpr.Expression{
				Raw: "12 мая 1904 г.", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-12"), Latest: datePtr(t, "1904-05-12"),
			},
		},
		{
			name:  "числовая дата через точку",
			input: dateexpr.Input{Raw: "12.05.1904"},
			want: dateexpr.Expression{
				Raw: "12.05.1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-12"), Latest: datePtr(t, "1904-05-12"),
			},
		},
		{
			name:  "числовая дата через слэш",
			input: dateexpr.Input{Raw: "12/5/1904"},
			want: dateexpr.Expression{
				Raw: "12/5/1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-12"), Latest: datePtr(t, "1904-05-12"),
			},
		},
		{
			name:  "ISO-дата",
			input: dateexpr.Input{Raw: "1904-05-12"},
			want: dateexpr.Expression{
				Raw: "1904-05-12", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-12"), Latest: datePtr(t, "1904-05-12"),
			},
		},
		{
			name:  "год впереди через точку",
			input: dateexpr.Input{Raw: "1904.05.12"},
			want: dateexpr.Expression{
				Raw: "1904.05.12", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-12"), Latest: datePtr(t, "1904-05-12"),
			},
		},
		{
			name:  "месяц и год через точку",
			input: dateexpr.Input{Raw: "05.1904"},
			want: dateexpr.Expression{
				Raw: "05.1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionMonth, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-01"), Latest: datePtr(t, "1904-05-31"),
			},
		},
		{
			name:  "февраль високосного года",
			input: dateexpr.Input{Raw: "февраль 1904"},
			want: dateexpr.Expression{
				Raw: "февраль 1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionMonth, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-02-01"), Latest: datePtr(t, "1904-02-29"),
			},
		},
		{
			name:  "февраль невисокосного года",
			input: dateexpr.Input{Raw: "февраль 1903"},
			want: dateexpr.Expression{
				Raw: "февраль 1903", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionMonth, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1903-02-01"), Latest: datePtr(t, "1903-02-28"),
			},
		},
		{
			name:  "около года",
			input: dateexpr.Input{Raw: "ок. 1900"},
			want: dateexpr.Expression{
				Raw: "ок. 1900", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierAbout,
				Earliest: datePtr(t, "1899-01-01"), Latest: datePtr(t, "1901-12-31"),
			},
		},
		{
			name:  "около дня",
			input: dateexpr.Input{Raw: "около 12 мая 1904"},
			want: dateexpr.Expression{
				Raw: "около 12 мая 1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierAbout,
				Earliest: datePtr(t, "1903-05-12"), Latest: datePtr(t, "1905-05-12"),
			},
		},
		{
			name:  "до года",
			input: dateexpr.Input{Raw: "до 1900"},
			want: dateexpr.Expression{
				Raw: "до 1900", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierBefore,
				Earliest: nil, Latest: datePtr(t, "1900-12-31"),
			},
		},
		{
			name:  "не позднее даты",
			input: dateexpr.Input{Raw: "не позднее 12 мая 1904"},
			want: dateexpr.Expression{
				Raw: "не позднее 12 мая 1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierBefore,
				Earliest: nil, Latest: datePtr(t, "1904-05-12"),
			},
		},
		{
			name:  "после года",
			input: dateexpr.Input{Raw: "после 1900"},
			want: dateexpr.Expression{
				Raw: "после 1900", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierAfter,
				Earliest: datePtr(t, "1900-01-01"), Latest: nil,
			},
		},
		{
			name:  "диапазон через тире",
			input: dateexpr.Input{Raw: "1900–1910"},
			want: dateexpr.Expression{
				Raw: "1900–1910", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierBetween,
				Earliest: datePtr(t, "1900-01-01"), Latest: datePtr(t, "1910-12-31"),
			},
		},
		{
			name:  "диапазон через дефис",
			input: dateexpr.Input{Raw: "1900-1910"},
			want: dateexpr.Expression{
				Raw: "1900-1910", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierBetween,
				Earliest: datePtr(t, "1900-01-01"), Latest: datePtr(t, "1910-12-31"),
			},
		},
		{
			name:  "между годами",
			input: dateexpr.Input{Raw: "между 1900 и 1910"},
			want: dateexpr.Expression{
				Raw: "между 1900 и 1910", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierBetween,
				Earliest: datePtr(t, "1900-01-01"), Latest: datePtr(t, "1910-12-31"),
			},
		},
		{
			name:  "диапазон дат",
			input: dateexpr.Input{Raw: "12.05.1904–15.05.1904"},
			want: dateexpr.Expression{
				Raw: "12.05.1904–15.05.1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierBetween,
				Earliest: datePtr(t, "1904-05-12"), Latest: datePtr(t, "1904-05-15"),
			},
		},
		{
			name:  "точность диапазона — грубейшая из границ",
			input: dateexpr.Input{Raw: "май 1904–1905"},
			want: dateexpr.Expression{
				Raw: "май 1904–1905", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierBetween,
				Earliest: datePtr(t, "1904-05-01"), Latest: datePtr(t, "1905-12-31"),
			},
		},
		{
			name:  "неизвестная строка",
			input: dateexpr.Input{Raw: "неизвестно"},
			want: dateexpr.Expression{
				Raw: "неизвестно", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionUnknown, Qualifier: dateexpr.QualifierUnknown,
				Earliest: nil, Latest: nil,
			},
		},
		{
			name:  "квалификатор без даты",
			input: dateexpr.Input{Raw: "до революции"},
			want: dateexpr.Expression{
				Raw: "до революции", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionUnknown, Qualifier: dateexpr.QualifierBefore,
				Earliest: nil, Latest: nil,
			},
		},
		{
			name:  "календарь клиента сохраняется",
			input: dateexpr.Input{Raw: "1900", Calendar: dateexpr.CalendarJulian},
			want: dateexpr.Expression{
				Raw: "1900", Calendar: dateexpr.CalendarJulian,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1900-01-01"), Latest: datePtr(t, "1900-12-31"),
			},
		},
		{
			name: "явные границы перекрывают вывод",
			input: dateexpr.Input{
				Raw: "1900", Earliest: datePtr(t, "1900-06-01"), Latest: datePtr(t, "1900-06-30"),
			},
			want: dateexpr.Expression{
				Raw: "1900", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1900-06-01"), Latest: datePtr(t, "1900-06-30"),
			},
		},
		{
			name:  "явная только нижняя граница",
			input: dateexpr.Input{Raw: "1900", Earliest: datePtr(t, "1900-06-01")},
			want: dateexpr.Expression{
				Raw: "1900", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1900-06-01"), Latest: datePtr(t, "1900-12-31"),
			},
		},
		{
			name: "явные точность и квалификатор",
			input: dateexpr.Input{
				Raw: "1900", Precision: dateexpr.PrecisionMonth, Qualifier: dateexpr.QualifierAbout,
			},
			want: dateexpr.Expression{
				Raw: "1900", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionMonth, Qualifier: dateexpr.QualifierAbout,
				Earliest: datePtr(t, "1899-01-01"), Latest: datePtr(t, "1901-12-31"),
			},
		},
		{
			name:  "явный unknown снимает границы",
			input: dateexpr.Input{Raw: "1900", Qualifier: dateexpr.QualifierUnknown},
			want: dateexpr.Expression{
				Raw: "1900", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionYear, Qualifier: dateexpr.QualifierUnknown,
				Earliest: nil, Latest: nil,
			},
		},
		{
			name: "неизвестная строка с явными границами",
			input: dateexpr.Input{
				Raw: "между войнами", Earliest: datePtr(t, "1918-01-01"), Latest: datePtr(t, "1939-12-31"),
			},
			want: dateexpr.Expression{
				Raw: "между войнами", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionUnknown, Qualifier: dateexpr.QualifierUnknown,
				Earliest: datePtr(t, "1918-01-01"), Latest: datePtr(t, "1939-12-31"),
			},
		},
		{
			name:  "внутренние пробелы не нормализуются в Raw",
			input: dateexpr.Input{Raw: "12   мая   1904"},
			want: dateexpr.Expression{
				Raw: "12   мая   1904", Calendar: dateexpr.CalendarUnknown,
				Precision: dateexpr.PrecisionDay, Qualifier: dateexpr.QualifierExact,
				Earliest: datePtr(t, "1904-05-12"), Latest: datePtr(t, "1904-05-12"),
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := dateexpr.Parse(tt.input)
			if err != nil {
				t.Fatalf("Parse(%q): %v", tt.input.Raw, err)
			}
			checkExpression(t, got, tt.want)
			if got.Comment != "" {
				t.Errorf("Comment = %q, хотим пусто", got.Comment)
			}
		})
	}
}

func TestParseErrors(t *testing.T) {
	tests := []struct {
		name  string
		input dateexpr.Input
	}{
		{"пустая строка", dateexpr.Input{Raw: ""}},
		{"строка из пробелов", dateexpr.Input{Raw: "   \t\n"}},
		{"неизвестный календарь", dateexpr.Input{Raw: "1900", Calendar: "old_style"}},
		{"неизвестная точность", dateexpr.Input{Raw: "1900", Precision: "decade"}},
		{"неизвестный квалификатор", dateexpr.Input{Raw: "1900", Qualifier: "circa"}},
		{"нет 32 мая", dateexpr.Input{Raw: "32 мая 1904"}},
		{"нет 31 февраля", dateexpr.Input{Raw: "31.02.1900"}},
		{"месяц 13", dateexpr.Input{Raw: "13.1904"}},
		{"день 32 в числовой дате", dateexpr.Input{Raw: "32.05.1904"}},
		{"пустая правая граница", dateexpr.Input{Raw: "1900–"}},
		{"пустая левая граница", dateexpr.Input{Raw: "–1910"}},
		{"перевёрнутый диапазон", dateexpr.Input{Raw: "1910–1900"}},
		{"явные границы в обратном порядке", dateexpr.Input{
			Raw: "1900", Earliest: datePtr(t, "1900-06-30"), Latest: datePtr(t, "1900-06-01"),
		}},
		{"нулевой год", dateexpr.Input{Raw: "0000"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := dateexpr.Parse(tt.input)
			if !errors.Is(err, dateexpr.ErrInvalid) {
				t.Fatalf("ошибка = %v, хотим ErrInvalid", err)
			}
		})
	}
}

func TestValidationSets(t *testing.T) {
	for _, value := range []string{dateexpr.CalendarGregorian, dateexpr.CalendarJulian, dateexpr.CalendarUnknown} {
		if !dateexpr.ValidCalendar(value) {
			t.Errorf("ValidCalendar(%q) = false", value)
		}
	}
	if dateexpr.ValidCalendar("Gregorian") {
		t.Error("ValidCalendar не должен принимать регистр")
	}
	if dateexpr.ValidCalendar("") {
		t.Error("ValidCalendar(\"\") должен быть false")
	}

	for _, value := range []string{dateexpr.PrecisionDay, dateexpr.PrecisionMonth, dateexpr.PrecisionYear, dateexpr.PrecisionUnknown} {
		if !dateexpr.ValidPrecision(value) {
			t.Errorf("ValidPrecision(%q) = false", value)
		}
	}
	for _, value := range []string{"decade", "century", ""} {
		if dateexpr.ValidPrecision(value) {
			t.Errorf("ValidPrecision(%q) = true, хотим false", value)
		}
	}

	for _, value := range []string{
		dateexpr.QualifierExact, dateexpr.QualifierAbout, dateexpr.QualifierBefore,
		dateexpr.QualifierAfter, dateexpr.QualifierBetween, dateexpr.QualifierUnknown,
	} {
		if !dateexpr.ValidQualifier(value) {
			t.Errorf("ValidQualifier(%q) = false", value)
		}
	}
	if dateexpr.ValidQualifier("circa") {
		t.Error("ValidQualifier(circa) = true")
	}
}

// TestParseIdempotent проверяет, что границы Expression можно передать обратно
// в Input и получить тот же результат: так работает правка даты в API.
func TestParseIdempotent(t *testing.T) {
	first, err := dateexpr.Parse(dateexpr.Input{Raw: "12 мая 1904"})
	if err != nil {
		t.Fatalf("первый разбор: %v", err)
	}
	second, err := dateexpr.Parse(dateexpr.Input{
		Raw:       first.Raw,
		Calendar:  first.Calendar,
		Precision: first.Precision,
		Qualifier: first.Qualifier,
		Earliest:  first.Earliest,
		Latest:    first.Latest,
	})
	if err != nil {
		t.Fatalf("второй разбор: %v", err)
	}
	checkExpression(t, second, first)
}
