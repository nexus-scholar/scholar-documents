//go:build windows

package documents

import (
	"bytes"
	"context"
	"errors"
	"math"
	"strings"
)

// RuledCell is a candidate cell. Text and its role require source review.
type RuledCell struct {
	Row, Column int
	Text        string
	Source      VisualLocator
}

// RuledTable is a suggestion, not a verified table or semantic association.
// PageText includes surrounding text such as possible footnotes; their roles
// and relationship to cells are not inferred.
type RuledTable struct {
	Cells      []RuledCell
	PageText   string
	PageSource VisualLocator
	Reason     string
	Issues     []PageIssue
}

// SuggestRuledTable supports one complete rectangular ruled grid on an
// unrotated page. It abstains on ambiguous geometry or incomplete text.
func (d *Document) SuggestRuledTable(ctx context.Context, page int) (result RuledTable, resultErr error) {
	if ctx == nil {
		return RuledTable{}, errors.New("nil context")
	}
	if err := acquireSearchLock(ctx); err != nil {
		return RuledTable{}, err
	}
	defer lock.Unlock()
	if err := ctx.Err(); err != nil {
		return RuledTable{}, err
	}
	p, err := d.page(page)
	if err != nil {
		return RuledTable{}, err
	}
	defer native.closePage(p)
	defer func() {
		if err := ctx.Err(); err != nil {
			result, resultErr = RuledTable{}, err
			return
		}
		if err := d.checkSource(); err != nil {
			result, resultErr = RuledTable{}, err
			return
		}
		if err := ctx.Err(); err != nil {
			result, resultErr = RuledTable{}, err
		}
	}()
	crop, rotation, err := pageMetadata(p)
	if err != nil {
		return RuledTable{}, err
	}
	if rotation != 0 {
		return RuledTable{Reason: "rotated page unsupported"}, nil
	}
	data, err := inspectPage(ctx, p, crop)
	if err != nil {
		return RuledTable{}, err
	}
	out := RuledTable{PageText: string(data.text), Issues: data.issues(page, d.digest), PageSource: VisualLocator{Schema: visualLocatorSchema, Digest: d.digest, EngineDigest: engineDigest, Page: page, CropBox: crop, Rotation: rotation, Region: crop}}
	if len(out.Issues) > 0 {
		out.Reason = "incomplete text coverage"
		return out, ErrPartial
	}
	var size pageSize
	if native.pageSize(d.handle, int32(page-1), &size) == 0 || size.Width <= 0 || size.Height <= 0 {
		return RuledTable{}, errors.New("page dimensions unavailable")
	}
	const w = 800
	h := int(float32(w)*size.Height/size.Width + .5)
	if h < 1 || h > 2000 {
		out.Reason = "page dimensions unsupported"
		return out, nil
	}
	pixels, err := bitmap(p, w, h)
	if err != nil {
		return RuledTable{}, err
	}
	if err = ctx.Err(); err != nil {
		return RuledTable{}, err
	}
	dark := func(x, y int) bool {
		i := (y*w + x) * 4
		return pixels[i] < 100 && pixels[i+1] < 100 && pixels[i+2] < 100
	}
	// Require a continuous dark run of at least a tenth of the page.
	candidates := func(horizontal bool) []int {
		n, span := w, h
		if horizontal {
			n, span = h, w
		}
		var out []int
		start := -1
		for a := 0; a <= n; a++ {
			run, longest := 0, 0
			if a < n {
				for b := 0; b < span; b++ {
					x, y := a, b
					if horizontal {
						x, y = b, a
					}
					if dark(x, y) {
						run++
						longest = max(longest, run)
					} else {
						run = 0
					}
				}
			}
			hit := a < n && longest*10 >= span
			if hit && start < 0 {
				start = a
			}
			if !hit && start >= 0 {
				out = append(out, (start+a-1)/2)
				start = -1
			}
		}
		return out
	}
	xs, ys := candidates(false), candidates(true)
	if len(xs) < 3 || len(ys) < 3 || len(xs) > 16 || len(ys) > 32 {
		out.Reason = "no unique complete ruled grid"
		return out, nil
	}
	// Every proposed rule must be dark continuously between outer intersections.
	for _, y := range ys {
		for x := xs[0]; x <= xs[len(xs)-1]; x++ {
			if !dark(x, y) {
				out.Reason = "broken horizontal rule"
				return out, nil
			}
		}
	}
	for _, x := range xs {
		for y := ys[0]; y <= ys[len(ys)-1]; y++ {
			if !dark(x, y) {
				out.Reason = "broken vertical rule"
				return out, nil
			}
		}
	}
	// PDFium maps the visible unrotated crop onto this bitmap. Confirm corners.
	var x0, y0, x1, y1 int32
	if pageToDevice(p, 0, 0, w, int32(h), 0, crop.Left, crop.Bottom, &x0, &y0) == 0 || pageToDevice(p, 0, 0, w, int32(h), 0, crop.Right, crop.Top, &x1, &y1) == 0 || x0 != 0 || y0 != int32(h) || x1 != w || y1 != 0 {
		out.Reason = "unsupported page transform"
		return out, nil
	}
	cells := make([]RuledCell, (len(xs)-1)*(len(ys)-1))
	cols := len(xs) - 1
	for row := 0; row < len(ys)-1; row++ {
		for col := 0; col < cols; col++ {
			r := Region{crop.Left + float64(xs[col])/w*(crop.Right-crop.Left), crop.Top - float64(ys[row+1])/float64(h)*(crop.Top-crop.Bottom), crop.Left + float64(xs[col+1])/w*(crop.Right-crop.Left), crop.Top - float64(ys[row])/float64(h)*(crop.Top-crop.Bottom)}
			cells[row*cols+col] = RuledCell{Row: row + 1, Column: col + 1, Source: VisualLocator{Schema: visualLocatorSchema, Digest: d.digest, EngineDigest: engineDigest, Page: page, CropBox: crop, Rotation: rotation, Region: r}}
		}
	}
	lastCell := -1
	var pending []rune
	objects := make([]uintptr, len(cells))
	text := make([]strings.Builder, len(cells))
	const maxGridGlyphs = 8192
	var glyphs []Region
	keep := make(map[uintptr]bool)
	for i, r := range data.text {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return RuledTable{}, err
			}
		}
		if r == hiddenBoundary {
			out.Reason = "filtered content prevents a complete cell mapping"
			return out, nil
		}
		c := data.chars[data.indexes[i]]
		b := c.box
		if b.Right <= b.Left || b.Top <= b.Bottom {
			if r > 32 {
				out.Reason = "character geometry unavailable"
				return out, nil
			}
			if r == ' ' || r == '\t' {
				pending = append(pending, r)
			} else {
				pending = nil
				lastCell = -1
			}
			continue
		}
		if b.Right <= cells[0].Source.Region.Left || b.Left >= cells[cols-1].Source.Region.Right || b.Bottom >= cells[0].Source.Region.Top || b.Top <= cells[len(cells)-1].Source.Region.Bottom {
			continue
		}
		matches := -1
		for j, cell := range cells {
			q := cell.Source.Region
			if b.Left > q.Left && b.Right < q.Right && b.Bottom > q.Bottom && b.Top < q.Top {
				if matches >= 0 {
					out.Reason = "ambiguous character"
					return out, nil
				}
				matches = j
			}
		}
		if matches < 0 {
			out.Reason = "text crosses a grid boundary"
			return out, nil
		}
		if r > 32 {
			if len(glyphs) >= maxGridGlyphs || c.uncertain || data.objects[c.object] || c.object == 0 || native.renderMode(c.object) != 0 {
				out.PageText = ""
				out.Reason = "unsupported cell text visibility"
				return out, nil
			}
			keep[c.object] = true
			glyphs = append(glyphs, b)
		}
		if objects[matches] != 0 && c.object != 0 && objects[matches] != c.object {
			out.Reason = "multiple text objects in a cell"
			return out, nil
		}
		if objects[matches] == 0 {
			objects[matches] = c.object
		}
		if lastCell == matches {
			text[matches].WriteString(string(pending))
		}
		pending = nil
		lastCell = matches
		text[matches].WriteRune(r)
	}
	nonempty := false
	for i := range cells {
		cells[i].Text = strings.TrimSpace(text[i].String())
		nonempty = nonempty || cells[i].Text != ""
		if !validVisualRegion(cells[i].Source.Region, crop) || math.IsNaN(cells[i].Source.Region.Left) {
			return RuledTable{}, errors.New("invalid cell geometry")
		}
	}
	if !nonempty {
		out.Reason = "grid has no extracted cell text"
		return out, nil
	}
	if err := ctx.Err(); err != nil {
		return RuledTable{}, err
	}
	ok, err := checkGridPaint(ctx, p, size, xs, ys, glyphs, keep, pixels)
	if err != nil {
		return RuledTable{}, err
	}
	if !ok {
		out.PageText = ""
		out.Reason = "cell paint or interior rules could not be confirmed"
		return out, nil
	}
	out.Cells = cells
	out.Reason = "unverified grid and associations; inspect the source"
	return out, nil
}

