//go:build windows

package documents

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"unicode"
)

// ReadingOrder keeps PDFium's original extraction in Page. Lines is an
// unverified geometric suggestion. Each line is an independent, exact source
// range, excluding line separators and outer whitespace. When no suggestion
// is available Lines is empty and Reason explains the abstention.
type ReadingOrder struct {
	Page   PageText
	Issues []PageIssue
	Lines  []Locator
	Reason string
}

const (
	wrapWarning  = "PDFium returned U+0002 at a physical line wrap. Check the original glyph on the page."
	orderWarning = "Suggested two-column reading order is unverified. Check the rendered page, especially tables and captions."
)

// SuggestReadingOrder looks for two horizontal left-to-right prose columns
// on one physical page. It never changes search order or joins source ranges.
// ErrPartial returns a processed Page with unresolved Issues and no Lines.
func (d *Document) SuggestReadingOrder(ctx context.Context, page int) (ReadingOrder, error) {
	if ctx == nil {
		return ReadingOrder{}, errors.New("nil context")
	}
	if err := acquireSearchLock(ctx); err != nil {
		return ReadingOrder{}, err
	}
	defer lock.Unlock()
	p, err := d.page(page)
	if err != nil {
		return ReadingOrder{}, err
	}
	defer native.closePage(p)
	info, err := d.pageInfoFromPage(p, page)
	if err != nil {
		return ReadingOrder{}, err
	}
	data, err := inspectPage(ctx, p, info.Bounds)
	if err != nil {
		return ReadingOrder{}, err
	}
	out := ReadingOrder{Page: PageText{Page: page, Info: info, Raw: data.raw, Visible: string(data.text)}}
	out.Issues = data.issues(page, d.digest)
	var spans []lineSpan
	if len(out.Issues) > 0 {
		out.Reason = clipOmission
	} else {
		spans, out.Reason = columnSpans(data, info)
	}
	if err := ctx.Err(); err != nil {
		return ReadingOrder{}, err
	}
	height, sizeErr := renderHeight(pageSize{info.WidthPageUnits, info.HeightPageUnits}, defaultHighlightWidth)
	if len(spans) > 0 && sizeErr != nil {
		out.Reason = sizeErr.Error()
		spans = nil
	}
	if len(spans) > 0 {
		id, err := newRunID(rand.Reader)
		if err != nil {
			return ReadingOrder{}, err
		}
		prov := LocatorProvenance{
			RequestedFirst: page, RequestedLast: page, DocumentPages: int(native.pageCount(d.handle)), RunID: id, Coverage: "complete",
			Engine: "PDFium", EngineVersion: knownEngineVersion(engineDigest), EngineDigest: engineDigest, Profile: extractionProfile, FilterRevision: filterRevision,
			TextLayer: "filtered", Model: "none", TextTransform: "exact Unicode; no normalization", GeometryTransform: "PDFium page units; bottom-left origin; effective bounds and rotation recorded", Authenticity: "unverified",
		}
		for _, s := range spans {
			if err := ctx.Err(); err != nil {
				return ReadingOrder{}, err
			}
			indices := data.indexes[s.start:s.end]
			region, visibility, err := selectionGeometry(data, indices)
			if err != nil {
				return ReadingOrder{}, err
			}
			if _, err := highlightPixels(p, region, defaultHighlightWidth, height); err != nil {
				out.Lines = nil
				out.Reason = "line highlight unavailable at default reopen resolution"
				break
			}
			before, after := data.selectionContext(s.start, s.end)
			prov.Visibility = visibility
			prov.Warnings = []string{visibilityWarning, orderWarning}
			if data.text[s.end-1] == '\x02' {
				prov.Warnings = append(prov.Warnings, wrapWarning)
			}
			out.Lines = append(out.Lines, Locator{
				Digest: d.digest, Page: page, Region: region, Text: string(data.text[s.start:s.end]),
				CropBox: info.Bounds, Rotation: info.Rotation, EngineDigest: engineDigest, FilterRevision: filterRevision, Visibility: visibility,
				CharacterIndices: append([]int(nil), indices...), ContextBefore: before, ContextAfter: after, Provenance: prov,
			})
		}
	}
	if err := ctx.Err(); err != nil {
		return ReadingOrder{}, err
	}
	// Only render pages that otherwise qualify. A ruled prose table can
	// have exactly the same text positions as two genuine columns.
	if len(out.Lines) > 0 {
		pixels, renderErr := bitmap(p, defaultHighlightWidth, height)
		if err := ctx.Err(); err != nil {
			return ReadingOrder{}, err
		}
		if renderErr != nil {
			return ReadingOrder{}, renderErr
		}
		if hasCrossColumnRules(pixels, defaultHighlightWidth) {
			out.Lines = nil
			out.Reason = "horizontal rules across columns may indicate a table"
		}
	}
	if err := ctx.Err(); err != nil {
		return ReadingOrder{}, err
	}
	err = d.checkSource()
	if cancelled := ctx.Err(); cancelled != nil {
		return ReadingOrder{}, cancelled
	}
	if err != nil {
		return ReadingOrder{}, err
	}
	if len(out.Issues) > 0 {
		return out, fmt.Errorf("%w: page %d: %s", ErrPartial, page, out.Reason)
	}
	return out, nil
}

