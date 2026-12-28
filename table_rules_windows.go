//go:build windows

package documents

import (
	"context"
	"errors"
	"math"
	"sort"
	"unicode"

	"github.com/ebitengine/purego"
)

type tableRule struct{ y, l, r float64 }
type layoutGlyph struct {
	x, y, u, h float64
	digits     int
	index      int
}
type rowBand struct {
	y float64
	g []layoutGlyph
}
type bodyBounds struct{ x, y, u, v float64 }

func (b bodyBounds) area() float64 { return (b.u - b.x) * (b.v - b.y) }
func (b bodyBounds) inside(z bodyBounds) float64 {
	return max(0., min(b.u, z.u)-max(b.x, z.x)) * max(0., min(b.v, z.v)-max(b.y, z.y)) / b.area()
}

// Vector rules are candidates only. White paths, clipping and overlays can
// make a path invisible. They never establish a cell's text.
func tableRules(ctx context.Context, p uintptr, crop Region) ([]tableRule, string) {
	var kind, count func(uintptr) int32
	var segment func(uintptr, int32) uintptr
	var matrix func(uintptr, *[6]float32) int32
	var mode func(uintptr, *int32, *int32) int32
	for n, g := range map[string]any{"FPDFPageObj_GetType": &kind, "FPDFPath_CountSegments": &count, "FPDFPath_GetPathSegment": &segment, "FPDFPageObj_GetMatrix": &matrix, "FPDFPath_GetDrawMode": &mode} {
		if _, err := dll.FindProc(n); err != nil {
			return nil, "table path functions unavailable"
		}
		purego.RegisterLibFunc(g, uintptr(dll.Handle), n)
	}
	var raw []tableRule
	n := native.pageObjectCount(p)
	if n < 0 || n > 50000 {
		return nil, "object limit"
	}
	steps := 0
	for i := int32(0); i < n; i++ {
		if i%256 == 0 && ctx.Err() != nil {
			return nil, "cancelled"
		}
		o := native.pageObject(p, i)
		if o == 0 {
			continue
		}
		k := kind(o)
		if k != 2 {
			continue
		}
		var m [6]float32
		var fill, stroke int32
		if matrix(o, &m) == 0 || mode(o, &fill, &stroke) == 0 || fill == 0 && stroke == 0 {
			continue
		}

		ct := count(o)
		if ct < 1 {
			continue
		}
		steps += int(ct)
		if steps > 100000 {
			return nil, "path limit"
		}
		var startX, startY, lastX, lastY float64
		have := false
		add := func(x, y float64) {
			if have && math.Abs(y-lastY) < 1 && math.Abs(x-lastX) >= 7 && y >= 0 && y <= crop.Top-crop.Bottom {
				l, r := max(0., min(x, lastX)), min(crop.Right-crop.Left, max(x, lastX))
				if r-l >= 7 {
					raw = append(raw, tableRule{(y + lastY) / 2, l, r})
				}
			}
		}
		for j := int32(0); j < ct; j++ {
			if j%256 == 0 && ctx.Err() != nil {
				return nil, "cancelled"
			}
			seg := segment(o, j)
			var sx, sy float32
			if seg == 0 || native.segmentPoint(seg, &sx, &sy) == 0 {
				have = false
				continue
			}
			x := float64(m[0]*sx+m[2]*sy+m[4]) - crop.Left
			y := crop.Top - float64(m[1]*sx+m[3]*sy+m[5])
			switch native.segmentType(seg) {
			case 2:
				startX, startY = x, y
				have = true
			case 0:
				add(x, y)
			default:
				have = false
			}
			lastX, lastY = x, y
			if native.segmentClosed(seg) != 0 && have {
				add(startX, startY)
				have = false
			}
			if len(raw) > 6000 {
				return nil, "segment limit"
			}
		}
	}
	sort.Slice(raw, func(i, j int) bool { return raw[i].y < raw[j].y })
	var rules []tableRule
	for i := 0; i < len(raw); {
		end := i + 1
		for end < len(raw) && raw[end].y-raw[i].y <= 1.6 {
			end++
		}
		y := raw[i].y
		chunk := raw[i:end]
		sort.Slice(chunk, func(i, j int) bool { return chunk[i].l < chunk[j].l })
		for a := 0; a < len(chunk); {
			l, r := chunk[a].l, chunk[a].r
			a++
			for a < len(chunk) && chunk[a].l <= r+3 {
				r = max(r, chunk[a].r)
				a++
			}
			if r-l > .19*(crop.Right-crop.Left) {
				rules = append(rules, tableRule{y, l, r})
			}
		}
		i = end
	}

	if len(rules) > 180 {
		return nil, "rule limit"
	}
	return rules, ""
}

