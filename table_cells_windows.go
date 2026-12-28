//go:build windows

package documents

import (
	"bytes"
	"context"
	"unicode"
)

type cellPaint struct {
	boxes     []Region
	bands     []Region
	gutters   []Region
	keep      map[uintptr]bool
	separator Region
}

func suggestMeasurements(ctx context.Context, p uintptr, size pageSize, loc VisualLocator, lines []tableLine, data inspectedPage, rules []tableRule) ([]TableCell, string, error) {
	const ambiguous = "inspect the region for ambiguous rows, headers or measurements"
	const visibility = "unsupported text visibility or character mapping"
	if len(lines) < 3 || len(lines) > 31 || len(lines[0].fields) < 2 || len(lines[0].fields) > 15 || !consistentColumns(lines) {
		return nil, ambiguous, nil
	}
	if data.omitted != 0 {
		return nil, visibility, nil
	}
	cols := len(lines[0].fields)
	units := hasUnitColumn(lines[0], data)
	var cells []TableCell
	paint := cellPaint{keep: map[uintptr]bool{}}
	if !headerLine(lines[0], data) {
		y, ok := yearHeadings(lines, rules, loc.CropBox, data)
		if !ok {
			return nil, ambiguous, nil
		}
		paint.separator = Region{loc.CropBox.Left + lines[0].fields[0].left, y, loc.CropBox.Left + lines[0].fields[cols-1].right, y}
	}
	if !compatibleHeadings(lines, data) {
		return nil, ambiguous, nil
	}
	for j := 0; j <= cols; j++ {
		paint.gutters = append(paint.gutters, loc.Region)
	}
	for i, l := range lines {
		if i > 0 && (!units && !measureLine(l, data) || l.top < lines[i-1].bottom) {
			return nil, ambiguous, nil
		}
		band := Region{loc.Region.Left, loc.CropBox.Top - l.bottom, loc.Region.Right, loc.CropBox.Top - l.top}
		if !validVisualRegion(band, loc.Region) {
			return nil, ambiguous, nil
		}
		ink := Region{band.Left, band.Top, band.Right, band.Bottom}
		for j, f := range l.fields {
			text := f.literal(data)
			if text == "" {
				return nil, ambiguous, nil
			}
			var obj uintptr
			var box Region
			for k, g := range f.glyphs {
				ch := data.chars[data.indexes[g.index]]
				if ch.uncertain || ch.object == 0 || data.objects[ch.object] || native.renderMode(ch.object) != 0 || !validVisualRegion(ch.box, band) {
					return nil, visibility, nil
				}
				if k == 0 {
					obj = ch.object
					box = ch.box
				} else {
					if ch.object != obj {
						// Only a word break in a text heading may span objects.
						// Numeric fields, signs and suffixes must stay in one object.
						if i != 0 || g.index != f.glyphs[k-1].index+2 || data.text[g.index-1] != ' ' {
							return nil, visibility, nil
						}
						paint.keep[obj] = true
						obj = ch.object
					}
					if ch.box.Left <= paint.boxes[len(paint.boxes)-1].Left || ch.box.Right <= box.Right {
						return nil, visibility, nil
					}
					// Keep ink evidence exclusive to this glyph when kerning
					// causes adjacent character boxes to overlap.
					last := &paint.boxes[len(paint.boxes)-1]
					if ch.box.Left < last.Right {
						old := last.Right
						last.Right = ch.box.Left
						ch.box.Left = old
					}
					box.Right = ch.box.Right
					box.Bottom = min(box.Bottom, ch.box.Bottom)
					box.Top = max(box.Top, ch.box.Top)
				}
				ink.Bottom = min(ink.Bottom, ch.box.Bottom)
				ink.Top = max(ink.Top, ch.box.Top)
				paint.boxes = append(paint.boxes, ch.box)
			}
			// A PDF text object may position several fields with TJ.
			// Keep it once and account for every non-space character below.
			if len(paint.boxes) > 8192 {
				return nil, visibility, nil
			}
			paint.keep[obj] = true
			source := loc
			source.Region = box
			paint.gutters[j].Right = min(paint.gutters[j].Right, box.Left-2)
			paint.gutters[j+1].Left = max(paint.gutters[j+1].Left, box.Right+2)
			cell := TableCell{Row: i + 1, Column: j + 1, Text: text, Source: source}
			if i > 0 && j > 0 {
				cell.RowHeader = i*cols + 1
				cell.ColumnHeader = j + 1
				if units && j == 1 {
					cell.UnitCell = i*cols + 3
				}
			}
			cells = append(cells, cell)
		}
		paint.bands = append(paint.bands, ink)
	}
	// Enforce whole objects, including characters not admitted to a line.
	// No clipping or filtered prefix may silently turn a loss into a gain.
	count := 0
	for _, ch := range data.chars {
		if unicode.IsSpace(ch.r) {
			continue
		}
		if paint.keep[ch.object] {
			count++
			continue
		}
		b := ch.box
		if !(b.Right > b.Left && b.Top > b.Bottom) {
			return nil, visibility, nil
		}
		if b.Right > loc.Region.Left && b.Left < loc.Region.Right && b.Top > loc.Region.Bottom && b.Bottom < loc.Region.Top {
			return nil, visibility, nil
		}
	}
	if count != len(paint.boxes) {
		return nil, visibility, nil
	}
	ok, err := paint.check(ctx, p, size)
	if err != nil {
		return nil, "", err
	}
	if !ok {
		return nil, "cell paint could not be confirmed", nil
	}
	return cells, "tentative literals and header links require source review", nil
}

