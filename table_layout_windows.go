//go:build windows

package documents

import (
	"math"
	"regexp"
	"sort"
	"unicode"
)

// Keep exact filtered character positions. Geometry can suggest a grouping,
// but must never be used to concatenate unrelated source fragments.
type tableField struct {
	left, right float64
	glyphs      []layoutGlyph
}
type tableLine struct {
	y, top, bottom float64
	fields         []tableField
}

func tableLines(gs []layoutGlyph, bounds bodyBounds) []tableLine {
	var lines []tableLine
	for _, g := range gs {
		x := (g.x + g.u) / 2
		if x < bounds.x || x > bounds.u || g.y < bounds.y || g.y > bounds.v {
			continue
		}
		if len(lines) == 0 || g.y-lines[len(lines)-1].y > 2.8 {
			lines = append(lines, tableLine{y: g.y, top: g.y, bottom: g.y, fields: []tableField{{}}})
		}
		line := &lines[len(lines)-1]
		line.top = min(line.top, g.y-g.h/2)
		line.bottom = max(line.bottom, g.y+g.h/2)
		line.fields[0].glyphs = append(line.fields[0].glyphs, g)
	}
	for i := range lines {
		line := &lines[i]
		row := line.fields[0].glyphs
		sort.SliceStable(row, func(i, j int) bool { return row[i].x < row[j].x })
		line.fields = nil
		for _, g := range row {
			n := len(line.fields)
			if n == 0 || g.x-line.fields[n-1].right >= max(4, .65*g.h) {
				line.fields = append(line.fields, tableField{left: g.x, right: g.u})
			}
			f := &line.fields[len(line.fields)-1]
			f.right = max(f.right, g.u)
			f.glyphs = append(f.glyphs, g)
		}
	}
	return lines
}

// Recognize a narrow literal grammar, without parsing a number or applying
// a unit conversion. A separated exponent, error bar or footnote needs review.
var measurementLiteral = regexp.MustCompile("^[+−-]?([0-9]+([.,][0-9]+)?|[.,][0-9]+)([eE][+−-]?[0-9]+)?( ?(%|[a-zA-Zµμ°Ω]+(/[a-zA-Zµμ]+)?))?$")

func (f tableField) literal(data inspectedPage) string {
	start, last := f.glyphs[0].index, f.glyphs[0].index
	for _, g := range f.glyphs[1:] {
		if g.index <= last || g.index > last+2 || g.index == last+2 && data.text[last+1] != ' ' {
			return ""
		}
		last = g.index
	}
	if last-start > 95 {
		return ""
	}
	return string(data.text[start : last+1])
}

func tableLabel(s string) bool {
	letters := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			letters++
			continue
		}
		switch r {
		case ' ', '-', '(', ')', '/', '%', '°':
		default:
			return false
		}
	}
	return letters > 0 && s[len(s)-1] != '-' && s[0] != '-'
}

func headerLine(l tableLine, data inspectedPage) bool {
	if len(l.fields) < 2 || len(l.fields) > 15 {
		return false
	}
	for _, f := range l.fields {
		if !tableLabel(f.literal(data)) {
			return false
		}
	}
	return true
}

func measureLine(l tableLine, data inspectedPage) bool {
	if len(l.fields) < 2 || len(l.fields) > 15 || !tableLabel(l.fields[0].literal(data)) {
		return false
	}
	for _, f := range l.fields[1:] {
		s := f.literal(data)
		if !measurementLiteral.MatchString(s) || s[len(s)-1] == 'E' || s[len(s)-1] == 'e' {
			return false
		}
	}
	return true
}

// At least one alignment (left, center, right) must recur in every row
// of each column, with a shared empty gutter between adjacent columns.
func consistentColumns(lines []tableLine) bool {
	for col, first := range lines[0].fields {
		left, center, right := true, true, true
		maxRight, minNext := first.right, math.Inf(1)
		for _, l := range lines {
			if len(l.fields) != len(lines[0].fields) {
				return false
			}
			f := l.fields[col]
			left = left && math.Abs(first.left-f.left) <= 3
			center = center && math.Abs(first.left+first.right-f.left-f.right) <= 6
			right = right && math.Abs(first.right-f.right) <= 3
			maxRight = max(maxRight, f.right)
			if col+1 < len(l.fields) {
				minNext = min(minNext, l.fields[col+1].left)
			}
		}
		if (!left && !center && !right) || minNext-maxRight < 5 {
			return false
		}
	}
	return true
}

// A region can still be useful if rows include uncertainties, missing
// values or non-text symbols. No transcription uses this weaker test.
func numericBand(l tableLine, data inspectedPage) bool {
	if len(l.fields) < 3 || len(l.fields) > 15 {
		return false
	}
	numeric := 0
	for _, f := range l.fields[1:] {
		digits := 0
		letters := 0
		for _, g := range f.glyphs {
			if g.digits > 0 {
				digits++
			}
			if unicode.IsLetter(data.text[g.index]) {
				letters++
			}
		}
		if digits > 0 && letters <= 3 {
			numeric++
		}
	}
	return numeric >= 2 && numeric*2 >= len(l.fields)-1
}

func whitespaceBodies(gs []layoutGlyph, crop Region, data inspectedPage, paired []bodyBounds) []bodyBounds {
	page := bodyBounds{0, 0, crop.Right - crop.Left, crop.Top - crop.Bottom}
	lines := tableLines(gs, page)
	var out []bodyBounds
	for i := 0; i < len(lines); {
		if !numericBand(lines[i], data) && !measureLine(lines[i], data) {
			i++
			continue
		}
		end := i + 1
		for end < len(lines) && lines[end].y-lines[end-1].y < 32 && len(lines[end].fields) == len(lines[i].fields) && (numericBand(lines[end], data) || measureLine(lines[end], data)) {
			end++
		}
		start := i
		i = end
		// Require a consistent run. Two-column lists additionally need a
		// text header and the strict measurement format on every body row.
		if end-start < 3 || end-start > 30 || !consistentColumns(lines[start:end]) {
			continue
		}
		if start > 0 && lines[start].y-lines[start-1].y < 32 && headerLine(lines[start-1], data) && consistentColumns(lines[start-1:end]) {
			start--
		} else if len(lines[start].fields) == 2 || !tableLabel(lines[start].fields[0].literal(data)) {
			continue
		}
		b := bodyBounds{page.u, lines[start].top - 2, 0, lines[end-1].bottom + 2}
		for _, line := range lines[start:end] {
			b.x = min(b.x, line.fields[0].left-3)
			b.u = max(b.u, line.fields[len(line.fields)-1].right+3)
		}
		if b.x < 0 || b.u > page.u || b.y < 0 || b.v > page.v {
			continue
		}
		overlaps := false
		for _, p := range paired {
			if b.inside(p) > 0 {
				overlaps = true
				break
			}
		}
		if !overlaps {
			out = append(out, b)
		}
	}
	return out
}

// Whitespace gives no hard boundary. A second nearby line could be an
// additional header level or a continuation of a truncated data row.
func adjacentText(gs []layoutGlyph, b bodyBounds) bool {
	for _, g := range gs {
		if g.u <= b.x || g.x >= b.u {
			continue
		}
		if g.y < b.y && b.y-g.y < 1.5*g.h || g.y > b.v && g.y-b.v < 1.5*g.h {
			return true
		}
	}
	return false
}