func tableGlyphs(ctx context.Context, p uintptr, crop Region, data inspectedPage) ([]layoutGlyph, error) {
	// Tight ink bounds split one baseline into punctuation, capitals and
	// descenders. Prefer PDFium's typographic extent for the alignment pass.
	// Reject unrelated or degenerate metrics. No cell text is inferred.
	t := native.loadText(p)
	if t == 0 {
		return nil, errors.New("missing character metrics")
	}
	defer native.closeText(t)
	if int(native.countChars(t)) != len(data.chars) {
		return nil, errors.New("character mapping changed")
	}
	var loose func(uintptr, int32, *[4]float32) int32
	if _, err := dll.FindProc("FPDFText_GetLooseCharBox"); err != nil {
		return nil, errors.New("table character metrics unavailable")
	}
	purego.RegisterLibFunc(&loose, uintptr(dll.Handle), "FPDFText_GetLooseCharBox")
	var glyphs []layoutGlyph
	for idx, r := range data.text {
		if idx%256 == 0 && ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if r == hiddenBoundary || unicode.IsSpace(r) || r < 33 {
			continue
		}
		ch := data.chars[data.indexes[idx]]
		z := ch.box
		if z.Right > z.Left && z.Top > z.Bottom {
			var metrics [4]float32
			if loose(t, int32(data.indexes[idx]), &metrics) != 0 {
				l, t0, u, b := float64(metrics[0]), float64(metrics[1]), float64(metrics[2]), float64(metrics[3])
				if u > l && t0 > b && u-l <= (z.Right-z.Left)*4+4 && t0-b <= 4*(z.Top-z.Bottom)+12 && l < z.Right && u > z.Left && t0 > z.Bottom && b < z.Top {
					z = Region{l, b, u, t0}
				}
			}
			g := layoutGlyph{x: z.Left - crop.Left, y: crop.Top - (z.Bottom+z.Top)/2, u: z.Right - crop.Left, h: z.Top - z.Bottom, index: idx}
			if r >= '0' && r <= '9' {
				g.digits = 1
			}
			glyphs = append(glyphs, g)
		}
	}
	sort.Slice(glyphs, func(i, j int) bool { return glyphs[i].y < glyphs[j].y })
	return glyphs, nil
}

