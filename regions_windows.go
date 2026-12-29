//go:build windows

package documents

import (
	"context"
	"crypto/rand"
	"errors"
	"image"
	"math"

	"golang.org/x/image/draw"
)

// RegionOptions enables local CPU inference only when explicitly configured.
// Supply both absolute paths or neither for manual review.
type RegionOptions struct{ Runtime, Model string }

// RegionProfile identifies the requested provider. Check each page's Status
// before attributing observations to a successful inference.
type RegionProfile struct {
	Provider, RuntimeVersion, RuntimeSHA256 string
	Model, Revision, ModelSHA256, Transform string
	Threshold                               float32
}

type RegionReport struct {
	RunID                string
	Digest, EngineDigest [32]byte
	First, Last          int
	Profile              *RegionProfile
	Pages                []RegionPage
	Complete             bool
}

// RegionPage.Status is disabled, proposed (possibly empty), unavailable,
// failed (manual canvas retained), or render-error (no usable canvas).
type RegionPage struct {
	Page           int
	Status, Reason string
	Size           image.Point
	Canvas         *VisualLocator
	Proposals      []RegionProposal
}

// RegionProposal is a model suggestion in displayed pixels. Preserve the
// original separately from a reader's corrected VisualLocator.
type RegionProposal struct {
	Kind       string
	Label      int
	Confidence float32
	Pixels     image.Rectangle
	Source     VisualLocator
}

const (
	ppSize      = 480
	ppThreshold = .50
	regionWidth = 800
)

func ppProfile() *RegionProfile {
	return &RegionProfile{
		Provider: "ONNX Runtime CPU", RuntimeVersion: "1.30.0", RuntimeSHA256: ortDigest,
		Model: "stefanj0/PP-DocLayout-S-ONNX", Revision: "7e851b9e5ad66613d7318a3213ab3336ebe0a514", ModelSHA256: ppDigest,
		Transform: "pdfium-800-rgb-bilinear-480-chw-v1", Threshold: ppThreshold,
	}
}

// ReviewRegions inspects 1–64 consecutive physical pages, inclusively.
// An unavailable detector leaves manual canvases usable with ErrPartial.
// Cancellation or a source error invalidates the entire report.
func (d *Document) ReviewRegions(ctx context.Context, first, last int, opts RegionOptions) (RegionReport, error) {
	if ctx == nil {
		return RegionReport{}, errors.New("nil context")
	}
	if err := acquireSearchLock(ctx); err != nil {
		return RegionReport{}, err
	}
	defer lock.Unlock()
	if d.closed {
		return RegionReport{}, errors.New("document closed")
	}
	if first < 1 || last < first || last > int(native.pageCount(d.handle)) {
		return RegionReport{}, errors.New("invalid physical page range")
	}
	if last-first >= 64 {
		return RegionReport{}, ErrResourceLimit
	}
	if deviceToPage == nil {
		return RegionReport{}, ErrEngineUnavailable
	}
	if err := d.checkSource(); err != nil {
		return RegionReport{}, err
	}
	id, err := newRunID(rand.Reader)
	if err != nil {
		return RegionReport{}, err
	}
	report := RegionReport{RunID: id, Digest: d.digest, EngineDigest: engineDigest, First: first, Last: last, Complete: true}
	var session *ortSession
	if opts != (RegionOptions{}) {
		report.Profile = ppProfile()
		session, err = openORT(opts)
		if session != nil {
			defer session.close()
		}
	}
	rendered := 0
	for page := first; page <= last; page++ {
		if e := ctx.Err(); e != nil {
			return RegionReport{}, e
		}
		p, e := d.page(page)
		row := RegionPage{Page: page, Status: "render-error"}
		if e == nil {
			row = d.regionPage(ctx, p, page, session, err)
			native.closePage(p)
		} else if errors.Is(e, errPageLoad) {
			row.Reason = e.Error()
		} else {
			return RegionReport{}, e
		}
		if row.Status != "render-error" {
			rendered++
		}
		if row.Status != "disabled" && row.Status != "proposed" {
			report.Complete = false
		}
		report.Pages = append(report.Pages, row)
	}
	if err := d.checkSource(); err != nil {
		return RegionReport{}, err
	}
	if err := ctx.Err(); err != nil {
		return RegionReport{}, err
	}
	if rendered == 0 {
		return report, ErrAllPagesFailed
	}
	if !report.Complete {
		return report, ErrPartial
	}
	return report, nil
}

