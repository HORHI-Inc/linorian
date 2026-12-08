package export

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"strconv"

	"github.com/HORHI-Inc/linorian/apps/api/internal/treeview"
)

// Цвета карточек по положению относительно центра: центральная персона,
// предки и потомки различаются, чтобы поколения читались без легенды.
const (
	centerFill       = "#e0f2fe"
	centerStroke     = "#0284c7"
	ancestorFill     = "#f1f5f9"
	ancestorStroke   = "#64748b"
	descendantFill   = "#fef3c7"
	descendantStroke = "#d97706"
	cardTitleColor   = "#0f172a"
	cardTextColor    = "#475569"
	edgeColor        = "#94a3b8"
	background       = "#ffffff"
	fontFamily       = "Georgia, 'Times New Roman', serif"
	textFontFamily   = "Verdana, Geneva, sans-serif"
)

// RenderSVG рисует сцену в самостоятельный SVG-документ: белый фон, заголовок,
// карточки с рамкой и текстом, линии parent-child и partner. Внешних ресурсов
// нет — используются только семейства шрифтов, установленные в системе.
//
// Имена и подписи экранируются как XML-текст (& < > " '), поэтому документ
// остаётся валидным при любом содержимом. Переданные размеры сцены
// нормализуются: неположительные заменяются минимальными.
func RenderSVG(scene Scene) ([]byte, error) {
	width, height := sceneSize(scene)

	var buf bytes.Buffer
	buf.Grow(1024 + len(scene.Cards)*420 + len(scene.Edges)*160)
	buf.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	buf.WriteByte('\n')
	fmt.Fprintf(&buf,
		`<svg xmlns="http://www.w3.org/2000/svg" version="1.1" width="%s" height="%s" viewBox="0 0 %s %s">`,
		num(width), num(height), num(width), num(height))
	buf.WriteByte('\n')

	buf.WriteString("  <title>")
	escapeXML(&buf, sceneTitle)
	buf.WriteString("</title>\n")

	fmt.Fprintf(&buf, `  <rect x="0" y="0" width="%s" height="%s" fill="%s"/>`, num(width), num(height), background)
	buf.WriteByte('\n')

	buf.WriteString("  <g id=\"title\">\n")
	fmt.Fprintf(&buf,
		`    <text x="%s" y="%s" font-family="%s" font-size="22" font-weight="bold" fill="%s">`,
		num(sceneMargin), num(sceneMargin+22), fontFamily, cardTitleColor)
	escapeXML(&buf, sceneTitle)
	buf.WriteString("</text>\n  </g>\n")

	buf.WriteString("  <g id=\"edges\" stroke-linecap=\"round\">\n")
	for _, edge := range scene.Edges {
		if !finite(edge.X1, edge.Y1, edge.X2, edge.Y2) {
			continue
		}
		if edge.Kind == treeview.EdgeKindPartner {
			fmt.Fprintf(&buf,
				`    <line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1.5" stroke-dasharray="6 4"/>`,
				num(edge.X1), num(edge.Y1), num(edge.X2), num(edge.Y2), edgeColor)
		} else {
			fmt.Fprintf(&buf,
				`    <line x1="%s" y1="%s" x2="%s" y2="%s" stroke="%s" stroke-width="1.5"/>`,
				num(edge.X1), num(edge.Y1), num(edge.X2), num(edge.Y2), edgeColor)
		}
		buf.WriteByte('\n')
	}
	buf.WriteString("  </g>\n")

	buf.WriteString("  <g id=\"cards\">\n")
	for _, card := range scene.Cards {
		renderSVGCard(&buf, card)
	}
	buf.WriteString("  </g>\n")

	buf.WriteString("</svg>\n")
	return buf.Bytes(), nil
}

// renderSVGCard рисует одну карточку: рамку, имя и годы жизни.
func renderSVGCard(buf *bytes.Buffer, card Card) {
	if !finite(card.X, card.Y, card.W, card.H) || card.W <= 0 || card.H <= 0 {
		return
	}
	fill, stroke := cardColors(card.Generation)
	centerX := card.X + card.W/2
	buf.WriteString("    <g>\n")
	fmt.Fprintf(buf,
		`      <rect x="%s" y="%s" width="%s" height="%s" rx="8" ry="8" fill="%s" stroke="%s" stroke-width="1.5"/>`,
		num(card.X), num(card.Y), num(card.W), num(card.H), fill, stroke)
	buf.WriteByte('\n')
	fmt.Fprintf(buf,
		`      <text x="%s" y="%s" text-anchor="middle" font-family="%s" font-size="14" font-weight="600" fill="%s">`,
		num(centerX), num(card.Y+26), textFontFamily, cardTitleColor)
	escapeXML(buf, card.Title)
	buf.WriteString("</text>\n")
	if card.Subtitle != "" {
		fmt.Fprintf(buf,
			`      <text x="%s" y="%s" text-anchor="middle" font-family="%s" font-size="11" fill="%s">`,
			num(centerX), num(card.Y+46), textFontFamily, cardTextColor)
		escapeXML(buf, card.Subtitle)
		buf.WriteString("</text>\n")
	}
	buf.WriteString("    </g>\n")
}

// cardColors возвращает заливку и обводку карточки по поколению.
func cardColors(generation int) (string, string) {
	switch {
	case generation < 0:
		return ancestorFill, ancestorStroke
	case generation > 0:
		return descendantFill, descendantStroke
	default:
		return centerFill, centerStroke
	}
}

// escapeXML пишет текст с экранированием XML: & < > " '. Именно поэтому
// имена из базы не могут сломать документ или внедрить разметку.
func escapeXML(buf *bytes.Buffer, value string) {
	_ = xml.EscapeText(buf, []byte(value))
}

// sceneSize возвращает безопасные размеры сцены: неположительные и
// нечисловые значения заменяются размерами пустой сцены.
func sceneSize(scene Scene) (float64, float64) {
	width, height := scene.Width, scene.Height
	if !finite(width) || width <= 0 {
		width = EmptyScene().Width
	}
	if !finite(height) || height <= 0 {
		height = EmptyScene().Height
	}
	return width, height
}

// finite сообщает, что все числа конечны (не NaN и не бесконечность).
func finite(values ...float64) bool {
	for _, value := range values {
		if math.IsNaN(value) || math.IsInf(value, 0) {
			return false
		}
	}
	return true
}

// num форматирует число для XML-атрибутов без хвостовых нулей.
func num(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}
