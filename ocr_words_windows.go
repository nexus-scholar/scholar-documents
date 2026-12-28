//go:build windows

package documents

import (
	"context"
	"errors"
	"image"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// OCRWord is a prediction. Box is in rendered pixels from the top left.
// Region is in the original PDF. Line breaks also mark suppressed spans.
type OCRWord struct {
	Line       int
	Text       string
	Confidence float64
	Box        image.Rectangle
	Region     Region
}

type OCRReport struct {
	Status, Reason string
	Profile        OCRProfile
	Words          []OCRWord
	Suppressed     int
}

func (r *EvidenceReport) recognize(ctx context.Context, raster *ocrRaster, opts TesseractOptions) error {
	if raster == nil {
		return errors.New(r.OCR.Reason)
	}
	profile, output, err := opts.transcribe(ctx, raster.png)
	if err != nil {
		return err
	}
	profile.Width, profile.Height = raster.native.Rect.Dx(), raster.native.Rect.Dy()
	report, err := raster.parse(output, profile, r.Info)
	if err != nil {
		return err
	}
	hits, err := r.predictions(report)
	if err != nil {
		return err
	}
	if len(report.Words) == 0 {
		r.Warnings = append(r.Warnings, "No additional OCR words available. This does not establish absence of visible text.")
	}
	r.OCR = report
	r.Hits = append(r.Hits, hits...)
	r.Warnings = append(r.Warnings, "OCR predictions are unverified. Check the rendered page for text, direction, signs and units. Native boxes suppress overlapping predictions.")
	return nil
}

const tsvHeader = "level\tpage_num\tblock_num\tpar_num\tline_num\tword_num\tleft\ttop\twidth\theight\tconf\ttext"

func (r *ocrRaster) parse(data []byte, p OCRProfile, info PageInfo) (OCRReport, error) {
	bad := errors.New("invalid OCR word output")
	var report OCRReport
	if !utf8.Valid(data) {
		return OCRReport{}, bad
	}
	row, rest, ok := strings.Cut(string(data), "\n")
	if !ok || strings.TrimSuffix(row, "\r") != tsvHeader {
		return OCRReport{}, bad
	}
	line, budget := 0, 64<<20
	page := false
	for rest != "" {
		row, rest, _ = strings.Cut(rest, "\n")
		fields := strings.Split(strings.TrimSuffix(row, "\r"), "\t")
		if len(fields) != 12 || fields[1] != "1" {
			return OCRReport{}, bad
		}
		if fields[0] == "1" && !page {
			page = true
			continue
		}
		if !page {
			return OCRReport{}, bad
		}
		switch fields[0] {
		case "2", "3", "4":
			line++
			continue
		case "5":
		default:
			return OCRReport{}, bad
		}
		if line == 0 || len(report.Words)+report.Suppressed >= 8192 || fields[11] == "" || len(fields[11]) > 2048 {
			return OCRReport{}, bad
		}
		// Tesseract can emit a whitespace separator as a zero-area word.
		// It has no prediction to anchor. Preserve a break, never a phrase join.
		if strings.TrimSpace(fields[11]) == "" {
			line++
			continue
		}
		var n [4]int
		for j := range n {
			v, e := strconv.Atoi(fields[6+j])
			if e != nil || v < 0 || v > 5000 {
				return OCRReport{}, bad
			}
			n[j] = v
		}
		box := image.Rect(n[0], n[1], n[0]+n[2], n[1]+n[3])
		confidence, e := strconv.ParseFloat(fields[10], 64)
		if e != nil || math.IsNaN(confidence) || confidence < 0 || confidence > 100 || box.Empty() || !box.In(r.native.Rect) {
			return OCRReport{}, bad
		}
		budget -= box.Dx() * box.Dy()
		if budget < 0 {
			return OCRReport{}, errors.New("OCR word area exceeds limit")
		}
		if r.overlaps(box) {
			report.Suppressed++
			line++
			continue
		}
		report.Words = append(report.Words, OCRWord{Line: line, Text: fields[11], Confidence: confidence, Box: box, Region: ocrRegion(info.Bounds, info.Rotation, p, box)})
	}
	if !page {
		return OCRReport{}, bad
	}
	report.Status, report.Profile = "complete", p
	return report, nil
}

// Compare consecutive whole words in engine order. An inserted space is a
// prediction separator, never a claim about PDF character offsets.
func (r *EvidenceReport) predictions(o OCRReport) ([]EvidenceHit, error) {
	if r.Query == "" {
		return nil, nil
	}
	canonical := func(s string) string {
		if r.NFC {
			return norm.NFC.String(s)
		}
		return s
	}
	tokens := strings.Split(canonical(r.Query), " ")
	if len(tokens) > len(o.Words) {
		return nil, nil
	}
	words := make([]string, len(o.Words))
	for i, w := range o.Words {
		words[i] = canonical(w.Text)
	}
	var hits []EvidenceHit
	budget := 16384
outer:
	for i := 0; i+len(tokens) <= len(o.Words); i++ {
		end := i + len(tokens)
		if o.Words[i].Line != o.Words[end-1].Line {
			continue
		}
		for k, t := range tokens {
			if words[i+k] != t {
				continue outer
			}
		}
		budget -= len(tokens)
		if budget < 0 || len(hits)+len(r.Hits) >= 4096 {
			return nil, errors.New("OCR match limit exceeded")
		}
		selected := o.Words[i:end:end]
		text, box := wordSpan(selected)
		loc := VisualLocator{Schema: visualLocatorSchema, Digest: r.Digest, Page: r.Page, EngineDigest: engineDigest, CropBox: r.Info.Bounds, Rotation: r.Info.Rotation, Region: ocrRegion(r.Info.Bounds, r.Info.Rotation, o.Profile, box)}
		hits = append(hits, EvidenceHit{Layer: "ocr", Text: text, Region: &loc, Words: selected})
	}
	return hits, nil
}

func wordSpan(words []OCRWord) (string, image.Rectangle) {
	var box image.Rectangle
	var text strings.Builder
	for i, w := range words {
		if i > 0 {
			text.WriteByte(' ')
		}
		text.WriteString(w.Text)
		box = box.Union(w.Box)
	}
	return text.String(), box
}
