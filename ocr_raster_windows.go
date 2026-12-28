//go:build windows

package documents

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"unicode"
)

const ocrWidth = 1600

type ocrRaster struct {
	png    []byte
	native *image.Alpha
}

// Mask native character boxes, not entire image or line bounds. Never edit
// the image the recognizer sees (erasing part of a sign could change a value).
func prepareOCR(ctx context.Context, p uintptr, info PageInfo, data inspectedPage) (*ocrRaster, error) {
	w, h := ocrWidth, int(ocrWidth*info.HeightPageUnits/info.WidthPageUnits+.5)
	if h < 1 || h > 5000 {
		return nil, errors.New("page exceeds OCR raster limits")
	}
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	budget := 64 << 20
	for i, r := range data.text {
		if r == hiddenBoundary || unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			continue
		}
		b := data.chars[data.indexes[i]].box
		var x, y, u, v int32
		if pageToDevice(p, 0, 0, int32(w), int32(h), 0, b.Left, b.Top, &x, &y) == 0 || pageToDevice(p, 0, 0, int32(w), int32(h), 0, b.Right, b.Bottom, &u, &v) == 0 {
			return nil, errors.New("native text projection failed")
		}
		rect := image.Rect(int(x), int(y), int(u), int(v)).Inset(-1).Intersect(mask.Rect)
		if rect.Empty() {
			return nil, errors.New("native text outside OCR raster")
		}
		budget -= rect.Dx() * rect.Dy()
		if budget < 0 {
			return nil, errors.New("native coverage exceeds OCR limits")
		}
		draw.Draw(mask, rect, image.Opaque, image.Point{}, draw.Src)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	pix, err := bitmap(p, w, h)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(pix); i += 4 {
		pix[i], pix[i+2], pix[i+3] = pix[i+2], pix[i], 255
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, &image.RGBA{Pix: pix, Stride: w * 4, Rect: mask.Rect}); err != nil {
		return nil, err
	}
	return &ocrRaster{png: buf.Bytes(), native: mask}, nil
}

func (r *ocrRaster) overlaps(box image.Rectangle) bool {
	for y := box.Min.Y; y < box.Max.Y; y++ {
		start := r.native.PixOffset(box.Min.X, y)
		for _, a := range r.native.Pix[start : start+box.Dx()] {
			if a != 0 {
				return true
			}
		}
	}
	return false
}

// Invert the displayed crop at the exact raster dimensions used for OCR.
func ocrRegion(crop Region, rotation int, profile OCRProfile, box image.Rectangle) Region {
	point := func(pt image.Point) (float64, float64) {
		u, v := float64(pt.X)/float64(profile.Width), float64(pt.Y)/float64(profile.Height)
		switch rotation {
		case 0:
			v = 1 - v
		case 90:
			u, v = v, u
		case 180:
			u = 1 - u
		case 270:
			u, v = 1-v, 1-u
		}
		return min(crop.Right, crop.Left+u*(crop.Right-crop.Left)), min(crop.Top, crop.Bottom+v*(crop.Top-crop.Bottom))
	}
	a, b := point(box.Min)
	c, d := point(box.Max)
	return Region{min(a, c), min(b, d), max(a, c), max(b, d)}
}
