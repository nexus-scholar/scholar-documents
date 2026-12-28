//go:build windows

package documents

import (
	"math"
	"sort"
	"strings"
	"unicode"
)

const (
	marginFraction = .055
	outerBand      = .15
)

// Keep mixed-direction fragments out of both columns. Only ignore them
// as evidence against the order if detached in a running margin.
func unsupportedDirection(r rune) bool {
	return unicode.Is(unicode.Bidi_Control, r) || unicode.IsLetter(r) && !unicode.In(r, unicode.Latin, unicode.Greek)
}

// A detached final note is not evidence for a continuing prose column.
// Only set aside an isolated line below both lanes and keep it in Lines.
func (out *PageNavigation) separateFooter(lanes *[2][]int) {
	var lowest, previous int
	for _, lane := range lanes {
		for _, id := range lane {
			y := out.Lines[id-1].Source.Region.Bottom
			if lowest == 0 || y < out.Lines[lowest-1].Source.Region.Bottom {
				previous, lowest = lowest, id
			} else if previous == 0 || y < out.Lines[previous-1].Source.Region.Bottom {
				previous = id
			}
		}
	}
	if previous == 0 {
		return
	}
	a, b := out.Lines[previous-1].Source.Region, out.Lines[lowest-1].Source.Region
	crop := out.Info.Bounds
	if b.Top > crop.Bottom+outerBand*(crop.Top-crop.Bottom) || a.Bottom-b.Top <= 3*max(a.Top-a.Bottom, b.Top-b.Bottom) {
		return
	}
	for k, lane := range lanes {
		for i, id := range lane {
			if id == lowest {
				lanes[k] = append(lane[:i], lane[i+1:]...)
				return
			}
		}
	}
}

// Require repeated prose anchors on both sides of an empty central
// gutter. Only order supported lines. Never flatten the page into text.
func (out *PageNavigation) columns() ([]int, int, string) {
	bounds := out.Info.Bounds
	width, height := bounds.Right-bounds.Left, bounds.Top-bounds.Bottom
	mid := (bounds.Left + bounds.Right) / 2
	var lanes [2][]int
	var crossing, unsupported []Region
	for i, line := range out.Lines {
		s, b := line.Source.Text, line.Source.Region
		if strings.IndexFunc(s, unsupportedDirection) >= 0 {
			unsupported = append(unsupported, b)
			continue
		}
		if b.Top > bounds.Top-marginFraction*height || b.Bottom < bounds.Bottom+marginFraction*height {
			continue
		}
		if b.Left < mid && b.Right > mid {
			crossing = append(crossing, b)
			continue
		}
		if line.Kind != "text" || b.Right-b.Left < .16*width || len(strings.Fields(s)) < 4 || proseLetters(s) < 15 || proseLetters(s)*2 < len(line.Source.CharacterIndices) || strings.Contains(s, "=") {
			continue
		}
		col := 0
		if b.Left >= mid {
			col = 1
		}
		lanes[col] = append(lanes[col], i+1)
	}
	out.separateFooter(&lanes)
	if len(lanes[0]) < 3 || len(lanes[1]) < 3 {
		return nil, 0, "insufficient aligned prose in two columns"
	}
	box := func(id int) Region { return out.Lines[id-1].Source.Region }
	top, bottom := bounds.Bottom, bounds.Top
	var starts, ends [2]float64
	leftEdge, rightEdge := bounds.Left, bounds.Right
	for k, lane := range lanes {
		sort.SliceStable(lane, func(i, j int) bool { return box(lane[i]).Top > box(lane[j]).Top })
		starts[k], ends[k] = box(lane[0]).Top, box(lane[len(lane)-1]).Bottom
		top = max(top, starts[k])
		bottom = min(bottom, ends[k])
		var anchors []float64
		for i, n := range lane {
			b := box(n)
			anchors = append(anchors, b.Left)
			if k == 0 {
				leftEdge = max(leftEdge, b.Right)
			} else {
				rightEdge = min(rightEdge, b.Left)
			}
			if i > 0 {
				prev := box(lane[i-1])
				if b.Top > prev.Bottom+.35*(prev.Top-prev.Bottom) {
					return nil, 0, "overlapping prose lines"
				}
			}
		}
		sort.Float64s(anchors)
		near := 0
		for _, x := range anchors {
			if math.Abs(x-anchors[len(anchors)/2]) <= width*.035 {
				near++
			}
		}
		if near*4 < len(lane)*3 {
			return nil, 0, "inconsistent column alignment"
		}
	}
	if rightEdge-leftEdge < .012*width || min(starts[0], starts[1])-max(ends[0], ends[1]) < .08*height {
		return nil, 0, "unclear gutter or vertical overlap"
	}
	for _, b := range unsupported {
		pad := 1.5 * (b.Top - b.Bottom)
		if (b.Bottom > bounds.Top-outerBand*height && b.Bottom > top+pad) || (b.Top < bounds.Bottom+outerBand*height && b.Top < bottom-pad) {
			continue
		}
		return nil, 0, "unsupported script or reading direction"
	}
	for _, b := range crossing {
		if b.Bottom < top && b.Top > bottom {
			return nil, 0, "text crosses the proposed column gutter"
		}
	}
	for _, fig := range out.Figures {
		b := fig.Source.Region
		if b.Left < mid && b.Right > mid && b.Bottom < top && b.Top > bottom {
			return nil, 0, "image crosses the proposed column gutter"
		}
	}
	return append(lanes[0], lanes[1]...), len(lanes[0]), ""
}

// A ruled grid of sentences can mimic prose. Abstain on repeated
// horizontal ink bands crossing the middle third of the page.
func (out *PageNavigation) crossingRules(pixels []byte, width int, order []int) bool {
	// Ignore a detached graphic on one side, or separated rules confined
	// to the two outer margins. Keep a veto near or through the prose.
	crop := out.Info.Bounds
	top, bottom := crop.Bottom, crop.Top
	for _, id := range order {
		b := out.Lines[id-1].Source.Region
		pad := 1.5 * (b.Top - b.Bottom)
		top = max(top, b.Top+pad)
		bottom = min(bottom, b.Bottom-pad)
	}
	height := len(pixels) / (4 * width)
	prev, bands := false, 0
	above, below, outer := true, true, true
	margin := outerBand * (crop.Top - crop.Bottom)
	for offset := 0; offset < len(pixels); offset += 4 * width {
		ink := true
		for x := width / 3; x < width*2/3; x++ {
			p := offset + 4*x
			if min(pixels[p], pixels[p+1], pixels[p+2]) >= 248 {
				ink = false
				break
			}
		}
		if ink {
			if !prev {
				bands++
			}
			y := crop.Top - float64(offset/(4*width))*(crop.Top-crop.Bottom)/float64(height)
			above = above && y > top
			below = below && y < bottom
			outer = outer && (y > max(top, crop.Top-margin) || y < min(bottom, crop.Bottom+margin))
			if bands >= 2 && !above && !below && !outer {
				return true
			}
		}
		prev = ink
	}
	return false
}
