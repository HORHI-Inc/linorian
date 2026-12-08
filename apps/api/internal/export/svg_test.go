package export

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"math"
	"strings"
	"testing"

	"github.com/HORHI-Inc/linorian/apps/api/internal/treeview"
	"github.com/google/uuid"
)

// decodeSVG проверяет, что документ разбирается как XML, и возвращает корневой
// элемент и весь текст документа.
func decodeSVG(t *testing.T, data []byte) (xml.StartElement, string) {
	t.Helper()
	decoder := xml.NewDecoder(bytes.NewReader(data))
	var (
		root  xml.StartElement
		texts strings.Builder
		depth int
	)
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatalf("SVG не разбирается как XML: %v\n%s", err, data)
		}
		switch value := token.(type) {
		case xml.StartElement:
			if depth == 0 {
				root = value
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			texts.Write(value)
		}
	}
	if depth != 0 {
		t.Fatalf("SVG оставил незакрытые элементы: глубина %d", depth)
	}
	return root, texts.String()
}

// TestRenderSVGDocument проверяет состав документа: XML-пролог, корень с
// xmlns, белый фон, заголовок, карточки, рёбра и валидность разметки.
func TestRenderSVGDocument(t *testing.T) {
	scene := sampleScene()
	data, err := RenderSVG(scene)
	if err != nil {
		t.Fatalf("RenderSVG: %v", err)
	}
	body := string(data)
	for _, want := range []string{
		`<?xml version="1.0" encoding="UTF-8"?>`,
		`<svg xmlns="http://www.w3.org/2000/svg"`,
		`fill="#ffffff"`,
		`<title>`,
		`Иван Романов`,
		`1900-1970`,
		`Пётр Романов`,
		`stroke-dasharray="6 4"`,
		centerFill,
		ancestorFill,
		descendantFill,
		`</svg>`,
	} {
		if !strings.Contains(body, want) {
			t.Fatalf("в SVG нет %q:\n%s", want, body)
		}
	}
	if len(body) < 1000 {
		t.Fatalf("SVG подозрительно короткий: %d байт", len(body))
	}
	if lines := strings.Count(body, "<line "); lines != len(scene.Edges) {
		t.Fatalf("линий = %d, хотим %d", lines, len(scene.Edges))
	}

	root, texts := decodeSVG(t, data)
	if root.Name.Local != "svg" {
		t.Fatalf("корневой элемент = %q, хотим svg", root.Name.Local)
	}
	foundNS := false
	for _, attr := range root.Attr {
		if attr.Name.Local == "xmlns" && attr.Value == "http://www.w3.org/2000/svg" {
			foundNS = true
		}
	}
	if !foundNS {
		t.Fatal("у корня нет xmlns=\"http://www.w3.org/2000/svg\"")
	}
	if !strings.Contains(texts, sceneTitle) {
		t.Fatalf("в тексте документа нет заголовка %q", sceneTitle)
	}
	if !strings.Contains(texts, "Иван Романов") {
		t.Fatal("в тексте документа нет имени центра")
	}
}