// Compare the full width across the ink height of each line to text-only renders. This also catches a
// separately drawn sign in the gutter outside the reported character boxes.
func (a cellPaint) check(ctx context.Context, p uintptr, size pageSize) (bool, error) {
	n := native.pageObjectCount(p)
	if n < 1 || n > 4096 {
		return false, nil
	}
	var hide []uintptr
	for i := int32(0); i < n; i++ {
		obj := native.pageObject(p, i)
		if obj == 0 {
			return false, nil
		}
		if !a.keep[obj] {
			hide = append(hide, obj)
		}
	}
	for _, w := range []int{800, 1600} {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		h := int(float32(w)*size.Height/size.Width + .5)
		if h < 1 || h > 4000 {
			return false, nil
		}
		orig, err := bitmap(p, w, h)
		if err != nil {
			return false, err
		}
		alone, err := cellTextRaster(ctx, p, w, h, hide)
		if err != nil {
			return false, err
		}
		if err = ctx.Err(); err != nil {
			return false, err
		}
		if a.separator.Right > a.separator.Left && !paintedSeparator(p, w, h, a.separator, orig, 0) {
			return false, nil
		}
		if !gridGlyphsPainted(p, w, h, a.boxes, orig, alone) {
			return false, nil
		}
		if !a.allowDividers(p, w, h, orig, alone) {
			return false, nil
		}
		for _, b := range a.bands {
			var left, top, right, bottom int32
			if pageToDevice(p, 0, 0, int32(w), int32(h), 0, b.Left, b.Top, &left, &top) == 0 ||
				pageToDevice(p, 0, 0, int32(w), int32(h), 0, b.Right, b.Bottom, &right, &bottom) == 0 ||
				left < 0 || right > int32(w) || top < 0 || bottom > int32(h) || left >= right || top >= bottom {
				return false, nil
			}
			for y := int(top); y < int(bottom); y++ {
				start, end := (y*w+int(left))*4, (y*w+int(right))*4
				if !bytes.Equal(orig[start:end], alone[start:end]) {
					return false, nil
				}
			}
		}
	}
	return true, nil
}