// Require two separated recurring anchors and at least two rows with
// digits. Bound the cost of comparing a page full of unrelated positions.
func hasTableAnchors(ctx context.Context, rows []rowBand, b bodyBounds, budget *int, data inspectedPage) bool {
	if len(rows) < 3 {
		return false
	}
	var groups [][]layoutGlyph
	var anchors []int
	nums := 0
	proseOnly := true
	equationRows, numericValues := 0, 0
	narrativeRows := 0
	for _, r := range rows {
		sort.Slice(r.g, func(i, j int) bool { return r.g[i].x < r.g[j].x })
		var parts []layoutGlyph
		formula := false
		var words []int
		for _, g := range r.g {
			if data.text[g.index] == '=' {
				formula = true
			}
			if len(parts) > 0 && g.x-parts[len(parts)-1].u < max(4, .55*g.h) {
				t := &parts[len(parts)-1]
				t.u = max(t.u, g.u)
				t.digits += g.digits
				words[len(words)-1] = g.index
			} else {
				parts = append(parts, g)
				words = append(words, g.index)
			}
		}
		if len(parts) < 2 {
			continue
		}
		groups = append(groups, parts)
		if formula {
			equationRows++
		}
		if len(parts) == 2 && words[1] >= parts[1].index && words[1]-parts[1].index < 96 {
			literal := string(data.text[parts[1].index : words[1]+1])
			if _, ok := measurementUnit(literal); ok {
				numericValues++
			} else if narrativeNumber(literal) {
				narrativeRows++
			}
		}
		// Repeated pairs of sentence-length fields alone are weak
		// evidence, even if the prose mentions a number on each line.
		if len(parts) != 2 {
			proseOnly = false
		}
		digit := false
		for _, g := range parts {
			digit = digit || g.digits > 0
			if g.u-g.x <= 4*g.h {
				proseOnly = false
			}
			for _, x := range []float64{g.x, g.u, (g.x + g.u) / 2} {
				anchors = append(anchors, int(math.RoundToEven(x)))
			}
		}
		if digit {
			nums++
		}
	}
	if numericValues >= 2 {
		proseOnly = false
	}
	if equationRows >= 2 && equationRows*2 >= len(groups) {
		var glyphs []layoutGlyph
		for _, row := range rows {
			glyphs = append(glyphs, row.g...)
		}
		if !assignmentMatrix(tableLines(glyphs, b), data) {
			return false
		}
	}
	if narrativeRows >= 2 && narrativeRows*2 >= len(groups) {
		return false
	}
	if proseOnly || len(groups) < 3 || float64(len(groups)) < float64(len(rows))*.48 || nums < 2 {
		return false
	}
	sort.Ints(anchors)
	last := -1
	first := math.Inf(-1)
	for _, a := range anchors {
		x := float64(a)
		if a == last || x-first < .15*(b.u-b.x) {
			continue
		}
		last = a
		hits := 0
		if ctx.Err() != nil {
			return false
		}
		for _, row := range groups {
			*budget -= len(row)
			if *budget < 0 {
				return false
			}
			for _, g := range row {
				if math.Abs(g.x-x) < 3 || math.Abs(g.u-x) < 3 || math.Abs((g.x+g.u)/2-x) < 3 {
					hits++
					break
				}
			}
		}
		if hits >= 3 && float64(hits) >= float64(len(groups))*.44 {
			if !math.IsInf(first, -1) {
				return true
			}
			first = x
		}
	}
	return false
}

// Collapse repeated separators locally before considering pairs. A dense
// grid with n rules has n*(n-1)/2 pairs but only n-1 adjacent row bands.
// Keep both ends of a run. Unrelated rules outside it remain independent.
func denseRuleBounds(rules []tableRule) []tableRule {
	var bounds []tableRule
	used := make([]bool, len(rules))
	for i, start := range rules {
		if used[i] {
			continue
		}
		group := []int{i}
		for j := i + 1; j < len(rules); j++ {
			r := rules[j]
			if r.y-rules[group[len(group)-1]].y > 38 {
				break
			}
			if !used[j] && math.Abs(r.l-start.l) <= 2 && math.Abs(r.r-start.r) <= 2 {
				group = append(group, j)
			}
		}
		bounds = append(bounds, start)
		if len(group) < 8 {
			continue
		}
		for _, j := range group[1 : len(group)-1] {
			used[j] = true
		}
	}
	return bounds
}

// A broad text line without internal column gutters is a potential
// paragraph boundary. A single line can also be a table note.
func narrativeBand(row rowBand, b bodyBounds, data inspectedPage) bool {
	if len(row.g) < 20 {
		return false
	}
	sort.Slice(row.g, func(i, j int) bool { return row.g[i].x < row.g[j].x })
	letters := 0
	right := row.g[0].u
	for _, g := range row.g {
		if g.x-right >= max(4, .65*g.h) {
			return false
		}
		right = max(right, g.u)
		if unicode.IsLetter(data.text[g.index]) {
			letters++
		}
	}
	return letters >= 20 && right-row.g[0].x > .70*(b.u-b.x)
}