// Two distinct bands of continuous ink across the middle
// third are enough to abstain. Ignore near-white pixels. Broken or faint
// lines and borderless tables can escape this conservative check.
func hasCrossColumnRules(pixels []byte, width int) bool {
	bands := 0
	inBand := false
	for len(pixels) > 0 {
		row := pixels[:4*width]
		pixels = pixels[len(row):]
		solid := true
		for x := width / 3; x < 2*width/3; x++ {
			i := 4 * x
			if min(row[i], row[i+1], row[i+2]) >= 248 {
				solid = false
				break
			}
		}
		if solid && !inBand {
			bands++
			if bands == 2 {
				return true
			}
		}
		inBand = solid
	}
	return false
}

type lineSpan struct {
	start, end int // half-open in filtered page runes, never in reordered text
	box        Region
}

// Split on PDFium line breaks and large horizontal gaps. Keep each fragment
// contiguous in the source even when PDFium alternates columns on every row.
func columnSpans(data inspectedPage, info PageInfo) ([]lineSpan, string) {
	if info.Rotation != 0 {
		return nil, "rotated page"
	}
	if len(data.text) == 0 {
		return nil, "no extracted text"
	}
	if data.omitted != 0 {
		return nil, "filtered text contains omissions"
	}
	width := info.Bounds.Right - info.Bounds.Left
	var lines []lineSpan
	var line lineSpan
	var previous Region
	flush := func() {
		if line.end > line.start {
			lines = append(lines, line)
			line = lineSpan{}
		}
	}
	for i, r := range data.text {
		if r == '\n' || r == '\r' {
			flush()
			continue
		}
		if unicode.Is(unicode.Zs, r) {
			continue
		}
		// Do not infer direction from geometry alone. Restrict the initial
		// suggestion to Latin text with Greek letters and common symbols.
		if r != '\x02' && (r == hiddenBoundary || r == unicode.ReplacementChar || !unicode.IsPrint(r) || !unicode.In(r, unicode.Latin, unicode.Greek, unicode.Common)) {
			return nil, "unsupported script or text direction"
		}
		box := data.chars[data.indexes[i]].box
		if !validVisualRegion(box, info.Bounds) {
			return nil, "unusable character geometry"
		}
		if line.end != 0 {
			b := line.box
			gap := box.Left - b.Right
			if gap > max(width*0.012, 1.5*(b.Top-b.Bottom)) {
				flush()
			} else {
				// Ink can overhang the following narrower glyph. Compare
				// centers, not right edges. A high quote or superscript
				// can sit just above the ink of its neighbour.
				dy := max(box.Bottom-b.Top, b.Bottom-box.Top)
				// Multiple adjacent Unicode indices can share one glyph.
				// Keep them intact only within a single source object.
				index := data.indexes[i]
				shared := box == previous && i == line.end && index == data.indexes[i-1]+1 && data.chars[index].object != 0 && data.chars[index].object == data.chars[index-1].object
				if !shared && (box.Left+box.Right <= previous.Left+previous.Right || dy > 0.5*max(b.Top-b.Bottom, box.Top-box.Bottom)) {
					return nil, "overlapping or non-horizontal text"
				}
			}
		}
		// PDFium can emit a mapped U+0002 instead of a hyphen and
		// newline. Require an independent physical line reset. Keep
		// the original character and index, never infer a replacement.
		if r == '\x02' {
			if line.end == 0 || i+1 == len(data.text) || data.chars[data.indexes[i]].object == 0 {
				return nil, "ambiguous line wrap"
			}
			next := data.chars[data.indexes[i+1]].box
			if !validVisualRegion(next, info.Bounds) || next.Left >= box.Left || next.Top >= min(line.box.Bottom, box.Bottom) {
				return nil, "ambiguous line wrap"
			}
		}
		previous = box
		if line.end == 0 {
			// Bound both sorting and the size of the proposed locator set.
			if len(lines) >= 2048 {
				return nil, "too many line fragments"
			}
			line = lineSpan{start: i, box: box}
		}
		line.end = i + 1
		if line.end-line.start > 10000 {
			return nil, "line exceeds locator limit"
		}
		line.box.Bottom = min(line.box.Bottom, box.Bottom)
		line.box.Top = max(line.box.Top, box.Top)
		line.box.Left = min(line.box.Left, box.Left)
		line.box.Right = max(line.box.Right, box.Right)
		if r == '\x02' {
			flush()
		}
	}
	flush()

	return orderColumns(lines, data.text, info.Bounds)
}