// Compare the rendered grid to its cell text alone on white. This deliberately
// excludes shaded cells, extra marks and overlays. A match supports review,
// but cannot establish Unicode accuracy or prove individual glyph identity.
func checkGridPaint(ctx context.Context, p uintptr, size pageSize, xs, ys []int, glyphs []Region, keep map[uintptr]bool, original []byte) (bool, error) {
	n := native.pageObjectCount(p)
	if n < 1 || n > 4096 || len(glyphs) == 0 {
		return false, nil
	}
	var hide []uintptr
	for i := int32(0); i < n; i++ {
		obj := native.pageObject(p, i)
		if obj == 0 {
			return false, nil
		}
		if !keep[obj] {
			hide = append(hide, obj)
		}
	}
	for _, scale := range []int{1, 2} {
		if err := ctx.Err(); err != nil {
			return false, err
		}
		width := 800 * scale
		height := int(float32(width)*size.Height/size.Width + .5)
		if height < 1 || height > 4000 {
			return false, nil
		}
		if scale != 1 {
			var err error
			original, err = bitmap(p, width, height)
			if err != nil {
				return false, err
			}
		}
		alone, err := cellTextRaster(ctx, p, width, height, hide)
		if err != nil {
			return false, err
		}
		if err := ctx.Err(); err != nil {
			return false, err
		}
		// Ignore a narrow band around the detected rule centers. Check
		// glyphs separately, including any that extend into this band.
		inset := 3 * scale
		for row := 1; row < len(ys); row++ {
			for col := 1; col < len(xs); col++ {
				x0, x1 := xs[col-1]*scale+inset, xs[col]*scale-inset
				y0, y1 := ys[row-1]*scale+inset, ys[row]*scale-inset
				if x0 >= x1 || y0 >= y1 {
					return false, nil
				}
				for y := y0; y < y1; y++ {
					start, end := (y*width+x0)*4, (y*width+x1)*4
					if !bytes.Equal(original[start:end], alone[start:end]) {
						return false, nil
					}
				}
			}
		}
		if !gridGlyphsPainted(p, width, height, glyphs, original, alone) {
			return false, nil
		}
	}
	return true, nil
}

