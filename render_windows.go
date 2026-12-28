//go:build windows

package documents

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"math"
	"runtime"
	"unicode/utf16"
	"unsafe"
)

// bitmap renders into caller-selected device dimensions.
func bitmap(p uintptr, width, height int) ([]byte, error) {
	buf := bytes.Repeat([]byte{255}, width*height*4)
	var pin runtime.Pinner
	pin.Pin(&buf[0])
	defer pin.Unpin()
	bm := native.createBitmap(int32(width), int32(height), 4, unsafe.Pointer(&buf[0]), int32(width*4))
	if bm == 0 {
		return nil, errors.New("bitmap creation failed")
	}
	native.renderBitmap(bm, p, 0, 0, int32(width), int32(height), 0, 0)
	native.destroyBitmap(bm)
	runtime.KeepAlive(buf)
	return buf, nil
}
func (d *Document) Render(n int) (image.Image, error) { return d.render(n, nil, 800) }

// RenderHighlight verifies the locator against the source before drawing it.
func (d *Document) RenderHighlight(loc Locator) (image.Image, error) {
	return d.RenderHighlightAtWidth(loc, 800)
}

// RenderHighlightAtWidth renders the same verified source region at a chosen width.
func (d *Document) RenderHighlightAtWidth(loc Locator, width int) (image.Image, error) {
	if loc.Digest != d.digest {
		return nil, errors.New("source changed")
	}
	if loc.EngineDigest != engineDigest || loc.FilterRevision != filterRevision {
		return nil, errors.New("locator engine or filter changed")
	}
	if err := d.validateLocator(loc); err != nil {
		return nil, err
	}
	return d.render(loc.Page, &loc.Region, width)
}

func (d *Document) render(n int, region *Region, width int) (image.Image, error) {
	lock.Lock()
	defer lock.Unlock()
	p, e := d.page(n)
	if e != nil {
		return nil, e
	}
	defer native.closePage(p)
	var size pageSize
	if native.pageSize(d.handle, int32(n-1), &size) == 0 || size.Width <= 0 || size.Height <= 0 {
		return nil, errors.New("page dimensions unavailable")
	}
	dims, e := rasterSize(width, size)
	if e != nil {
		return nil, e
	}
	im, e := pageImage(p, dims)
	if e != nil {
		return nil, e
	}
	if region != nil {
		r, err := projectBox(p, dims, *region)
		if err != nil {
			return nil, err
		}
		r = r.Intersect(im.Bounds())
		if r.Empty() {
			return nil, errors.New("highlight outside page")
		}
		red := color.RGBA{255, 0, 0, 255}
		for x := r.Min.X; x < r.Max.X; x++ {
			im.Set(x, r.Min.Y, red)
			im.Set(x, r.Max.Y-1, red)
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			im.Set(r.Min.X, y, red)
			im.Set(r.Max.X-1, y, red)
		}
	}
	if err := d.checkSource(); err != nil {
		return nil, err
	}
	return im, nil
}

func rasterSize(width int, size pageSize) (image.Point, error) {
	if width < 1 || width > 2400 {
		return image.Point{}, errors.New("render width exceeds limit")
	}
	h := int(float32(width)*size.Height/size.Width + .5)
	if h < 1 || h > 10000 {
		return image.Point{}, errors.New("page dimensions exceed limit")
	}
	return image.Pt(width, h), nil
}

func pageImage(p uintptr, size image.Point) (*image.RGBA, error) {
	w, h := size.X, size.Y
	buf, e := bitmap(p, w, h)
	if e != nil {
		return nil, e
	}
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(buf); i += 4 {
		im.Pix[i] = buf[i+2]
		im.Pix[i+1] = buf[i+1]
		im.Pix[i+2] = buf[i]
		im.Pix[i+3] = 255
	}
	return im, nil
}

// PDFium already accounts for the page's intrinsic rotation and crop.
// All device transforms use the same zero origin and extra rotation as bitmap.
func projectBox(p uintptr, size image.Point, b Region) (image.Rectangle, error) {
	var x1, y1, x2, y2 int32
	w, h := int32(size.X), int32(size.Y)
	if pageToDevice(p, 0, 0, w, h, 0, b.Left, b.Top, &x1, &y1) == 0 || pageToDevice(p, 0, 0, w, h, 0, b.Right, b.Bottom, &x2, &y2) == 0 {
		return image.Rectangle{}, errors.New("highlight transform failed")
	}
	return image.Rect(int(x1), int(y1), int(x2), int(y2)), nil
}

type character struct {
	r         rune
	box       Region
	object    uintptr
	uncertain bool
}

func pageMetadata(p uintptr) (Region, int, error) {
	var box pageBounds
	if native.bounds(p, &box) == 0 {
		return Region{}, 0, errors.New("page bounds unavailable")
	}
	rot := int(native.rotation(p))
	if rot < 0 || rot > 3 {
		return Region{}, 0, errors.New("page rotation unavailable")
	}
	return Region{float64(box.Left), float64(box.Bottom), float64(box.Right), float64(box.Top)}, rot * 90, nil
}

const maxPDFLabelBytes = 8192

func (d *Document) pageInfoFromPage(p uintptr, n int) (PageInfo, error) {
	info := PageInfo{Page: n}
	var err error
	info.Bounds, info.Rotation, err = pageMetadata(p)
	if err != nil {
		return PageInfo{}, err
	}
	var size pageSize
	if native.pageSize(d.handle, int32(n-1), &size) == 0 || size.Width <= 0 || size.Height <= 0 || math.IsNaN(float64(size.Width)) || math.IsNaN(float64(size.Height)) || math.IsInf(float64(size.Width), 0) || math.IsInf(float64(size.Height), 0) {
		return PageInfo{}, errors.New("page dimensions unavailable")
	}
	info.WidthPageUnits, info.HeightPageUnits = size.Width, size.Height
	length := native.pageLabel(d.handle, int32(n-1), nil, 0)
	if length == 0 {
		info.LabelIssue = "unavailable"
		return info, nil
	}
	if length < 2 || length%2 != 0 || length > maxPDFLabelBytes {
		info.LabelIssue = "invalid or too long"
		return info, nil
	}
	units := make([]uint16, int(length)/2)
	written := native.pageLabel(d.handle, int32(n-1), &units[0], length)
	runtime.KeepAlive(units)
	if written != length || units[len(units)-1] != 0 {
		info.LabelIssue = "invalid"
		return info, nil
	}
	for i := 0; i < len(units)-1; i++ {
		v := units[i]
		if v == 0 {
			info.LabelIssue = "invalid"
			return info, nil
		}
		if v >= 0xD800 && v <= 0xDBFF {
			if i+1 >= len(units)-1 || units[i+1] < 0xDC00 || units[i+1] > 0xDFFF {
				info.LabelIssue = "invalid"
				return info, nil
			}
			i++
		} else if v >= 0xDC00 && v <= 0xDFFF {
			info.LabelIssue = "invalid"
			return info, nil
		}
	}
	info.PDFLabel = string(utf16.Decode(units[:len(units)-1]))
	info.LabelAvailable = true
	return info, nil
}

// PageInfo obtains metadata for a one-based physical page without searching it.
func (d *Document) PageInfo(n int) (PageInfo, error) {
	lock.Lock()
	defer lock.Unlock()
	p, err := d.page(n)
	if err != nil {
		return PageInfo{}, err
	}
	defer native.closePage(p)
	info, err := d.pageInfoFromPage(p, n)
	if err != nil {
		return PageInfo{}, err
	}
	if err = d.checkSource(); err != nil {
		return PageInfo{}, err
	}
	return info, nil
}