// TestRenderSVGSize проверяет, что размеры и viewBox берутся из сцены.
func TestRenderSVGSize(t *testing.T) {
	scene := Scene{Width: 800, Height: 600, Cards: []Card{}, Edges: []Edge{}}
	data, err := RenderSVG(scene)
	if err != nil {
		t.Fatalf("RenderSVG: %v", err)
	}
	body := string(data)
	for _, want := range []string{`width="800"`, `height="600"`, `viewBox="0 0 800 600"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("в SVG нет %q", want)
		}
	}
}

// TestRenderSVGEscaping проверяет экранирование имён: документ остаётся
// валидным XML, а после разбора текст совпадает с исходным.
func TestRenderSVGEscaping(t *testing.T) {
	title := `Иван & <Мария> "Тест" 'О'`
	subtitle := `1900 & 1918 < 2000`
	scene := Scene{
		Width:  400,
		Height: 300,
		Cards: []Card{{
			PersonID: testCenter, X: 20, Y: 80, W: 180, H: 64,
			Title: title, Subtitle: subtitle,
		}},
	}
	data, err := RenderSVG(scene)
	if err != nil {
		t.Fatalf("RenderSVG: %v", err)
	}
	body := string(data)
	for _, want := range []string{"&amp;", "&lt;", "&gt;", "&#34;", "&#39;"} {
		if !strings.Contains(body, want) {
			t.Fatalf("в SVG нет экранирования %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "<Мария>") {
		t.Fatal("имя попало в разметку без экранирования")
	}

	_, texts := decodeSVG(t, data)
	if !strings.Contains(texts, title) {
		t.Fatalf("после разбора нет исходного имени %q:\n%s", title, texts)
	}
	if !strings.Contains(texts, subtitle) {
		t.Fatalf("после разбора нет исходной подписи %q", subtitle)
	}
}

// TestRenderSVGAvoidsInjection проверяет, что имя с разметкой не создаёт
// элементов в документе.
func TestRenderSVGAvoidsInjection(t *testing.T) {
	scene := Scene{
		Width:  400,
		Height: 300,
		Cards: []Card{{
			PersonID: testCenter, X: 20, Y: 80, W: 180, H: 64,
			Title: `<script>alert("x")</script>`,
		}},
	}
	data, err := RenderSVG(scene)
	if err != nil {
		t.Fatalf("RenderSVG: %v", err)
	}
	if bytes.Contains(data, []byte("<script>")) {
		t.Fatal("имя создало элемент script в SVG")
	}
	_, texts := decodeSVG(t, data)
	if !strings.Contains(texts, `<script>alert("x")</script>`) {
		t.Fatalf("текст имени искажён: %q", texts)
	}
}

// TestRenderSVGEmptyScene проверяет, что пустая сцена даёт валидный документ.
func TestRenderSVGEmptyScene(t *testing.T) {
	data, err := RenderSVG(EmptyScene())
	if err != nil {
		t.Fatalf("RenderSVG: %v", err)
	}
	if !bytes.HasPrefix(data, []byte(`<?xml version="1.0"`)) {
		t.Fatalf("SVG не начинается с XML-пролога: %q", data[:min(40, len(data))])
	}
	if strings.Contains(string(data), "<line ") {
		t.Fatal("в пустой сцене есть линии")
	}
	_, texts := decodeSVG(t, data)
	if !strings.Contains(texts, sceneTitle) {
		t.Fatalf("в пустой сцене нет заголовка: %q", texts)
	}

	var zero Scene
	if _, err := RenderSVG(zero); err != nil {
		t.Fatalf("RenderSVG нулевой сцены: %v", err)
	}
}

// TestRenderSVGInvalidValues проверяет, что NaN, бесконечность и нулевые
// размеры не попадают в документ.
func TestRenderSVGInvalidValues(t *testing.T) {
	scene := Scene{
		Width:  math.NaN(),
		Height: math.Inf(1),
		Cards: []Card{
			{PersonID: testCenter, X: 20, Y: 80, W: math.NaN(), H: 64, Title: "Битая"},
			{PersonID: testPartner, X: 20, Y: 180, W: 0, H: 64, Title: "Нулевая"},
		},
		Edges: []Edge{{Kind: treeview.EdgeKindParentChild, X1: math.NaN(), Y1: 0, X2: 1, Y2: 1}},
	}
	data, err := RenderSVG(scene)
	if err != nil {
		t.Fatalf("RenderSVG: %v", err)
	}
	body := string(data)
	for _, bad := range []string{"NaN", "+Inf", "-Inf"} {
		if strings.Contains(body, bad) {
			t.Fatalf("в SVG попало %q", bad)
		}
	}
	if strings.Contains(body, "Битая") || strings.Contains(body, "Нулевая") {
		t.Fatal("битые карточки не должны рисоваться")
	}
	decodeSVG(t, data)
}

// TestEscapeXML проверяет экранирование пяти специальных символов.
func TestEscapeXML(t *testing.T) {
	var buf bytes.Buffer
	escapeXML(&buf, `& < > " '`)
	want := "&amp; &lt; &gt; &#34; &#39;"
	if buf.String() != want {
		t.Fatalf("escapeXML = %q, хотим %q", buf.String(), want)
	}
}

// TestRenderSVGEdgeKinds проверяет, что partner рисуется пунктиром, а
// parent-child — сплошной линией.
func TestRenderSVGEdgeKinds(t *testing.T) {
	scene := Scene{
		Width: 400, Height: 300,
		Edges: []Edge{
			{Kind: treeview.EdgeKindParentChild, X1: 10, Y1: 10, X2: 100, Y2: 10},
			{Kind: treeview.EdgeKindPartner, X1: 10, Y1: 20, X2: 100, Y2: 20},
		},
	}
	data, err := RenderSVG(scene)
	if err != nil {
		t.Fatalf("RenderSVG: %v", err)
	}
	body := string(data)
	if got := strings.Count(body, `<line `); got != 2 {
		t.Fatalf("линий = %d, хотим 2", got)
	}
	if got := strings.Count(body, `stroke-dasharray="6 4"`); got != 1 {
		t.Fatalf("пунктирных линий = %d, хотим 1", got)
	}
	if !strings.Contains(body, fmt.Sprintf(`x1="10" y1="10" x2="100" y2="10"`)) {
		t.Fatal("координаты сплошной линии искажены")
	}
}

// TestRenderSVGCardSkipped проверяет, что карточка без идентификатора всё равно
// рисуется (идентификатор не участвует в разметке), но карточка с нулевым
// размером пропускается.
func TestRenderSVGCardSkipped(t *testing.T) {
	scene := Scene{
		Width: 400, Height: 300,
		Cards: []Card{
			{PersonID: uuid.Nil, X: 20, Y: 80, W: 180, H: 64, Title: "Без id"},
			{PersonID: testCenter, X: 20, Y: 180, W: 0, H: 64, Title: "Нулевая"},
		},
	}
	data, err := RenderSVG(scene)
	if err != nil {
		t.Fatalf("RenderSVG: %v", err)
	}
	body := string(data)
	if !strings.Contains(body, "Без id") {
		t.Fatal("карточка с нулевым PersonID не нарисована")
	}
	if strings.Contains(body, "Нулевая") {
		t.Fatal("карточка с нулевой шириной нарисована")
	}
}
