//go:build windows

package documents

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"image"
	"slices"
)

// OCRLocator preserves the prediction and its source rectangle. Checksum
// detects accidental changes. It does not authenticate or verify the text.
type OCRLocator struct {
	Schema, Text string
	Profile      OCRProfile
	Region       VisualLocator
	Words        []OCRWord
	Checksum     [32]byte
}

const ocrSchema = "scholar-documents-ocr-prediction-v1"

func (l OCRLocator) checksum() ([32]byte, error) {
	l.Checksum = [32]byte{}
	b, err := json.Marshal(l)
	return sha256.Sum256(b), err
}

// OCRLocator selects a one-based hit from a completed report.
func (r EvidenceReport) OCRLocator(hit int) (OCRLocator, error) {
	if !r.Complete || r.OCR.Status != "complete" || hit < 1 || hit > len(r.Hits) {
		return OCRLocator{}, errors.New("OCR hit unavailable")
	}
	h := r.Hits[hit-1]
	if h.Layer != "ocr" || h.Region == nil || h.Region.Digest != r.Digest || h.Region.Page != r.Page {
		return OCRLocator{}, errors.New("expected an OCR prediction on this page")
	}
	l := OCRLocator{Schema: ocrSchema, Text: h.Text, Profile: r.OCR.Profile, Region: *h.Region, Words: slices.Clone(h.Words)}
	l.Profile.ModelDigests = slices.Clone(l.Profile.ModelDigests)
	var err error
	l.Checksum, err = l.checksum()
	if err != nil || !l.valid() {
		return OCRLocator{}, errors.New("invalid OCR prediction")
	}
	return l, nil
}

func (l OCRLocator) valid() bool {
	p, v := l.Profile, l.Region
	langs, err := ocrLanguages(p.Languages)
	if err != nil || l.Schema != ocrSchema || p.Engine != "Tesseract" || p.Version == "" || p.EngineDigest == ([32]byte{}) || len(p.ModelDigests) != len(langs) || p.Width != ocrWidth || p.Height < 1 || p.Height > 5000 || len(l.Words) == 0 || len(l.Words) > 8192 {
		return false
	}
	for _, w := range l.Words {
		if w.Text == "" || w.Confidence < 0 || w.Confidence > 100 || w.Line <= 0 || w.Line != l.Words[0].Line || w.Box.Empty() || !w.Box.In(image.Rect(0, 0, p.Width, p.Height)) || w.Region != ocrRegion(v.CropBox, v.Rotation, p, w.Box) {
			return false
		}
	}
	text, box := wordSpan(l.Words)
	sum, e := l.checksum()
	return e == nil && sum == l.Checksum && text == l.Text && v.Region == ocrRegion(v.CropBox, v.Rotation, p, box)
}

// RenderOCRAtWidth highlights the original page without invoking OCR.
func (d *Document) RenderOCRAtWidth(l OCRLocator, width int) (image.Image, error) {
	if !l.valid() {
		return nil, errors.New("invalid or changed OCR prediction")
	}
	return d.RenderRegionAtWidth(l.Region, width)
}
