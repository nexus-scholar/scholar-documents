//go:build windows

package documents

import (
	"errors"
	"fmt"
	"image"
	"math"
)

// PageFrame identifies the most recent successful RenderPageAtWidth on a
// document. Keep the original pointer in Go. Persist the VisualLocator only.
type PageFrame struct {
	self           *PageFrame
	info           PageInfo
	size           image.Point
	digest, engine [32]byte
}

// Info returns a copy of the effective page geometry and metadata.
func (f *PageFrame) Info() PageInfo { return f.info }

// Digest identifies the exact PDF bytes rendered.
func (f *PageFrame) Digest() [32]byte { return f.digest }

// RenderPageAtWidth renders one physical page without text extraction or
// overlays. A successful render supersedes the document's previous frame.
// Use the returned raster bounds for pointer coordinates.
func (d *Document) RenderPageAtWidth(page, width int) (image.Image, *PageFrame, error) {
	lock.Lock()
	defer lock.Unlock()
	p, err := d.page(page)
	if err != nil {
		return nil, nil, err
	}
	defer native.closePage(p)
	if deviceToPage == nil {
		return nil, nil, fmt.Errorf("%w: inverse page transform unavailable", ErrEngineUnavailable)
	}
	info, err := d.pageInfoFromPage(p, page)
	if err != nil {
		return nil, nil, err
	}
	size, err := rasterSize(width, pageSize{Width: info.WidthPageUnits, Height: info.HeightPageUnits})
	if err != nil {
		return nil, nil, err
	}
	im, err := pageImage(p, size)
	if err != nil {
		return nil, nil, err
	}
	if err = d.checkSource(); err != nil {
		return nil, nil, err
	}
	f := &PageFrame{info: info, size: im.Bounds().Size(), digest: d.digest, engine: engineDigest}
	f.self = f
	d.frame = f
	return im, f, nil
}

// Caller holds lock and closes the returned page. Never retain a native page
// or a bitmap in the frame between reader operations.
func (d *Document) framePage(f *PageFrame) (uintptr, error) {
	if f == nil || d.closed || d.frame != f || f.self != f || f.digest != d.digest || f.engine != engineDigest {
		return 0, errors.New("invalid or stale page frame")
	}
	p, err := d.page(f.info.Page)
	if err != nil {
		return 0, err
	}
	crop, rotation, err := pageMetadata(p)
	if err == nil && (crop != f.info.Bounds || rotation != f.info.Rotation) {
		err = errors.New("page geometry changed")
	}
	if err != nil {
		native.closePage(p)
		return 0, err
	}
	return p, nil
}

// MarkPixels maps a nonempty half-open rectangle in the original raster
// (top-left origin, not CSS coordinates) to a source-bound PDF region.
func (d *Document) MarkPixels(f *PageFrame, pixels image.Rectangle) (VisualLocator, error) {
	lock.Lock()
	defer lock.Unlock()
	p, err := d.framePage(f)
	if err != nil {
		return VisualLocator{}, err
	}
	defer native.closePage(p)
	r, err := f.pixelRegion(p, pixels)
	if err != nil {
		return VisualLocator{}, err
	}
	return d.markRegion(p, f.info.Page, r)
}

// Caller holds lock with the corresponding native page open. Batch
// proposals use the same exact pixel round trip as manual selections.
func (f *PageFrame) pixelRegion(p uintptr, pixels image.Rectangle) (Region, error) {
	if pixels.Empty() || !pixels.In(image.Rectangle{Max: f.size}) {
		return Region{}, errors.New("invalid pixel selection")
	}
	point := func(pt image.Point) (float64, float64, bool) {
		var x, y float64
		ok := deviceToPage(p, 0, 0, int32(f.size.X), int32(f.size.Y), 0, int32(pt.X), int32(pt.Y), &x, &y)
		return x, y, ok != 0 && !math.IsInf(x, 0) && !math.IsInf(y, 0) && !math.IsNaN(x) && !math.IsNaN(y)
	}
	x, y, ok := point(pixels.Min)
	u, v, ok2 := point(pixels.Max)
	if !ok || !ok2 {
		return Region{}, errors.New("inverse page transform failed")
	}
	// Floating-point inversion can land just beyond a crop edge. Intersect
	// only in-bounds selections and require an exact pixel round trip.
	b := f.info.Bounds
	r := Region{Left: max(b.Left, min(x, u)), Bottom: max(b.Bottom, min(y, v)), Right: min(b.Right, max(x, u)), Top: min(b.Top, max(y, v))}
	if !validVisualRegion(r, b) {
		return Region{}, errors.New("invalid mapped region")
	}
	projected, err := projectBox(p, f.size, r)
	if err != nil {
		return Region{}, err
	}
	if projected != pixels {
		return Region{}, errors.New("selection cannot be represented at this resolution")
	}
	return r, nil
}

// Project checks a saved visual locator against a current frame and returns
// its half-open raster rectangle. Re-render at a larger width if it collapses.
func (d *Document) Project(f *PageFrame, loc VisualLocator) (image.Rectangle, error) {
	lock.Lock()
	defer lock.Unlock()
	p, err := d.framePage(f)
	if err != nil {
		return image.Rectangle{}, err
	}
	defer native.closePage(p)
	if loc.Schema != visualLocatorSchema {
		return image.Rectangle{}, errors.New("invalid visual locator schema")
	}
	if loc.Digest != f.digest {
		return image.Rectangle{}, ErrSourceChanged
	}
	if loc.EngineDigest != f.engine ||
		loc.Page != f.info.Page || loc.CropBox != f.info.Bounds || loc.Rotation != f.info.Rotation || !validVisualRegion(loc.Region, f.info.Bounds) {
		return image.Rectangle{}, errors.New("visual locator does not match page frame")
	}
	rect, err := projectBox(p, f.size, loc.Region)
	if err != nil {
		return image.Rectangle{}, err
	}
	if rect.Empty() {
		return image.Rectangle{}, errors.New("visual region too small at this render resolution")
	}
	if !rect.In(image.Rectangle{Max: f.size}) {
		return image.Rectangle{}, errors.New("projected region outside page")
	}
	if err = d.checkSource(); err != nil {
		return image.Rectangle{}, err
	}
	return rect, nil
}