func orderColumns(lines []lineSpan, text []rune, bounds Region) ([]lineSpan, string) {
	width := bounds.Right - bounds.Left
	// Three body lines per column are the minimum for the spacing check.
	if len(lines) < 6 {
		return nil, "insufficient evidence for two prose columns"
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i].box.Top > lines[j].box.Top })
	var left, right []lineSpan
	height := bounds.Top - bounds.Bottom
	top, bottom := bounds.Top-height*.12, bounds.Bottom+height*.12

	// Isolate at most one row above and below the column bodies.
	var head, foot []lineSpan
	first := lines[0]
	wideTitle := first.box.Right-first.box.Left >= width/2
	topLabel := first.box.Bottom > top && (pageNumber(text[first.start:first.end]) || detached(lines[:1], lines[1], true))
	if row := splitMargin(lines[:2], bounds); row != nil && min(row[0].box.Bottom, row[1].box.Bottom) > top && detached(row, lines[2], true) {
		head, lines = row, lines[2:]
	} else if first.box.Bottom > lines[1].box.Top && (wideTitle || topLabel) {
		head, lines = lines[:1], lines[1:]
	}
	n := len(lines)
	last := lines[n-1]
	separated := lines[n-2].box.Bottom-last.box.Top > last.box.Top-last.box.Bottom
	footer := last.box.Right-last.box.Left >= width/2 || pageNumber(text[last.start:last.end])
	if row := splitMargin(lines[n-2:], bounds); row != nil && max(row[0].box.Top, row[1].box.Top) < bottom && detached(row, lines[n-3], false) {
		foot, lines = row, lines[:n-2]
	} else if last.box.Top < bottom && separated && footer {
		foot, lines = lines[n-1:], lines[:n-1]
	}
	// Let the gutter shift slightly on facing pages. The common gutter
	// must separate *every* body line, including the shortest fragments.
	mid := bounds.Left + width/2
	for _, s := range lines {
		if s.box.Left < mid-width*.08 {
			left = append(left, s)
		} else {
			right = append(right, s)
		}
	}
	if !proseColumn(left, text, width) || !proseColumn(right, text, width) {
		return nil, "insufficient evidence for two prose columns"
	}
	leftEdge, rightEdge := bounds.Left, bounds.Right
	for _, s := range left {
		leftEdge = max(leftEdge, s.box.Right)
	}
	for _, s := range right {
		rightEdge = min(rightEdge, s.box.Left)
	}
	gutter := rightEdge - leftEdge
	row := max(left[0].box.Top-left[1].box.Top, right[0].box.Top-right[1].box.Top)
	centered := math.Abs((leftEdge+rightEdge)/2-mid) <= width*0.11
	aligned := math.Abs(left[0].box.Top-right[0].box.Top) <= row
	if gutter < width*0.02 || gutter > width*0.25 || !centered || !aligned {
		return nil, "inconsistent gutter or column alignment"
	}
	ordered := make([]lineSpan, 0, len(head)+len(left)+len(right)+len(foot))
	ordered = append(ordered, head...)
	ordered = append(ordered, left...)
	ordered = append(ordered, right...)
	return append(ordered, foot...), ""
}

// Two margin fragments must overlap vertically, start on opposite sides
// of the page and have a horizontal gap. Return them left to right.
func splitMargin(pair []lineSpan, bounds Region) []lineSpan {
	a, b := pair[0], pair[1]
	if a.box.Left > b.box.Left {
		a, b = b, a
	}
	mid := (bounds.Left + bounds.Right) / 2
	if a.box.Left >= mid || b.box.Left <= mid || a.box.Right >= b.box.Left || min(a.box.Top, b.box.Top) <= max(a.box.Bottom, b.box.Bottom) {
		return nil
	}
	return []lineSpan{a, b}
}

func detached(row []lineSpan, neighbor lineSpan, above bool) bool {
	b := neighbor.box
	for _, line := range row {
		gap := b.Bottom - line.box.Top
		if above {
			gap = line.box.Bottom - b.Top
		}
		if gap <= 1.5*(b.Top-b.Bottom) {
			return false
		}
	}
	return true
}

func pageNumber(text []rune) bool {
	if len(text) > 5 {
		return false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return false
		}
	}
	return len(text) > 0
}

// Sparse labels and aligned numeric rows can look like columns. Require
// repeated wide, multi-word lines and consistent vertical separation.
func proseColumn(lines []lineSpan, text []rune, width float64) bool {
	// Three lines per side give two spacing observations. At least two
	// thirds of the lines must look like prose. These are conservative
	// abstention rules, not a table classifier.
	if len(lines) < 3 {
		return false
	}

	prose := 0
	margin := lines[0].box.Left
	for i, s := range lines {
		if math.Abs(s.box.Left-margin) > width*0.06 {
			return false
		}
		if i > 0 {
			prev := lines[i-1].box
			gap := prev.Bottom - s.box.Top
			if gap < 0 || gap > 4*max(prev.Top-prev.Bottom, s.box.Top-s.box.Bottom) {
				return false
			}
		}
		words := 0
		line := string(text[s.start:s.end])
		for _, word := range strings.Fields(line) {
			letters := 0
			for _, r := range word {
				if unicode.IsLetter(r) {
					letters++
				}
			}
			if letters >= 2 {
				words++
			}
		}
		if words == 0 || (words == 1 && strings.IndexFunc(line, unicode.IsDigit) >= 0) {
			return false
		}
		if words >= 3 && s.box.Right-s.box.Left >= width*0.18 {
			prose++
		}
	}
	return prose*3 >= len(lines)*2
}