// Require matching ink even where a projected box overlaps the rule band.
// Limit the total work for overlapping boxes to one raster per scale.
func gridGlyphsPainted(p uintptr, width, height int, glyphs []Region, original, alone []byte) bool {
	budget := width * height
	for _, b := range glyphs {
		var left, top, right, bottom int32
		if pageToDevice(p, 0, 0, int32(width), int32(height), 0, b.Left, b.Top, &left, &top) == 0 ||
			pageToDevice(p, 0, 0, int32(width), int32(height), 0, b.Right, b.Bottom, &right, &bottom) == 0 {
			return false
		}
		x0, y0, x1, y1 := int(left), int(top), int(right), int(bottom)
		if x0 < 0 || y0 < 0 || x1 > width || y1 > height || x0 >= x1 || y0 >= y1 {
			return false
		}
		budget -= (x1 - x0) * (y1 - y0)
		if budget < 0 {
			return false
		}
		ink := false
		for y := y0; y < y1; y++ {
			start, end := (y*width+x0)*4, (y*width+x1)*4
			if !bytes.Equal(original[start:end], alone[start:end]) {
				return false
			}
			for x := x0; x < x1; x++ {
				i := (y*width + x) * 4
				if alone[i] < 240 || alone[i+1] < 240 || alone[i+2] < 240 {
					ink = true
					break
				}
			}
		}
		if !ink {
			return false
		}
	}
	return true
}

func cellTextRaster(ctx context.Context, p uintptr, w, h int, hide []uintptr) (pixels []byte, err error) {
	disabled := 0
	defer func() {
		for _, obj := range hide[:disabled] {
			if native.setActive(obj, 1) == 0 {
				pixels, err = nil, errors.New("could not restore page after cell paint check")
			}
		}
	}()
	for _, obj := range hide {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if native.setActive(obj, 0) == 0 {
			return nil, errors.New("could not isolate cell text")
		}
		disabled++
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return bitmap(p, w, h)
}
