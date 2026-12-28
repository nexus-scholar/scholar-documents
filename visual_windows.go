//go:build windows

package documents

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"math"
)

// VisualLocator identifies a manually selected rectangle, not a transcription.
// Its metadata is editable and does not authenticate who made the selection.
type VisualLocator struct {
	Schema       string
	Digest       [32]byte
	EngineDigest [32]byte
	Page         int
	CropBox      Region
	Rotation     int
	Region       Region
}

const visualLocatorSchema = "scholar-documents-visual-v1"

// UnmarshalJSON requires all fields, including zero-valued coordinates and
// rotation, so a truncated record cannot silently name a different region.
func (loc *VisualLocator) UnmarshalJSON(data []byte) error {
	type regionFields struct{ Left, Bottom, Right, Top *float64 }
	type fields struct {
		Schema               *string
		Digest, EngineDigest *[32]byte
		Page, Rotation       *int
		CropBox, Region      *regionFields
	}
	var f fields
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&f); err != nil {
		return err
	}
	complete := func(r *regionFields) bool {
		return r != nil && r.Left != nil && r.Bottom != nil && r.Right != nil && r.Top != nil
	}
	if f.Schema == nil || *f.Schema != visualLocatorSchema || f.Digest == nil || f.EngineDigest == nil || f.Page == nil || f.Rotation == nil || !complete(f.CropBox) || !complete(f.Region) {
		return errors.New("invalid visual locator fields")
	}
	box := func(r *regionFields) Region { return Region{*r.Left, *r.Bottom, *r.Right, *r.Top} }
	*loc = VisualLocator{Schema: *f.Schema, Digest: *f.Digest, EngineDigest: *f.EngineDigest, Page: *f.Page, Rotation: *f.Rotation, CropBox: box(f.CropBox), Region: box(f.Region)}
	return nil
}

func validVisualRegion(r, crop Region) bool {
	for _, v := range []float64{r.Left, r.Bottom, r.Right, r.Top} {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return false
		}
	}
	return r.Left < r.Right && r.Bottom < r.Top && r.Left >= crop.Left && r.Bottom >= crop.Bottom && r.Right <= crop.Right && r.Top <= crop.Top
}

// MarkRegion saves page coordinates in PDF user-space units, origin bottom left.
func (d *Document) MarkRegion(page int, r Region) (VisualLocator, error) {
	lock.Lock()
	defer lock.Unlock()
	p, err := d.page(page)
	if err != nil {
		return VisualLocator{}, err
	}
	defer native.closePage(p)
	return d.markRegion(p, page, r)
}

// markRegion is shared by PDF-coordinate and frame selections under lock.
func (d *Document) markRegion(p uintptr, page int, r Region) (VisualLocator, error) {
	crop, rotation, err := pageMetadata(p)
	if err != nil {
		return VisualLocator{}, err
	}
	if !validVisualRegion(r, crop) {
		return VisualLocator{}, errors.New("invalid visual region")
	}
	if err := d.checkSource(); err != nil {
		return VisualLocator{}, err
	}
	return VisualLocator{Schema: visualLocatorSchema, Digest: d.digest, EngineDigest: engineDigest, Page: page, CropBox: crop, Rotation: rotation, Region: r}, nil
}

// RenderRegionAtWidth checks source and page geometry before rendering a mark.
func (d *Document) RenderRegionAtWidth(loc VisualLocator, width int) (image.Image, error) {
	if loc.Schema != visualLocatorSchema {
		return nil, errors.New("invalid visual locator schema")
	}
	if loc.Digest != d.digest {
		return nil, ErrSourceChanged
	}
	if loc.EngineDigest != engineDigest {
		return nil, errors.New("locator engine changed")
	}
	current, err := d.MarkRegion(loc.Page, loc.Region)
	if err != nil {
		return nil, err
	}
	if current.CropBox != loc.CropBox || current.Rotation != loc.Rotation {
		return nil, errors.New("page geometry changed")
	}
	if err := d.checkVisualPixelSize(loc.Page, loc.Region, width); err != nil {
		return nil, err
	}
	return d.render(loc.Page, &loc.Region, width)
}

func (d *Document) checkVisualPixelSize(page int, region Region, width int) error {
	lock.Lock()
	defer lock.Unlock()
	p, err := d.page(page)
	if err != nil {
		return err
	}
	defer native.closePage(p)
	var size pageSize
	if native.pageSize(d.handle, int32(page-1), &size) == 0 || size.Width <= 0 || size.Height <= 0 {
		return errors.New("page dimensions unavailable")
	}
	dims, err := rasterSize(width, size)
	if err != nil {
		return err
	}
	box, err := projectBox(p, dims, region)
	if err != nil {
		return err
	}
	if box.Empty() {
		return errors.New("visual region too small at this render resolution")
	}
	return nil
}
