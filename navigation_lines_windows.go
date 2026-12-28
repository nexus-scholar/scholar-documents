//go:build windows

package documents

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

var captionStart = regexp.MustCompile("(?i)^(?:fig[.]?|figure) +[a-z]?[0-9]+[a-z]?(?:[.:]|$| +[–—-] )")
var sectionStart = regexp.MustCompile("(?i)^(?:[0-9]+(?:[.][0-9]+)*[.]? +)?(?:Abstract|Introduction|Background|Materials and methods|Methods|Results|Results and discussion|Discussion|Conclusion[s]?|References|Acknowledg[e]?ments)$")
var numberedTitle = regexp.MustCompile("^[0-9]+(?:[.][0-9]+)*[.]? +[A-Z]")

func classifyLines(lines []NavigationLine) {
	var heights []float64
	for _, l := range lines {
		if len(l.Source.CharacterIndices) >= 12 {
			r := l.Source.Region
			heights = append(heights, r.Top-r.Bottom)
		}
	}
	sort.Float64s(heights)
	for i, l := range lines {
		s := l.Source.Text
		b := l.Source.Region
		if captionStart.MatchString(s) {
			lines[i].Kind = "caption"
			continue
		}
		if len(l.Source.CharacterIndices) > 88 || len(strings.Fields(s)) > 10 || strings.ContainsAny(s, "=;?!") || strings.HasSuffix(s, ".") {
			continue
		}
		large := len(heights) >= 3 && b.Top-b.Bottom >= 1.18*heights[len(heights)/2]
		if sectionStart.MatchString(s) || large && (numberedTitle.MatchString(s) || s == strings.ToUpper(s) && proseLetters(s) >= 5) {
			lines[i].Kind = "section"
		}
	}
}

func proseLetters(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsLetter(r) {
			n++
		}
	}
	return n
}

// Never assemble a line from disjoint source offsets. A physical reset,
// a wide gutter or a hidden boundary ends the current span even when
// PDFium placed both columns in one extracted line.
func (out *PageNavigation) readLines(ctx context.Context, p uintptr, h int, data inspectedPage, prov LocatorProvenance) error {
	start, end := -1, 0
	var prev Region
	var skipped int
	outside := false
	flush := func() {
		if start < 0 {
			return
		}
		i, j := start, end
		start = -1
		if j-i > 10000 {
			skipped++
			return
		}
		indexes := data.indexes[i:j]
		box, vis, e := selectionGeometry(data, indexes)
		if e != nil || !navigationBox(p, h, box, out.Info.Bounds) {
			skipped++
			return
		}
		before, after := data.selectionContext(i, j)
		prov.Visibility = vis
		loc := Locator{
			Digest: out.Digest, Page: out.Page, Text: string(data.text[i:j]), Region: box,
			CropBox: out.Info.Bounds, Rotation: out.Info.Rotation, EngineDigest: out.EngineDigest,
			FilterRevision: out.FilterRevision, Visibility: vis, ContextBefore: before, ContextAfter: after,
			CharacterIndices: append([]int(nil), indexes...), Provenance: prov,
		}
		out.Lines = append(out.Lines, NavigationLine{Kind: "text", Source: loc})
	}
	for i, r := range data.text {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if len(out.Lines) >= 2048 {
			return fmt.Errorf("%w: navigation fragment limit", ErrResourceLimit)
		}
		if r == '\r' || r == '\n' || r == hiddenBoundary {
			flush()
			continue
		}
		if unicode.IsSpace(r) {
			continue
		}
		b := data.chars[data.indexes[i]].box
		if !validVisualRegion(b, out.Info.Bounds) {
			flush()
			if detachedMarginBox(b, out.Info.Bounds) {
				outside = true
				continue
			}
			skipped++
			continue
		}
		if start >= 0 {
			gap := b.Left - prev.Right
			dy := math.Max(b.Bottom-prev.Top, prev.Bottom-b.Top)
			if gap > math.Max(0.014*float64(out.Info.WidthPageUnits), 1.6*math.Max(prev.Top-prev.Bottom, b.Top-b.Bottom)) ||
				b.Left < prev.Left-2 || dy > math.Max(2, .5*math.Max(prev.Top-prev.Bottom, b.Top-b.Bottom)) {
				flush()
			}
		}
		if start < 0 {
			start = i
		}
		end = i + 1
		prev = b
		if r == '\x02' {
			flush()
		}
	}
	flush()
	if outside {
		out.Warnings = append(out.Warnings, "Out-of-crop margin fragments excluded from navigation. Review the source.")
	}
	if skipped > 0 {
		out.Warnings = append(out.Warnings, "Some text lacks usable source or highlight geometry and is excluded.")
		out.OrderReason = "unavailable text geometry"
	}
	if data.omitted > 0 {
		out.Warnings = append(out.Warnings, "The visibility filter omitted text. Inspect the original page.")
	}
	classifyLines(out.Lines)
	return nil
}

// The existing order window excludes both page margins. An entirely
// disjoint box there cannot support a locator or a column. A partially
// cropped or degenerate box still blocks the order suggestion.
func detachedMarginBox(b, crop Region) bool {
	margin := (crop.Top - crop.Bottom) * marginFraction
	return b.Left < b.Right && b.Bottom < b.Top &&
		(b.Top < crop.Bottom+margin || b.Bottom > crop.Top-margin) &&
		(b.Right <= crop.Left || b.Left >= crop.Right || b.Bottom >= crop.Top || b.Top <= crop.Bottom)
}