func (d *Document) regionPage(ctx context.Context, p uintptr, page int, s *ortSession, unavailable error) RegionPage {
	row := RegionPage{Page: page, Status: "render-error"}
	info, err := d.pageInfoFromPage(p, page)
	if err != nil {
		row.Reason = err.Error()
		return row
	}
	size, err := rasterSize(regionWidth, pageSize{Width: info.WidthPageUnits, Height: info.HeightPageUnits})
	if err != nil {
		row.Reason = err.Error()
		return row
	}
	im, err := pageImage(p, size)
	if err != nil {
		row.Reason = err.Error()
		return row
	}
	row.Size = size
	row.Canvas = &VisualLocator{Schema: visualLocatorSchema, Digest: d.digest, EngineDigest: engineDigest, Page: page, CropBox: info.Bounds, Rotation: info.Rotation, Region: info.Bounds}
	switch {
	case unavailable != nil:
		row.Status = "unavailable"
		row.Reason = unavailable.Error()
	case s == nil:
		row.Status = "disabled"
	default:
		row.Status = "failed"
		if ctx.Err() != nil {
			return row
		}
		detections, e := s.predict(ppInputs(im))
		if e != nil {
			row.Reason = e.Error()
			return row
		}
		frame := PageFrame{info: info, size: size}
		row.Proposals, e = frame.proposals(p, *row.Canvas, detections)
		if e != nil {
			row.Reason = e.Error()
			return row
		}
		row.Status = "proposed"
	}
	return row
}

// Rendered RGB is opaque and already upright. Use the actual height for
// scale_factor so that the graph returns coordinates in the original frame.
func ppInputs(im *image.RGBA) ([]float32, []float32) {
	dst := image.NewRGBA(image.Rect(0, 0, ppSize, ppSize))
	draw.BiLinear.Scale(dst, dst.Bounds(), im, im.Bounds(), draw.Src, nil)
	mean := [3]float32{.485, .456, .406}
	std := [3]float32{.229, .224, .225}
	const area = ppSize * ppSize
	rgb := make([]float32, 3*area)
	for c := range 3 {
		for i := range area {
			rgb[c*area+i] = (float32(dst.Pix[4*i+c])/255 - mean[c]) / std[c]
		}
	}
	return rgb, []float32{ppSize / float32(im.Bounds().Dy()), ppSize / float32(im.Bounds().Dx())}
}

func (f *PageFrame) proposals(p uintptr, canvas VisualLocator, rows [][6]float32) ([]RegionProposal, error) {
	out := []RegionProposal{}
	for _, r := range rows {
		for _, v := range r {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return nil, errors.New("nonfinite detection")
			}
		}
		if r[1] < 0 || r[1] > 1 || r[0] != float32(int(r[0])) {
			return nil, errors.New("invalid model label or score")
		}
		if r[1] < ppThreshold {
			continue
		}
		var kind string
		switch r[0] {
		case 8:
			kind = "table"
		case 1, 18:
			kind = "figure"
		default:
			continue
		}
		if r[2] >= r[4] || r[3] >= r[5] {
			return nil, errors.New("inverted detection")
		}
		edge := func(v float32, limit int) float64 { return max(0, min(float64(v), float64(limit))) }
		box := image.Rectangle{
			Min: image.Pt(int(math.Floor(edge(r[2], f.size.X))), int(math.Floor(edge(r[3], f.size.Y)))),
			Max: image.Pt(int(math.Ceil(edge(r[4], f.size.X))), int(math.Ceil(edge(r[5], f.size.Y)))),
		}
		loc := canvas
		var err error
		loc.Region, err = f.pixelRegion(p, box)
		if err != nil {
			return nil, err
		}
		out = append(out, RegionProposal{Kind: kind, Label: int(r[0]), Confidence: r[1], Pixels: box, Source: loc})
	}
	return out, nil
}
