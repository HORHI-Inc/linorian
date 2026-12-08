package export

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"unicode"

	"github.com/HORHI-Inc/linorian/apps/api/internal/treeview"
	"github.com/go-pdf/fpdf"
)

// Параметры PDF-страницы. Формат A3 landscape задан спецификацией EP-006;
// сцена масштабируется целиком, чтобы на странице поместились все карточки.
const (
	pdfPageSize   = "A3"
	pdfPageOrient = "L"
	pdfPageMargin = 24.0
)

// RenderPDF рисует сцену в PDF формата A3 landscape тем же составом, что и
// SVG: заголовок, карточки с рамкой и текстом, линии parent-child/partner.
//
// Используется pure-Go библиотека go-pdf/fpdf и её встроенный core-шрифт
// Helvetica (Windows-1252). Внешние файлы шрифтов не подключаются. Поэтому
// кириллица транслитерируется в латиницу, а символы вне таблицы заменяются на
// «?»: это ограничение первой версии, полная кириллица требует внедрения TTF.
// Пустая сцена даёт валидный документ с одним заголовком.
func RenderPDF(scene Scene) ([]byte, error) {
	pdf := fpdf.New(pdfPageOrient, "pt", pdfPageSize, "")
	pdf.SetMargins(0, 0, 0)
	pdf.SetAutoPageBreak(false, 0)
	pdf.SetCompression(true)
	pdf.SetTitle("LINORIAN tree", false)
	pdf.SetCreator("LINORIAN", false)
	pdf.AddPage()

	pageWidth, pageHeight := pdf.GetPageSize()
	scale, offsetX, offsetY := pdfLayout(scene, pageWidth, pageHeight)

	// Явный белый фон: документ должен выглядеть одинаково в любом просмотрщике.
	pdf.SetFillColor(255, 255, 255)
	pdf.Rect(0, 0, pageWidth, pageHeight, "F")

	transformX := func(x float64) float64 { return offsetX + x*scale }
	transformY := func(y float64) float64 { return offsetY + y*scale }

	renderPDFTitle(pdf, transformX(sceneMargin), transformY(sceneMargin), scale)
	renderPDFEdges(pdf, scene, transformX, transformY, scale)
	renderPDFCards(pdf, scene, transformX, transformY, scale)

	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, fmt.Errorf("export: собрать PDF: %w", err)
	}
	return buf.Bytes(), nil
}

// pdfLayout подбирает масштаб и смещение сцены на странице: сцена целиком
// вписывается в поля и центрируется. Увеличивать сцену больше единицы не
// нужно — A3 и так крупный лист.
func pdfLayout(scene Scene, pageWidth, pageHeight float64) (scale, offsetX, offsetY float64) {
	width, height := sceneSize(scene)
	scale = math.Min(
		(pageWidth-2*pdfPageMargin)/width,
		(pageHeight-2*pdfPageMargin)/height,
	)
	if !finite(scale) || scale <= 0 {
		scale = 1
	}
	if scale > 1 {
		scale = 1
	}
	offsetX = (pageWidth - width*scale) / 2
	offsetY = (pageHeight - height*scale) / 2
	return scale, offsetX, offsetY
}

// renderPDFTitle рисует заголовок сцены. Размер шрифта не привязан жёстко к
// масштабу: на большой сцене заголовок иначе стал бы нечитаемым.
func renderPDFTitle(pdf *fpdf.Fpdf, x, y, scale float64) {
	fontSize := math.Max(9, math.Min(22, 22*scale))
	pdf.SetFont("Helvetica", "B", fontSize)
	pdf.SetTextColor(15, 23, 42)
	title := latinize(sceneTitle)
	if title == "" {
		title = "LINORIAN"
	}
	pdf.SetXY(x, y)
	pdf.CellFormat(pdf.GetStringWidth(title)+2, fontSize, title, "", 0, "L", false, 0, "")
}

// renderPDFEdges рисует линии под карточками. Рёбра partner — пунктиром,
// остальные — сплошной линией.
func renderPDFEdges(pdf *fpdf.Fpdf, scene Scene, transformX, transformY func(float64) float64, scale float64) {
	lineWidth := math.Max(0.2, 1.2*scale)
	pdf.SetLineWidth(lineWidth)
	pdf.SetDrawColor(148, 163, 184)
	for _, edge := range scene.Edges {
		if !finite(edge.X1, edge.Y1, edge.X2, edge.Y2) {
			continue
		}
		if edge.Kind == treeview.EdgeKindPartner {
			pdf.SetDashPattern([]float64{math.Max(1, 6*scale), math.Max(0.5, 4*scale)}, 0)
		} else {
			pdf.SetDashPattern([]float64{}, 0)
		}
		pdf.Line(transformX(edge.X1), transformY(edge.Y1), transformX(edge.X2), transformY(edge.Y2))
	}
	pdf.SetDashPattern([]float64{}, 0)
}

