//go:build windows

package documents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// hiddenObjects follows the DOC-01.3 approach: compare candidate groups,
// subdivide differing groups, then verify all removals together at two scales.
func hiddenObjects(ctx context.Context, p uintptr, candidates []uintptr) (map[uintptr]bool, error) {
	hidden := map[uintptr]bool{}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(candidates) == 0 {
		return hidden, nil
	}
	ref, err := bitmap(p, 800, 800)
	if err != nil {
		return nil, err
	}
	set := func(group []uintptr, on uintptr) error {
		for i, obj := range group {
			if native.setActive(obj, int32(on)) == 0 {
				if on == 0 {
					for _, prev := range group[:i] {
						native.setActive(prev, 1)
					}
				}
				return errors.New("visibility check unsupported")
			}
		}
		return nil
	}
	var probe func([]uintptr) error
	probe = func(group []uintptr) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(group) == 0 {
			return nil
		}
		if err := set(group, 0); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			if restore := set(group, 1); restore != nil {
				return restore
			}
			return err
		}
		after, err := bitmap(p, 800, 800)
		restore := set(group, 1)
		if err == nil && restore == nil {
			if cancelled := ctx.Err(); cancelled != nil {
				return cancelled
			}
		}
		if err != nil {
			return err
		}
		if restore != nil {
			return restore
		}
		if bytes.Equal(ref, after) {
			for _, obj := range group {
				hidden[obj] = true
			}
			return nil
		}
		if len(group) > 1 {
			if err = probe(group[:len(group)/2]); err != nil {
				return err
			}
			return probe(group[len(group)/2:])
		}
		return nil
	}
	if err = probe(candidates); err != nil {
		return nil, err
	}
	var group []uintptr
	for _, obj := range candidates {
		if hidden[obj] {
			group = append(group, obj)
		}
	}
	for _, size := range []int{800, 1600} {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		before, e := bitmap(p, size, size)
		if e != nil {
			return nil, e
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if e = set(group, 0); e != nil {
			return nil, e
		}
		if err := ctx.Err(); err != nil {
			if restore := set(group, 1); restore != nil {
				return nil, restore
			}
			return nil, err
		}
		after, e := bitmap(p, size, size)
		restore := set(group, 1)
		if e == nil && restore == nil {
			if cancelled := ctx.Err(); cancelled != nil {
				return nil, cancelled
			}
		}
		if e != nil {
			return nil, e
		}
		if restore != nil {
			return nil, restore
		}
		if !bytes.Equal(before, after) {
			return nil, fmt.Errorf("uncertain overlapping text at %d-pixel visibility check", size)
		}
	}
	return hidden, nil
}

type inspectedPage struct {
	chars      []character
	objects    map[uintptr]bool
	text       []rune
	indexes    []int
	raw        string
	omitted    int
	unresolved []omission
}

// Several raw ranges can share one U+FFFC in the filtered text.
type omission struct {
	start, end int // half-open raw character range
	boundary   int // filtered index
}

const clipOmission = "rectangular clip may have omitted visible text"

func (p inspectedPage) issues(page int, digest [32]byte) []PageIssue {
	if len(p.unresolved) == 0 {
		return nil
	}
	issues := make([]PageIssue, len(p.unresolved))
	for i, span := range p.unresolved {
		issues[i] = PageIssue{
			Digest: digest, EngineDigest: engineDigest, FilterRevision: filterRevision,
			Page: page, Start: span.start, End: span.end, Reason: clipOmission,
		}
	}
	return issues
}

// selectionContext uses filtered indices and never crosses an unresolved
// boundary. Keep the full v6 context on either side when no issue intervenes.
func (p inspectedPage) selectionContext(start, end int) (before, after string) {
	left, right := max(0, start-16), min(len(p.text), end+16)
	next := sort.Search(len(p.unresolved), func(i int) bool { return p.unresolved[i].boundary >= start })
	if next > 0 {
		left = max(left, p.unresolved[next-1].boundary+1)
	}
	if next < len(p.unresolved) {
		right = min(right, p.unresolved[next].boundary)
	}
	return string(p.text[left:start]), string(p.text[end:right])
}

// rectangularClip accepts only a single, closed axis-aligned rectangle. Any
// malformed, curved, compound or unavailable path stays unresolved. PDFium's
// path points for top-level page objects use page coordinates in the tested
// native build; nested form objects are deliberately excluded by the caller.
func rectangularClip(obj uintptr) (Region, bool) {
	clip := native.clipPath(obj)
	if clip == 0 || native.clipPaths(clip) != 1 || native.clipSegments(clip, 0) != 5 {
		return Region{}, false
	}
	type point struct{ x, y float64 }
	var points [5]point
	for i := 0; i < 5; i++ {
		seg := native.clipSegment(clip, 0, int32(i))
		if seg == 0 {
			return Region{}, false
		}
		kind := native.segmentType(seg)
		if (i == 0 && kind != 2) || (i > 0 && kind != 0) || (i < 4 && native.segmentClosed(seg) != 0) || (i == 4 && native.segmentClosed(seg) == 0) {
			return Region{}, false
		}
		var x, y float32
		if native.segmentPoint(seg, &x, &y) == 0 || math.IsNaN(float64(x)) || math.IsNaN(float64(y)) || math.IsInf(float64(x), 0) || math.IsInf(float64(y), 0) {
			return Region{}, false
		}
		points[i] = point{float64(x), float64(y)}
	}
	if points[0] != points[4] {
		return Region{}, false
	}
	r := Region{points[0].x, points[0].y, points[0].x, points[0].y}
	for i := 0; i < 4; i++ {
		a, b := points[i], points[i+1]
		if (a.x == b.x) == (a.y == b.y) {
			return Region{}, false
		}
		r.Left = min(r.Left, a.x)
		r.Right = max(r.Right, a.x)
		r.Bottom = min(r.Bottom, a.y)
		r.Top = max(r.Top, a.y)
	}
	if r.Right <= r.Left || r.Top <= r.Bottom {
		return Region{}, false
	}
	for i := 0; i < 4; i++ {
		p := points[i]
		if (p.x != r.Left && p.x != r.Right) || (p.y != r.Bottom && p.y != r.Top) {
			return Region{}, false
		}
	}
	return r, true
}

