//go:build windows

package documents

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"strings"
)

// CitationReport describes a bounded scan of the filtered text layer.
// Complete describes processing, not recognition of every citation style.
type CitationReport struct {
	Digest      [32]byte
	Complete    bool
	Mentions    []CitationMention
	References  []CitationReference
	NoTextPages []int
	Failures    []PageFailure
	Issues      []PageIssue
	Warnings    []string
}

// CitationMention retains a distinct source location for each marker.
// Reference indexes References from one. Zero means no suggested link.
// Number is zero for unsupported groups, ranges and noncanonical labels.
type CitationMention struct {
	Number         int
	Source         Locator
	Status, Reason string
	Reference      int
}

// CitationReference locates the exact numbered opening line. A wrapped
// entry can continue beyond this span. No publication identity is inferred.
type CitationReference struct {
	Number int
	Source Locator
}

const citationWarning = "Citation links are suggestions. Check both pages and the continuation of the numbered entry. No publication is resolved."

type citationScan struct {
	CitationReport
	headings         int
	unsafeList       bool
	obscured         map[int]bool
	incompleteLabels map[int]bool
	styles           map[byte]bool
	budget           int
}

// Citations finds bracketed numeric markers and candidate bibliography
// openings in physical page and filtered character order. On ErrPartial
// inspect Issues and Failures. Incomplete scans never suggest links.
func (d *Document) Citations(ctx context.Context) (CitationReport, error) {
	if ctx == nil {
		return CitationReport{}, errors.New("nil context")
	}
	if err := acquireSearchLock(ctx); err != nil {
		return CitationReport{}, err
	}
	defer lock.Unlock()
	if d.closed {
		return CitationReport{}, errors.New("document closed")
	}
	pages := int(native.pageCount(d.handle))
	if pages > 500 {
		return CitationReport{}, fmt.Errorf("%w: citation page limit", ErrResourceLimit)
	}
	id, err := newRunID(rand.Reader)
	if err != nil {
		return CitationReport{}, err
	}
	scan := citationScan{budget: 500000, styles: make(map[byte]bool), obscured: make(map[int]bool), incompleteLabels: make(map[int]bool)}
	scan.Digest = d.digest
	scan.Warnings = []string{visibilityWarning, citationWarning}
	for page := 1; page <= pages; page++ {
		if err := ctx.Err(); err != nil {
			return CitationReport{}, err
		}
		p, err := d.page(page)
		if err == nil {
			m, r := len(scan.Mentions), len(scan.References)
			err = scan.readPage(ctx, d, p, page)
			if err != nil {
				scan.Mentions = scan.Mentions[:m]
				scan.References = scan.References[:r]
			}
			native.closePage(p)
		} else if !errors.Is(err, errPageLoad) {
			return CitationReport{}, err
		}
		if e := ctx.Err(); e != nil {
			return CitationReport{}, e
		}
		if err != nil {
			if errors.Is(err, ErrResourceLimit) {
				return CitationReport{}, err
			}
			scan.Failures = append(scan.Failures, PageFailure{page, err.Error()})
		}
	}
	scan.Complete = len(scan.Failures) == 0 && len(scan.Issues) == 0
	prov := LocatorProvenance{
		RequestedFirst: 1, RequestedLast: pages, DocumentPages: pages, RunID: id, Coverage: "complete",
		Engine: "PDFium", EngineVersion: knownEngineVersion(engineDigest), EngineDigest: engineDigest,
		Model: "none", Profile: extractionProfile, FilterRevision: filterRevision, TextLayer: "filtered", TextTransform: "exact Unicode; no normalization",
		GeometryTransform: "PDFium page units; bottom-left origin; effective bounds and rotation recorded",
		Authenticity:      "unverified",
	}
	if !scan.Complete {
		prov.Coverage = "partial"
		scan.Warnings = append(scan.Warnings, incompleteWarning)
	}
	if len(scan.NoTextPages) > 0 {
		scan.Warnings = append(scan.Warnings, "Pages without text may be blank or scanned. Links withheld.")
	}
	scan.resolve()
	attach := func(l *Locator) {
		l.Provenance = prov
		l.Provenance.Visibility = l.Visibility
		l.Provenance.Warnings = append([]string(nil), scan.Warnings...)
	}
	for i := range scan.Mentions {
		attach(&scan.Mentions[i].Source)
	}
	for i := range scan.References {
		attach(&scan.References[i].Source)
	}
	if err := ctx.Err(); err != nil {
		return CitationReport{}, err
	}
	err = d.checkSource()
	if e := ctx.Err(); e != nil {
		return CitationReport{}, e
	}
	if err != nil {
		return CitationReport{}, err
	}
	if len(scan.Failures) == pages {
		return scan.CitationReport, ErrAllPagesFailed
	}
	if !scan.Complete {
		return scan.CitationReport, ErrPartial
	}
	return scan.CitationReport, nil
}