// renderPDFCards рисует заливку, рамку и текст карточек. Текст экранируется не
// как XML, а транслитерацией: core-шрифт Helvetica не содержит кириллицы.
func renderPDFCards(pdf *fpdf.Fpdf, scene Scene, transformX, transformY func(float64) float64, scale float64) {
	lineWidth := math.Max(0.2, 1.2*scale)
	pdf.SetLineWidth(lineWidth)
	for _, card := range scene.Cards {
		if !finite(card.X, card.Y, card.W, card.H) || card.W <= 0 || card.H <= 0 {
			continue
		}
		x, y := transformX(card.X), transformY(card.Y)
		width, height := card.W*scale, card.H*scale
		fill, stroke := pdfCardColors(card.Generation)
		pdf.SetFillColor(fill[0], fill[1], fill[2])
		pdf.SetDrawColor(stroke[0], stroke[1], stroke[2])
		pdf.Rect(x, y, width, height, "DF")

		padding := math.Max(1, 6*scale)
		titleSize := 14 * scale
		if titleSize >= 1 {
			pdf.SetFont("Helvetica", "B", titleSize)
			pdf.SetTextColor(15, 23, 42)
			title := pdfFitText(pdf, latinize(card.Title), width-2*padding)
			if title == "" {
				title = "?"
			}
			pdf.SetXY(x+padding, y+math.Max(1, 8*scale))
			pdf.CellFormat(width-2*padding, titleSize, title, "", 0, "C", false, 0, "")
		}

		if card.Subtitle != "" {
			subtitleSize := 11 * scale
			if subtitleSize >= 1 {
				pdf.SetFont("Helvetica", "", subtitleSize)
				pdf.SetTextColor(71, 85, 105)
				subtitle := pdfFitText(pdf, latinize(card.Subtitle), width-2*padding)
				if subtitle != "" {
					pdf.SetXY(x+padding, y+math.Max(1, 36*scale))
					pdf.CellFormat(width-2*padding, subtitleSize, subtitle, "", 0, "C", false, 0, "")
				}
			}
		}
	}
}

// pdfCardColors возвращает RGB заливки и обводки по поколению — те же роли,
// что и в SVG.
func pdfCardColors(generation int) ([3]int, [3]int) {
	switch {
	case generation < 0:
		return [3]int{241, 245, 249}, [3]int{100, 116, 139}
	case generation > 0:
		return [3]int{254, 243, 199}, [3]int{217, 119, 6}
	default:
		return [3]int{224, 242, 254}, [3]int{2, 132, 199}
	}
}

// pdfFitText обрезает строку по ширине карточки и добавляет многоточие.
// Строка уже транслитерирована в ASCII, поэтому обрезка по байтам безопасна.
func pdfFitText(pdf *fpdf.Fpdf, text string, maxWidth float64) string {
	if maxWidth <= 0 {
		return ""
	}
	if pdf.GetStringWidth(text) <= maxWidth {
		return text
	}
	const suffix = "..."
	for len(text) > 0 {
		text = text[:len(text)-1]
		if text == "" {
			return suffix
		}
		if pdf.GetStringWidth(text+suffix) <= maxWidth {
			return text + suffix
		}
	}
	return suffix
}

// translit — таблица транслитерации кириллицы в латиницу для core-шрифта PDF.
// Набор покрывает русский, украинский и белорусский алфавиты; остальные
// нелатинские символы заменяются на «?».
var translit = map[rune]string{
	'а': "a", 'б': "b", 'в': "v", 'г': "g", 'д': "d", 'е': "e", 'ё': "e",
	'ж': "zh", 'з': "z", 'и': "i", 'й': "i", 'к': "k", 'л': "l", 'м': "m",
	'н': "n", 'о': "o", 'п': "p", 'р': "r", 'с': "s", 'т': "t", 'у': "u",
	'ф': "f", 'х': "kh", 'ц': "ts", 'ч': "ch", 'ш': "sh", 'щ': "shch",
	'ъ': "", 'ы': "y", 'ь': "", 'э': "e", 'ю': "yu", 'я': "ya",
	'А': "A", 'Б': "B", 'В': "V", 'Г': "G", 'Д': "D", 'Е': "E", 'Ё': "E",
	'Ж': "Zh", 'З': "Z", 'И': "I", 'Й': "I", 'К': "K", 'Л': "L", 'М': "M",
	'Н': "N", 'О': "O", 'П': "P", 'Р': "R", 'С': "S", 'Т': "T", 'У': "U",
	'Ф': "F", 'Х': "Kh", 'Ц': "Ts", 'Ч': "Ch", 'Ш': "Sh", 'Щ': "Shch",
	'Ъ': "", 'Ы': "Y", 'Ь': "", 'Э': "E", 'Ю': "Yu", 'Я': "Ya",
	'і': "i", 'ї': "i", 'є': "e", 'ґ': "g",
	'І': "I", 'Ї': "I", 'Є': "E", 'Ґ': "G",
	'ў': "u", 'Ў': "U",
	'—': "-", '–': "-", '«': `"`, '»': `"`, '“': `"`, '”': `"`, '„': `"`,
	'‘': "'", '’': "'", '…': ".", '№': "No", '·': "-", '•': "-",
}

// latinize переводит строку в ASCII для core-шрифта Helvetica: латиница и
// цифры остаются, кириллица транслитерируется, остальное заменяется на «?».
// Пробельные символы схлопываются в обычный пробел.
func latinize(value string) string {
	var buf strings.Builder
	buf.Grow(len(value))
	for _, r := range value {
		switch {
		case r >= 0x20 && r <= 0x7e:
			buf.WriteRune(r)
		case unicode.IsSpace(r):
			buf.WriteByte(' ')
		case translit[r] != "":
			buf.WriteString(translit[r])
		default:
			if _, ok := translit[r]; ok {
				// Буквы без собственного звука (ъ, ь) просто опускаются.
				continue
			}
			buf.WriteByte('?')
		}
	}
	return strings.TrimSpace(buf.String())
}
