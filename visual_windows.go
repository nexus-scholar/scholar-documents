//go:build windows

package documents

import (
	"errors"
	"image"
	"math"
)

// VisualLocator identifies a manually selected rectangle, not a transcription.
// Its metadata is editable and does not authenticate who made the selection.
type VisualLocator struct {
	Digest       [32]byte
	EngineDigest [32]byte
	Page         int
	CropBox      Region
	Rotation     int
	Region       Region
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
	return VisualLocator{d.digest, engineDigest, page, crop, rotation, r}, nil
}

// RenderRegionAtWidth checks source and page geometry before rendering a mark.
func (d *Document) RenderRegionAtWidth(loc VisualLocator, width int) (image.Image, error) {
	if loc.Digest != d.digest || loc.EngineDigest != engineDigest {
		return nil, errors.New("source or engine changed")
	}
	current, err := d.MarkRegion(loc.Page, loc.Region)
	if err != nil {
		return nil, err
	}
	if current.CropBox != loc.CropBox || current.Rotation != loc.Rotation {
		return nil, errors.New("page geometry changed")
	}
	return d.render(loc.Page, &loc.Region, width)
}
