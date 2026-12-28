//go:build windows

package documents

import (
	"math"
	"regexp"
	"sort"
	"strings"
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
// a unit conversion. A separated exponent or footnote needs review.
var measurementLiteral = regexp.MustCompile("^[+−-]?(?:[0-9]+(?:[.,][0-9]+)?|[.,][0-9]+)(?:[eE][+−-]?[0-9]+)?(?: ?([%a-zA-Zµμ°Ω/]+[23]?))?$")

// This is a transcription guard, not a parser for arbitrary physical units.
// Keep the exact spelling. Never convert quantities or choose between units.
var simpleUnit = regexp.MustCompile("^(?:%|C|cycles?|°[CF]|[kMGTcdmunµμp]?(?:g|m[23]?|s|L|l|W|V|A|N|J|K|Pa|Hz|mol|Ω)|min|h)(?:/[kcdmunµμ]?(?:g|m[23]?|s|L|l|h|mol))?$")

func measurementUnit(s string) (string, bool) {
	for _, marker := range []string{" +/- ", " ± "} {
		if base, radius, ok := strings.Cut(s, marker); ok {
			m := measurementLiteral.FindStringSubmatch(base)
			if m == nil || m[1] != "" || radius == "" || strings.ContainsAny(radius[:1], "+-") || strings.HasPrefix(radius, "−") {
				return "", false
			}
			s = radius
			break
		}
	}
	m := measurementLiteral.FindStringSubmatch(s)
	if m == nil {
		return "", false
	}
	return m[1], m[1] == "" || simpleUnit.MatchString(m[1])
}

func narrativeNumber(s string) bool {
	m := measurementLiteral.FindStringSubmatch(s)
	return m != nil && len(m[1]) > 4 && !simpleUnit.MatchString(m[1])
}

// Associate a separate unit only in an explicit label/value/unit layout.
func hasUnitColumn(header tableLine, data inspectedPage) bool {
	if len(header.fields) != 3 {
		return false
	}
	title := strings.ToLower(header.fields[2].literal(data))
	return (title == "unit" || title == "units") && strings.EqualFold(header.fields[1].literal(data), "value")
}

func labelValueUnit(row tableLine, data inspectedPage) bool {
	if len(row.fields) != 3 || !tableLabel(row.fields[0].literal(data)) {
		return false
	}
	unit, ok := measurementUnit(row.fields[1].literal(data))
	return ok && unit == "" && simpleUnit.MatchString(row.fields[2].literal(data))
}

// Keep the region even if the row label conflicts with the unit column.
// A parenthesized suffix must be unambiguous and match exactly.
func rowUnitAgrees(label, unit string) bool {
	if strings.ContainsAny(label, "()") {
		_, suffix, ok := strings.Cut(label, "(")
		return ok && strings.HasSuffix(suffix, ")") && strings.TrimSpace(strings.TrimSuffix(suffix, ")")) == unit
	}
	words := strings.Fields(label)
	if len(words) > 1 {
		last := words[len(words)-1]
		return !simpleUnit.MatchString(last) || last == unit
	}
	return true
}

// Reject duplicate headers, unmatched parenthesized units and inconsistent
// column suffixes. A missing unit stays absent even when the header has one.
func compatibleHeadings(lines []tableLine, data inspectedPage) bool {
	if !supportedAssignments(lines, data) {
		return false
	}
	seen := map[string]bool{}
	for col, f := range lines[0].fields {
		header := f.literal(data)
		key := strings.ToLower(strings.Join(strings.Fields(header), " "))
		if key == "" || seen[key] {
			return false
		}
		seen[key] = true
		if col == 0 {
			continue
		}
		if col == 2 && hasUnitColumn(lines[0], data) {
			for _, row := range lines[1:] {
				if !labelValueUnit(row, data) || !rowUnitAgrees(row.fields[0].literal(data), row.fields[2].literal(data)) {
					return false
				}
			}
			continue
		}
		if strings.EqualFold(header, "unit") || strings.EqualFold(header, "units") {
			return false
		}
		expected := ""
		if strings.ContainsAny(header, "()") {
			_, suffix, ok := strings.Cut(header, "(")
			if !ok || !strings.HasSuffix(suffix, ")") {
				return false
			}
			expected = strings.TrimSpace(strings.TrimSuffix(suffix, ")"))
			if !simpleUnit.MatchString(expected) {
				return false
			}
		} else {
			words := strings.Fields(header)
			suffix := words[len(words)-1]
			if simpleUnit.MatchString(suffix) {
				expected = suffix
			}
			if strings.Contains(header, "/") && expected == "" {
				return false
			}
		}
		unit := ""
		for i, row := range lines[1:] {
			_, next, ok := reading(row.fields[col].literal(data))
			if !ok || i > 0 && unit != next || expected != "" && next != "" && expected != next {
				return false
			}
			unit = next
		}
	}
	return true
}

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
	for pos, r := range s {
		if r >= '0' && r <= '9' && pos > 0 && letters > 0 {
			continue
		}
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

// A run of four-digit column headings is plausible only with an
// explicit separator. The paint check must confirm the rule as well.
func yearHeadings(lines []tableLine, rules []tableRule, crop Region, data inspectedPage) (float64, bool) {
	h := lines[0]
	if len(h.fields) < 3 || len(h.fields) > 15 {
		return 0, false
	}
	prev := 0
	for _, f := range h.fields[1:] {
		if len(f.glyphs) != 4 || len(f.literal(data)) != 4 {
			return 0, false
		}
		v := 0
		for _, g := range f.glyphs {
			if g.digits != 1 {
				return 0, false
			}
			v = v*10 + int(data.text[g.index]-'0')
		}
		if v < 1000 || v <= prev {
			return 0, false
		}
		prev = v
	}
	if !tableLabel(h.fields[0].literal(data)) {
		return 0, false
	}
	for _, r := range rules {
		if r.y > h.y && r.y < lines[1].y && r.l <= h.fields[0].left && r.r >= h.fields[len(h.fields)-1].right {
			return crop.Top - r.y, true
		}
	}
	return 0, false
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
	if len(l.fields) < 2 || len(l.fields) > 15 || !sampleLabel(l.fields[0].literal(data)) {
		return false
	}
	for _, f := range l.fields[1:] {
		s := f.literal(data)
		if _, _, ok := reading(s); !ok {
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
			if data.text[g.index] == '=' {
				return false
			}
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

// Build local columns from the first data line, rather than assuming
// everything printed on one baseline belongs to the same table.
func dataRuns(line tableLine, data inspectedPage) [][2]int {
	var runs [][2]int
	for i := 0; i < len(line.fields)-1; {
		if !sampleLabel(line.fields[i].literal(data)) {
			i++
			continue
		}
		j := i + 1
		for j < len(line.fields) {
			if _, _, ok := reading(line.fields[j].literal(data)); !ok {
				break
			}
			j++
		}
		if j-i == 2 && j < len(line.fields) && simpleUnit.MatchString(line.fields[j].literal(data)) {
			j++
		}
		if j-i >= 2 && j-i <= 15 {
			runs = append(runs, [2]int{i, j})
		}
		i = j
	}
	return runs
}

// Each observed field must agree with a different column. A sparse row
// can support localization but can never acquire invented empty cells.
func fitsDataLine(row tableLine, seed []tableField, data inspectedPage) bool {
	if len(row.fields) < 2 || len(row.fields) > len(seed) || !(measureLine(row, data) || labelValueUnit(row, data)) {
		return false
	}
	prev := -1
	for j, f := range row.fields {
		match := -1
		for k, base := range seed {
			if (j == 0) != (k == 0) {
				continue
			}
			if math.Abs(f.left-base.left) <= 3 || math.Abs(f.right-base.right) <= 3 || math.Abs(f.left+f.right-base.left-base.right) <= 6 {
				if match != -1 {
					return false
				}
				match = k
			}
		}
		if match <= prev {
			return false
		}
		prev = match
	}
	return true
}

func lineBetween(l tableLine, x, u float64) tableLine {
	first := sort.Search(len(l.fields), func(i int) bool { return l.fields[i].left >= x })
	last := sort.Search(len(l.fields), func(i int) bool { return l.fields[i].left >= u })
	l.fields = l.fields[first:last]
	return l
}

func touchesBody(b bodyBounds, others []bodyBounds) bool {
	for _, k := range others {
		if b.inside(k) > 0 {
			return true
		}
	}
	return false
}

// Candidate centers in a loose heading can differ from value anchors.
// Include the heading for inspection; strict cell checks still run later.
func localBodies(lines []tableLine, page bodyBounds, data inspectedPage, rules []tableRule) []bodyBounds {
	var found []bodyBounds
	for i := 1; i+1 < len(lines); i++ {
		first := lines[i]
		if len(first.fields) > 32 || first.y-lines[i-1].y >= 32 {
			continue
		}
		for _, run := range dataRuns(first, data) {
			seed := first.fields[run[0]:run[1]]
			x, u := 0., page.u
			if run[0] > 0 {
				x = (first.fields[run[0]-1].right + seed[0].left) / 2
			}
			if run[1] < len(first.fields) {
				u = (seed[len(seed)-1].right + first.fields[run[1]].left) / 2
			}
			h := lineBetween(lines[i-1], x, u)
			if len(h.fields) != len(seed) || !headerLine(h, data) {
				continue
			}
			b := bodyBounds{h.fields[0].left, h.top - 2, h.fields[len(seed)-1].right, first.bottom}
			complete, rows := 0, 0
			for k := i; k < len(lines) && k < i+31 && lines[k].y-lines[k-1].y < 32; k++ {
				row := lineBetween(lines[k], x, u)
				if !fitsDataLine(row, seed, data) {
					break
				}
				if len(row.fields) == len(seed) {
					complete++
				}
				rows++
				b.x = min(b.x, row.fields[0].left)
				b.u = max(b.u, row.fields[len(row.fields)-1].right)
				b.v = max(b.v, row.bottom)
			}
			if rows == 2 && complete == 2 && len(seed) >= 3 {
				// A line crossing every local column between the heading and
				// first data row supplies an independent grouping cue.
				separator := false
				for _, rule := range rules {
					if rule.y > h.y && rule.y < first.y && rule.l <= b.x+1 && rule.r >= b.u-1 {
						separator = true
						break
					}
				}
				if !separator {
					continue
				}
			} else if rows < 3 || rows > 30 || complete < 3 {
				continue
			}
			b.x -= 3
			b.u += 3
			b.v += 2
			if b.x < x || b.u > u || b.y < 0 || b.v > page.v || touchesBody(b, found) {
				continue
			}
			found = append(found, b)
			if len(found) > 16 {
				return found
			}
		}
	}
	return found
}

// An outer pair of page rules may surround a single, much smaller table.
// Prefer the local body only if all intervening lines are isolated prose.
// Even one extra numeric line can carry a value, unit or footnote.
func surroundingProse(lines []tableLine, outer, inner bodyBounds, data inspectedPage) bool {
	if inner.area() > .7*outer.area() {
		return false
	}
	count := 0
	for _, line := range lines {
		if line.y < outer.y || line.y > outer.v || line.y >= inner.y && line.y <= inner.v {
			continue
		}
		local := lineBetween(line, outer.x, outer.u)
		if len(local.fields) == 0 {
			continue
		}
		if len(local.fields) != 1 {
			return false
		}
		letters := 0
		for _, g := range local.fields[0].glyphs {
			r := data.text[g.index]
			if unicode.IsDigit(r) || r == '=' || r == '%' {
				return false
			}
			if unicode.IsLetter(r) {
				letters++
			}
		}
		if letters < 12 {
			return false
		}
		count++
	}
	return count >= 2
}

func tableBodies(gs []layoutGlyph, crop Region, data inspectedPage, paired []bodyBounds, rules []tableRule) ([]bodyBounds, []bodyBounds) {
	page := bodyBounds{0, 0, crop.Right - crop.Left, crop.Top - crop.Bottom}
	lines := tableLines(gs, page)
	out := localBodies(lines, page, data, rules)
	// A single outer pair may surround both page columns. Only prefer
	// local bounds for surrounding prose or separately headed panels.
	keep := paired[:0]
	for _, p := range paired {
		split := false
		for i, l := range out {
			if l.inside(p) < .95 {
				continue
			}
			if surroundingProse(lines, p, l, data) && leadingContext(tableLines(gs, p), p, data) == 0 {
				split = true
				break
			}
			for _, r := range out[i+1:] {
				if r.inside(p) >= .95 && (l.u < r.x || r.u < l.x) && math.Min(l.v, r.v) > math.Max(l.y, r.y) {
					split = true
					break
				}
			}
			if split {
				break
			}
		}
		if !split {
			keep = append(keep, p)
		}
	}
	paired = keep
	distinct := out[:0]
	for _, b := range out {
		if !touchesBody(b, paired) && supportedAssignments(tableLines(gs, b), data) {
			distinct = append(distinct, b)
		}
	}
	out = distinct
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
		if supportedAssignments(lines[start:end], data) && !touchesBody(b, paired) && !touchesBody(b, out) {
			out = append(out, b)
			if len(out) > 16 {
				return paired, out
			}
		}
	}
	return paired, out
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

// Trim padding only when the outer glyph is separate from all inner ink.
// Proximity is ambiguous for transcription even after trimming the region.
func excludeNeighborInk(b bodyBounds, gs []layoutGlyph, crop Region, data inspectedPage) (bodyBounds, bool) {
	inTop, inBottom, outTop, outBottom := b.v, b.y, b.y, b.v
	for _, g := range gs {
		box := data.chars[data.indexes[g.index]].box
		if box.Right <= crop.Left+b.x || box.Left >= crop.Left+b.u {
			continue
		}
		t, bot := crop.Top-box.Top, crop.Top-box.Bottom
		if g.y < b.y {
			outTop = max(outTop, bot)
		} else if g.y > b.v {
			outBottom = min(outBottom, t)
		} else {
			inTop = min(inTop, t)
			inBottom = max(inBottom, bot)
		}
	}
	near := outTop > b.y || outBottom < b.v
	if outTop > b.y && outTop < inTop {
		b.y = (outTop + inTop) / 2
	}
	if outBottom < b.v && outBottom > inBottom {
		b.v = (outBottom + inBottom) / 2
	}
	return b, near
}