// Only a single thin continuous vertical rule per shared empty gutter
// may differ between renders. Never ignore a width around a guessed line.
// Require the entire column to be dark over white from first to last row.
func (a cellPaint) allowDividers(p uintptr, w, h int, orig, alone []byte) bool {
	for _, g := range a.gutters {
		g.Top = a.bands[0].Top
		g.Bottom = a.bands[len(a.bands)-1].Bottom
		if g.Right <= g.Left {
			continue
		}
		var x0, x1, y0, y1 int32
		if pageToDevice(p, 0, 0, int32(w), int32(h), 0, g.Left, g.Top, &x0, &y0) == 0 ||
			pageToDevice(p, 0, 0, int32(w), int32(h), 0, g.Right, g.Bottom, &x1, &y1) == 0 ||
			x0 < 0 || y0 < 0 || x1 > int32(w) || y1 > int32(h) || y1 <= y0 {
			return false
		}
		start, end := -1, -1
		for x := int(x0); x < int(x1); x++ {
			line := true
			for y := int(y0); y < int(y1); y++ {
				k := 4 * (y*w + x)
				if orig[k] >= 250 || orig[k+1] >= 250 || orig[k+2] >= 250 || alone[k] != 255 || alone[k+1] != 255 || alone[k+2] != 255 {
					line = false
					break
				}
			}
			if !line {
				continue
			}
			if start < 0 {
				start = x
			} else if x != end {
				return false
			}
			end = x + 1
			if end-start > 3*(w/800) {
				return false
			}
		}
		if start >= 0 {
			for y := int(y0); y < int(y1); y++ {
				left, right := 4*(y*w+start), 4*(y*w+end)
				copy(alone[left:right], orig[left:right])
			}
		}
	}
	return true
}

// Local two-row bodies rely on a spanning heading rule. A path alone
// can be white, clipped or covered. Check the rendered evidence before
// offering even a region, allowing one short join between segments.
func shortBodySupported(ctx context.Context, p uintptr, size pageSize, loc VisualLocator, b bodyBounds, lines []tableLine, rules []tableRule) (bool, error) {
	left, right := b.x+3, b.u-3 // undo localBodies' horizontal padding
	var divider Region
	for _, r := range rules {
		if r.y > lines[0].y && r.y < lines[1].y && r.l <= left+1 && r.r >= right-1 {
			y := loc.CropBox.Top - r.y
			divider = Region{loc.CropBox.Left + max(left, r.l), y, loc.CropBox.Left + min(right, r.r), y}
			break
		}
	}
	if divider.Right <= divider.Left {
		return false, nil
	}
	for _, w := range []int{800, 1600} {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		h := int(float32(w)*size.Height/size.Width + .5)
		if h < 1 || h > 4000 {
			return false, nil
		}
		orig, err := bitmap(p, w, h)
		if err != nil {
			return false, err
		}
		gap := int(3*float64(w)/(loc.CropBox.Right-loc.CropBox.Left) + .5)
		if !paintedSeparator(p, w, h, divider, orig, gap) {
			return false, nil
		}
	}
	return true, nil
}

func paintedSeparator(p uintptr, w, h int, b Region, pixels []byte, maxGap int) bool {
	var left, right, y, unused int32
	if pageToDevice(p, 0, 0, int32(w), int32(h), 0, b.Left, b.Top, &left, &y) == 0 ||
		pageToDevice(p, 0, 0, int32(w), int32(h), 0, b.Right, b.Top, &right, &unused) == 0 || left < 0 || left >= right || right > int32(w) {
		return false
	}
	for row := max(0, int(y)-1); row <= min(h-1, int(y)+1); row++ {
		full := true
		gap := 0
		resumed := false
		for x := int(left); x < int(right); x++ {
			k := 4 * (row*w + x)
			if pixels[k] >= 230 || pixels[k+1] >= 230 || pixels[k+2] >= 230 {
				gap++
				if resumed || gap > maxGap || x == int(left) {
					full = false
					break
				}
			} else if gap > 0 {
				resumed = true
			}
		}
		if full && (gap == 0 || resumed) {
			return true
		}
	}
	return false
}