func pairedBodies(ctx context.Context, rules []tableRule, glyphs []layoutGlyph, data inspectedPage) ([]bodyBounds, string) {
	edges := rules
	pairs := 0
	for i, r := range rules {
		for _, a := range rules[i+1:] {
			if a.y-r.y >= 24 && math.Abs(r.l-a.l) <= 4 && math.Abs(r.r-a.r) <= 4 {
				pairs++
			}
		}
	}
	if pairs > 360 {
		edges = denseRuleBounds(rules)
	}
	var cand []bodyBounds
	checks, budget := 0, 8_000_000
	for j, l := range edges {
		if ctx.Err() != nil {
			return nil, "cancelled"
		}
		for _, r := range edges[j+1:] {
			if r.y-l.y < 24 || math.Max(math.Abs(l.l-r.l), math.Abs(l.r-r.r)) > 4 {
				continue
			}
			checks++
			if checks > 360 {
				return nil, "pair limit"
			}
			b := bodyBounds{min(l.l, r.l), l.y, max(l.r, r.r), r.y}
			var rows []rowBand
			last := b.y
			prose := 0
			for _, g := range glyphs {
				if g.y < b.y || (g.x+g.u)/2 < b.x || (g.x+g.u)/2 > b.u {
					continue
				}
				if g.y > b.v {
					break
				}
				if len(rows) == 0 || g.y-last > 2.8 {
					// A terminal page rule can share the same width as the
					// table header. Stop at a paragraph between local sections.
					if n := len(rows); n > 0 {
						band := rows[n-1]
						if narrativeBand(band, b, data) {
							prose++
						} else {
							prose = 0
						}
						if prose >= 3 && n == prose {
							// A separator before the first headed row starts a new body.
							// Do not absorb the paragraph between stacked tables.
							for _, sep := range rules {
								if sep.y > last && sep.y < g.y && math.Abs(sep.l-b.x) <= 4 && math.Abs(sep.r-b.u) <= 4 {
									rows = nil
									break
								}
							}
							if rows == nil {
								break
							}
						}
						if prose >= 3 && n > prose {
							at := rows[n-prose].y
							rows = rows[:n-prose]
							if len(rows) > 0 {
								last = rows[len(rows)-1].y
								b.v = (last + at) / 2
							}
							break
						}
					}
					if g.y-last > 38 || (len(rows) > 0 && breakBetweenTables(rules, b, last, g.y)) {
						rows = nil
						break
					}
					last = g.y
					rows = append(rows, rowBand{y: g.y})
				}
				rows[len(rows)-1].g = append(rows[len(rows)-1].g, g)
			}
			if b.v-last <= 38 && hasTableAnchors(ctx, rows, b, &budget, data) {
				cand = append(cand, b)
			}
			if budget < 0 {
				return nil, "alignment limit"
			}
		}
	}
	sort.SliceStable(cand, func(i, j int) bool { return cand[i].area() > cand[j].area() })
	var kept []bodyBounds
	for _, b := range cand {
		skip := false
		for _, k := range kept {
			if b.inside(k) > .2 {
				skip = true
				break
			}
		}
		if !skip {
			kept = append(kept, b)
		}
	}
	return kept, ""
}

// Two matching rules in the same empty inter-line gap can bound different
// tables. Rules separated by one or more data rows do not establish a gap.
func breakBetweenTables(rules []tableRule, b bodyBounds, prev, next float64) bool {
	if next-prev < 20 {
		return false
	}
	first := math.Inf(1)
	for _, r := range rules {
		if r.y <= prev+2 || r.y >= next-2 || math.Abs(r.l-b.x) > 4 || math.Abs(r.r-b.u) > 4 {
			continue
		}
		if r.y-first >= 12 {
			return true
		}
		first = min(first, r.y)
	}
	return false
}
