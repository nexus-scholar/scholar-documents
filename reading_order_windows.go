//go:build windows

package documents

import (
	"context"
	"crypto/rand"
	"errors"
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
	Lines  []Locator
	Reason string
}

const orderWarning = "Suggested two-column reading order is unverified. Check the rendered page, especially tables and captions."

// SuggestReadingOrder looks for two horizontal left-to-right prose columns
// on one physical page. It never changes search order or joins source ranges.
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
	spans, reason := columnSpans(data, info)
	out.Reason = reason
	if err := ctx.Err(); err != nil {
		return ReadingOrder{}, err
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
			prov.Visibility = visibility
			prov.Warnings = []string{visibilityWarning, orderWarning}
			out.Lines = append(out.Lines, Locator{
				Digest: d.digest, Page: page, Region: region, Text: string(data.text[s.start:s.end]),
				CropBox: info.Bounds, Rotation: info.Rotation, EngineDigest: engineDigest, FilterRevision: filterRevision, Visibility: visibility,
				CharacterIndices: append([]int(nil), indices...), ContextBefore: string(data.text[max(0, s.start-16):s.start]), ContextAfter: string(data.text[s.end:min(len(data.text), s.end+16)]), Provenance: prov,
			})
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
	return out, nil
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
		if r == hiddenBoundary || r == unicode.ReplacementChar || !unicode.IsPrint(r) || !unicode.In(r, unicode.Latin, unicode.Greek, unicode.Common) {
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
	}
	flush()

	return orderColumns(lines, data.text, info.Bounds)
}

func orderColumns(lines []lineSpan, text []rune, bounds Region) ([]lineSpan, string) {
	width := bounds.Right - bounds.Left
	// Isolate one spanning title and a separated full-width footer or
	// page number. Keep them as locators, never as body column text.
	if len(lines) < 6 {
		return nil, "insufficient evidence for two prose columns"
	}
	sort.Slice(lines, func(i, j int) bool { return lines[i].box.Top > lines[j].box.Top })
	var head, foot, left, right []lineSpan
	first, last := lines[0], lines[len(lines)-1]
	height := bounds.Top - bounds.Bottom
	topNumber := first.box.Bottom > bounds.Top-height*.12 && pageNumber(text[first.start:first.end])
	if first.box.Bottom > lines[1].box.Top && (first.box.Right-first.box.Left >= width/2 || topNumber) {
		head, lines = lines[:1], lines[1:]
	}
	edgeFooter := last.box.Top < bounds.Bottom+height*.12 && lines[len(lines)-2].box.Bottom-last.box.Top > last.box.Top-last.box.Bottom
	if edgeFooter && (last.box.Right-last.box.Left >= width/2 || pageNumber(text[last.start:last.end])) {
		foot, lines = lines[len(lines)-1:], lines[:len(lines)-1]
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
