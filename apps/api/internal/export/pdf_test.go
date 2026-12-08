package export

import (
	"bytes"
	"math"
	"strings"
	"testing"
)

// TestRenderPDFDocument проверяет сигнатуру, формат A3 landscape и то, что
// документ содержит встроенный Helvetica и метаданные LINORIAN.
func TestRenderPDFDocument(t *testing.T) {
	scene := sampleScene()
	data, err := RenderPDF(scene)
	if err != nil {
		t.Fatalf("RenderPDF: %v", err)
	}
	if !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Fatalf("PDF не начинается с %%PDF: %q", data[:min(20, len(data))])
	}
	if !bytes.Contains(data, []byte("%%EOF")) {
		t.Fatal("в PDF нет маркера EOF")
	}
	if len(data) < 1500 {
		t.Fatalf("PDF подозрительно короткий: %d байт", len(data))
	}
	if !bytes.Contains(data, []byte("/MediaBox [0 0 1190.55 841.89]")) {
		t.Fatalf("в PDF нет A3 landscape MediaBox:\n%s", data[:min(600, len(data))])
	}
	if !bytes.Contains(data, []byte("Helvetica")) {
		t.Fatal("в PDF нет встроенного Helvetica")
	}
	if !bytes.Contains(data, []byte("LINORIAN")) {
		t.Fatal("в PDF нет метаданных LINORIAN")
	}
}

// TestRenderPDFEmptyScene проверяет, что пустая сцена даёт валидный PDF и не
// роняет рендерер.
func TestRenderPDFEmptyScene(t *testing.T) {
	for name, scene := range map[string]Scene{
		"EmptyScene": EmptyScene(),
		"нулевая":    {},
	} {
		t.Run(name, func(t *testing.T) {
			data, err := RenderPDF(scene)
			if err != nil {
				t.Fatalf("RenderPDF: %v", err)
			}
			if !bytes.HasPrefix(data, []byte("%PDF")) {
				t.Fatalf("PDF не начинается с %%PDF: %q", data[:min(20, len(data))])
			}
			if !bytes.Contains(data, []byte("%%EOF")) {
				t.Fatal("в PDF нет маркера EOF")
			}
			if len(data) == 0 {
				t.Fatal("PDF пуст")
			}
		})
	}
}

// TestPDFLayout проверяет вписывание сцены в A3 landscape и центрирование.
func TestPDFLayout(t *testing.T) {
	const pageWidth, pageHeight = 1190.55, 841.89
	t.Run("маленькая сцена не увеличивается", func(t *testing.T) {
		scale, offsetX, offsetY := pdfLayout(Scene{Width: 400, Height: 300}, pageWidth, pageHeight)
		if scale != 1 {
			t.Fatalf("масштаб = %v, хотим 1", scale)
		}
		if offsetX != (pageWidth-400)/2 || offsetY != (pageHeight-300)/2 {
			t.Fatalf("смещение = %v,%v", offsetX, offsetY)
		}
	})
	t.Run("большая сцена вписывается", func(t *testing.T) {
		scale, offsetX, offsetY := pdfLayout(Scene{Width: 4000, Height: 3000}, pageWidth, pageHeight)
		wantScale := math.Min((pageWidth-2*pdfPageMargin)/4000, (pageHeight-2*pdfPageMargin)/3000)
		if math.Abs(scale-wantScale) > 1e-9 {
			t.Fatalf("масштаб = %v, хотим %v", scale, wantScale)
		}
		if offsetX < 0 || offsetY < 0 {
			t.Fatalf("сцена вышла за поля: %v,%v", offsetX, offsetY)
		}
		if offsetX+4000*scale > pageWidth || offsetY+3000*scale > pageHeight {
			t.Fatalf("сцена не помещается на страницу: %v×%v", offsetX+4000*scale, offsetY+3000*scale)
		}
	})
	t.Run("нулевая сцена", func(t *testing.T) {
		scale, _, _ := pdfLayout(Scene{}, pageWidth, pageHeight)
		if !finite(scale) || scale <= 0 {
			t.Fatalf("масштаб = %v", scale)
		}
	})
}

// TestLatinize проверяет транслитерацию для core-шрифта PDF.
func TestLatinize(t *testing.T) {
	tests := map[string]string{
		"Иван Романов":      "Ivan Romanov",
		"Пётр":              "Petr",
		"Анна-Мария":        "Anna-Mariya",
		"Щукин":             "Shchukin",
		"РОМАНОВ":           "ROMANOV",
		"— «Ёлка»":          `- "Elka"`,
		"Юлия Яковлевна":    "Yuliya Yakovlevna",
		"Ivan":              "Ivan",
		"1900-1918":         "1900-1918",
		"род. 1870":         "rod. 1870",
		"ум. 1940":          "um. 1940",
		"ъь":                "",
		"":                  "",
		"  Иван  ":          "Ivan",
		"李明":                "??",
		"Ольга…":            "Olga.",
		"Іван Ґудзь":        "Ivan Gudz",
		"Семён & Семёновна": "Semen & Semenovna",
		"Мария\nРоманова":   "Mariya Romanova",
		"Катерина-Мария":    "Katerina-Mariya",
		"гр. Щ.":            "gr. Shch.",
		"ударение \u0301":   "udarenie ?",
	}
	for input, want := range tests {
		if got := latinize(input); got != want {
			t.Fatalf("latinize(%q) = %q, хотим %q", input, got, want)
		}
	}
}

// TestRenderPDFCyrillic проверяет, что кириллическая сцена не роняет PDF и в
// байтах нет сырых UTF-8 кириллических имён.
func TestRenderPDFCyrillic(t *testing.T) {
	scene := sampleScene()
	data, err := RenderPDF(scene)
	if err != nil {
		t.Fatalf("RenderPDF: %v", err)
	}
	if bytes.Contains(data, []byte("Иван")) {
		t.Fatal("в PDF попало необработанное кириллическое имя")
	}
	if !bytes.HasPrefix(data, []byte("%PDF")) || len(data) < 1000 {
		t.Fatal("PDF с кириллицей повреждён")
	}
}

// TestRenderPDFInvalidValues проверяет устойчивость к NaN и нулевым размерам.
func TestRenderPDFInvalidValues(t *testing.T) {
	scene := Scene{
		Width:  math.NaN(),
		Height: math.Inf(-1),
		Cards: []Card{
			{PersonID: testCenter, X: math.NaN(), Y: 80, W: 180, H: 64, Title: "Битая"},
			{PersonID: testPartner, X: 20, Y: 80, W: 0, H: 64, Title: "Нулевая"},
		},
		Edges: []Edge{{Kind: "partner", X1: math.NaN(), Y1: 0, X2: 1, Y2: 1}},
	}
	data, err := RenderPDF(scene)
	if err != nil {
		t.Fatalf("RenderPDF: %v", err)
	}
	if !bytes.HasPrefix(data, []byte("%PDF")) {
		t.Fatal("PDF повреждён")
	}
	if strings.Contains(string(data), "NaN") {
		t.Fatal("в PDF попало NaN")
	}
}