func (s *citationScan) readPage(ctx context.Context, d *Document, p uintptr, page int) error {
	info, err := d.pageInfoFromPage(p, page)
	if err != nil {
		return err
	}
	data, err := inspectPage(ctx, p, info.Bounds)
	if err != nil {
		return err
	}
	if len(data.chars) == 0 || strings.TrimSpace(string(data.text)) == "" {
		s.NoTextPages = append(s.NoTextPages, page)
	}
	if len(s.Issues)+len(data.unresolved) > 10000 {
		return fmt.Errorf("%w: citation issue limit", ErrResourceLimit)
	}
	s.Issues = append(s.Issues, data.issues(page, d.digest)...)
	if len(data.text) > 200000 {
		return fmt.Errorf("%w: citation page text limit", ErrResourceLimit)
	}
	// No span crosses a line break or a hidden-content boundary.
	m0, r0 := len(s.Mentions), len(s.References)
	first := 0
	for i := 0; i <= len(data.text); i++ {
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if i < len(data.text) && data.text[i] != '\n' && data.text[i] != '\r' {
			continue
		}
		line := string(data.text[first:i])
		trimmed := strings.TrimSpace(line)
		if trimmed != "" {
			start := first + len([]rune(line[:strings.Index(line, trimmed)]))
			loc := func(a, b int) (Locator, error) {
				if b-a > 10000 || s.budget < b-a || len(s.Mentions)+len(s.References) >= 5000 {
					return Locator{}, fmt.Errorf("%w: citation span limit", ErrResourceLimit)
				}
				s.budget -= b - a
				return filteredSpanLocator(p, info, data, s.Digest, start+a, start+b)
			}
			if err := s.line(trimmed, loc); err != nil {
				return err
			}
		}
		first = i + 1
	}
	if m0 == len(s.Mentions) && r0 == len(s.References) {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	h := int(800*info.HeightPageUnits/info.WidthPageUnits + .5)
	pixels, err := bitmap(p, 800, h)
	if err != nil {
		return err
	}
	for j := m0; j < len(s.Mentions); j++ {
		m := &s.Mentions[j]
		if m.Reason == "" && !citationNumberPaint(p, h, pixels, data, m.Source) {
			m.Reason = "marker number lacks supporting ink"
		}
	}
	for _, r := range s.References[r0:] {
		if !citationNumberPaint(p, h, pixels, data, r.Source) {
			s.obscured[r.Number] = true
		}
	}
	return nil
}

// A blank digit box vetoes the link. Nearby ink cannot prove which glyph
// painted it, so even passing this check leaves visibility unverified.
func citationNumberPaint(p uintptr, h int, pixels []byte, data inspectedPage, loc Locator) bool {
	for _, idx := range loc.CharacterIndices {
		c := data.chars[idx]
		if c.r == '[' {
			continue
		}
		if c.r < '0' || c.r > '9' {
			break
		}
		var x, y, u, v int32
		b := c.box
		if pageToDevice(p, 0, 0, 800, int32(h), 0, b.Left, b.Top, &x, &y) == 0 || pageToDevice(p, 0, 0, 800, int32(h), 0, b.Right, b.Bottom, &u, &v) == 0 {
			return false
		}
		left, right := max(0, min(x, u)), min(800, max(x, u))
		top, bottom := max(0, min(y, v)), min(int32(h), max(y, v))
		if right-left > 256 || bottom-top > 256 {
			return false
		}
		ink := false
		for row := top; row < bottom && !ink; row++ {
			for col := left; col < right; col++ {
				k := (row*800 + col) * 4
				if min(pixels[k], pixels[k+1], pixels[k+2]) < 240 {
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

func filteredSpanLocator(p uintptr, info PageInfo, data inspectedPage, digest [32]byte, start, end int) (Locator, error) {
	indexes := append([]int(nil), data.indexes[start:end]...)
	box, vis, err := selectionGeometry(data, indexes)
	if err != nil {
		return Locator{}, err
	}
	h := int(800*info.HeightPageUnits/info.WidthPageUnits + .5)
	var x, y, u, v int32
	if h < 1 || h > 10000 || !validVisualRegion(box, info.Bounds) ||
		pageToDevice(p, 0, 0, 800, int32(h), 0, box.Left, box.Top, &x, &y) == 0 ||
		pageToDevice(p, 0, 0, 800, int32(h), 0, box.Right, box.Bottom, &u, &v) == 0 ||
		x == u || y == v || min(x, u) >= 800 || min(y, v) >= int32(h) || max(x, u) <= 0 || max(y, v) <= 0 {
		return Locator{}, errors.New("source highlight geometry unavailable")
	}
	before, after := data.selectionContext(start, end)
	return Locator{Digest: digest, Page: info.Page, Region: box, Text: string(data.text[start:end]), CropBox: info.Bounds, Rotation: info.Rotation, EngineDigest: engineDigest, FilterRevision: filterRevision, Visibility: vis, CharacterIndices: indexes, ContextBefore: before, ContextAfter: after}, nil
}