// inspectPage rechecks the current text layer and object visibility. It never
// searches for a passage; callers can address its filtered characters by index.
func inspectPage(ctx context.Context, p uintptr, crop Region) (inspectedPage, error) {
	var out inspectedPage
	if err := ctx.Err(); err != nil {
		return out, err
	}
	t := native.loadText(p)
	if t == 0 {
		return out, errors.New("page text unavailable")
	}
	defer native.closeText(t)
	n := int(native.countChars(t))
	if n < 0 || n > 1000000 {
		return out, errors.New("page text exceeds limit")
	}
	out.chars = make([]character, 0, n)
	out.objects = map[uintptr]bool{}
	topLevel := map[uintptr]bool{}
	objectCount := native.pageObjectCount(p)
	if objectCount >= 0 && objectCount <= 1000000 {
		for i := int32(0); i < objectCount; i++ {
			obj := native.pageObject(p, i)
			if obj != 0 {
				topLevel[obj] = true
			}
		}
	}
	clips := map[uintptr]Region{}
	for i := 0; i < n; i++ {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return out, err
			}
		}
		c := character{r: rune(native.getUnicode(t, int32(i))), object: native.textObject(t, int32(i))}
		c.uncertain = c.r > 32 && (c.object == 0 || !topLevel[c.object])
		boxOK := native.charBox(t, int32(i), &c.box.Left, &c.box.Right, &c.box.Bottom, &c.box.Top)
		if boxOK == 0 && c.object != 0 && c.r > 32 {
			return out, errors.New("character geometry unavailable")
		}
		out.chars = append(out.chars, c)
		if c.object != 0 {
			if _, ok := out.objects[c.object]; !ok {
				clip := native.clipPath(c.object)
				mode := native.renderMode(c.object)
				out.objects[c.object] = mode == 3 || mode == 7 || (clip != 0 && native.clipPaths(clip) > 0)
				// PDFium's character box does not include stroke width. Applying
				// box-based clipping to stroked text can discard visible paint.
				if topLevel[c.object] && mode == 0 {
					if rect, ok := rectangularClip(c.object); ok {
						clips[c.object] = rect
					}
				}
			}
			if c.r > 32 && c.box.Right > c.box.Left && c.box.Top > c.box.Bottom && (c.box.Left >= crop.Right || c.box.Right <= crop.Left || c.box.Bottom >= crop.Top || c.box.Top <= crop.Bottom) {
				out.objects[c.object] = true
			}
		}
	}
	var candidates []uintptr
	seen := map[uintptr]bool{}
	for _, c := range out.chars {
		if c.object != 0 && out.objects[c.object] && !seen[c.object] {
			candidates = append(candidates, c.object)
			seen[c.object] = true
		}
	}
	if len(candidates) > 500 {
		return out, fmt.Errorf("page exceeds visibility-check object limit: %d candidates, limit 500", len(candidates))
	}
	hidden, err := hiddenObjects(ctx, p, candidates)
	if err != nil {
		return out, err
	}
	var raw strings.Builder
	boundary := false
	for i, c := range out.chars {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return out, err
			}
		}
		raw.WriteRune(c.r)
		outside := false
		if clip, ok := clips[c.object]; ok && c.r > 32 && c.box.Right > c.box.Left && c.box.Top > c.box.Bottom {
			const margin = 0.5
			outside = c.box.Right < clip.Left-margin || c.box.Left > clip.Right+margin || c.box.Top < clip.Bottom-margin || c.box.Bottom > clip.Top+margin
		}
		if hidden[c.object] || outside {
			out.omitted++
			if !boundary {
				out.text = append(out.text, hiddenBoundary)
				out.indexes = append(out.indexes, i)
				boundary = true
			}
			// The object-level raster check did not account for this
			// omission. A character box alone cannot bound font paint.
			if outside && !hidden[c.object] {
				n := len(out.unresolved)
				if n > 0 && out.unresolved[n-1].end == i && out.chars[i-1].object == c.object {
					out.unresolved[n-1].end++
				} else {
					out.unresolved = append(out.unresolved, omission{i, i + 1, len(out.text) - 1})
				}
			}
			continue
		}
		boundary = false
		out.text = append(out.text, c.r)
		out.indexes = append(out.indexes, i)
	}
	out.raw = raw.String()
	return out, nil
}

func selectionGeometry(page inspectedPage, indexes []int) (Region, string, error) {
	var r Region
	first := true
	visibility := "not-verified"
	for _, k := range indexes {
		if k < 0 || k >= len(page.chars) {
			return Region{}, "", errors.New("invalid character index")
		}
		c := page.chars[k]
		if c.uncertain || page.objects[c.object] {
			visibility = "uncertain"
		}
		b := c.box
		if b.Right <= b.Left || b.Top <= b.Bottom {
			continue
		}
		if first {
			r = b
			first = false
		} else {
			r.Left = min(r.Left, b.Left)
			r.Bottom = min(r.Bottom, b.Bottom)
			r.Right = max(r.Right, b.Right)
			r.Top = max(r.Top, b.Top)
		}
	}
	if first {
		return Region{}, "", errors.New("selection geometry unavailable")
	}
	return r, visibility, nil
}
