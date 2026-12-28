//go:build windows

package documents

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ebitengine/purego"
	"golang.org/x/text/unicode/norm"
)

// EvidenceOptions applies to one physical page. OCR is opt-in. NFC compares
// whole canonical segments and always returns unmodified source text.
type EvidenceOptions struct {
	NFC bool
	// RTLWord also suggests a visually ordered, isolated Arabic word. It never rewrites the source.
	RTLWord bool
	OCR     *TesseractOptions
}

type EvidenceReport struct {
	Digest                      [32]byte
	Page                        int
	Info                        PageInfo
	PageKind, Query, NativeText string
	NFC, RTLWord, Complete      bool
	OCR                         OCRReport
	Hits                        []EvidenceHit
	Issues                      []PageIssue
	Warnings                    []string
}

// EvidenceHit uses either native PDF character indices or OCR word regions.
// An OCR prediction can never be reopened as a native text selection.
type EvidenceHit struct {
	Layer, Text string
	InferredRTL bool
	Source      *Locator       `json:",omitempty"`
	Region      *VisualLocator `json:",omitempty"`
	Words       []OCRWord      `json:",omitempty"`
}

// InspectEvidence inspects or searches one page in filtered source order.
// Empty query returns the layers for inspection. ErrPartial retains native
// results but never implies that an unsearched layer had no matches.
func (d *Document) InspectEvidence(ctx context.Context, page int, query string, opts EvidenceOptions) (EvidenceReport, error) {
	if ctx == nil {
		return EvidenceReport{}, errors.New("nil context")
	}
	if !utf8.ValidString(query) {
		return EvidenceReport{}, errors.New("expected UTF-8 query")
	}
	if query != "" {
		if err := validateSearchQuery(query); err != nil {
			return EvidenceReport{}, err
		}
	}
	if opts.RTLWord && !arabicWord(query) {
		return EvidenceReport{}, errors.New("RTL suggestion requires one unmarked Arabic word of 2 to 64 letters")
	}
	var r EvidenceReport
	r.RTLWord = opts.RTLWord
	r.Page, r.Query, r.Digest, r.NFC = page, query, d.digest, opts.NFC
	r.OCR.Status = "disabled"
	r.Warnings = []string{visibilityWarning, "Filtered PDF text may include an existing transcript. Check the original page for reading direction, signs and units."}
	raster, err := d.evidencePage(ctx, &r, opts.OCR != nil)
	if err != nil {
		return EvidenceReport{}, err
	}
	if opts.OCR != nil {
		r.OCR.Status = "failed"
		r.OCR.Profile.Languages = opts.OCR.Languages
		r.OCR.Profile.SingleBlock = opts.OCR.SingleBlock
		if len(r.Issues) > 0 {
			r.OCR.Reason = "unresolved native omissions prevent reliable layer separation"
		} else {
			err = r.recognize(ctx, raster, *opts.OCR)
			if err != nil {
				r.OCR.Status = "failed"
				r.OCR.Reason = err.Error()
			}
		}
	}
	if e := ctx.Err(); e != nil {
		return EvidenceReport{}, e
	}
	if err := acquireSearchLock(ctx); err != nil {
		return EvidenceReport{}, err
	}
	defer lock.Unlock()
	if d.closed {
		return EvidenceReport{}, errors.New("document closed")
	}
	if e := d.checkSource(); e != nil {
		return EvidenceReport{}, e
	}
	if e := ctx.Err(); e != nil {
		return EvidenceReport{}, e
	}
	r.Complete = len(r.Issues) == 0 && r.OCR.Status != "failed"
	if !r.Complete {
		r.Warnings = append(r.Warnings, "Incomplete evidence coverage. Inspect the original page.")
		return r, ErrPartial
	}
	return r, nil
}

func (d *Document) evidencePage(ctx context.Context, r *EvidenceReport, ocr bool) (*ocrRaster, error) {
	if err := acquireSearchLock(ctx); err != nil {
		return nil, err
	}
	defer lock.Unlock()
	p, err := d.page(r.Page)
	if err != nil {
		return nil, err
	}
	defer native.closePage(p)
	info, err := d.pageInfoFromPage(p, r.Page)
	if err != nil {
		return nil, err
	}
	r.Info = info
	data, err := inspectPage(ctx, p, info.Bounds)
	if err != nil {
		return nil, err
	}
	if len(data.text) > 200000 || len(data.unresolved) > 8192 {
		return nil, fmt.Errorf("%w: evidence page limit", ErrResourceLimit)
	}
	r.Issues = data.issues(r.Page, d.digest)
	r.NativeText = string(data.text)
	if data.omitted > 0 {
		r.Warnings = append(r.Warnings, "Some PDF text was filtered out. Omitted ranges cannot be searched.")
	}
	r.PageKind, err = evidenceKind(p, r.NativeText)
	if err != nil {
		return nil, err
	}
	if r.PageKind == "image-only" || r.PageKind == "no-text" {
		r.Warnings = append(r.Warnings, "No usable native text detected. The page may be blank or require image inspection.")
	}
	if strings.IndexFunc(r.NativeText, func(c rune) bool { return unicode.Is(unicode.Arabic, c) || unicode.Is(unicode.Bidi_Control, c) }) >= 0 {
		r.Warnings = append(r.Warnings, "Arabic or directional characters detected. Extraction order can differ from visual order. Source preserved without reordering or digit folding.")
	}
	if r.Query != "" {
		spans, e := evidenceMatches(r.NativeText, r.Query, r.NFC)
		if e != nil {
			return nil, e
		}
		literalCount := len(spans)
		if r.RTLWord {
			extra := rtlCandidates(data, r.Query, info.Rotation)
			if len(extra) > 0 {
				if len(spans)+len(extra) > 4096 {
					return nil, fmt.Errorf("%w: evidence match limit", ErrResourceLimit)
				}
				r.Warnings = append(r.Warnings, "InferredRTL marks possible visual-order spellings. Both spellings can be valid words. Inspect the source before use.")
				spans = append(spans, extra...)
			}
		}
		id, e := newRunID(rand.Reader)
		if e != nil {
			return nil, e
		}
		prov := LocatorProvenance{RequestedFirst: r.Page, RequestedLast: r.Page, DocumentPages: int(native.pageCount(d.handle)), RunID: id, Coverage: "complete",
			Engine: "PDFium", EngineVersion: knownEngineVersion(engineDigest), EngineDigest: engineDigest, Model: "none", Profile: extractionProfile,
			FilterRevision: filterRevision, TextLayer: "filtered", TextTransform: "exact Unicode; no normalization",
			GeometryTransform: "PDFium page units; bottom-left origin; effective bounds and rotation recorded", Authenticity: "unverified", Warnings: append([]string(nil), r.Warnings...)}
		if len(r.Issues) > 0 {
			prov.Coverage = "partial"
			prov.Warnings = append(prov.Warnings, incompleteWarning)
		}
		for i, span := range spans {
			if e := ctx.Err(); e != nil {
				return nil, e
			}
			loc, e := filteredSpanLocator(p, info, data, d.digest, span[0], span[1])
			if e != nil {
				return nil, e
			}
			prov.Visibility = loc.Visibility
			loc.Provenance = prov
			if i >= literalCount {
				loc.Provenance.Warnings = append(slices.Clone(prov.Warnings), "Selected via an inferred RTL spelling. Only the original PDF span is bound.")
			}
			r.Hits = append(r.Hits, EvidenceHit{Layer: "native", InferredRTL: i >= literalCount, Text: loc.Text, Source: &loc})
		}
	}
	if !ocr || len(r.Issues) > 0 {
		return nil, nil
	}
	raster, e := prepareOCR(ctx, p, info, data)
	if e != nil {
		r.OCR.Reason = e.Error()
		return nil, nil
	}
	return raster, nil
}

// Top-level object types describe page composition, not scan provenance.
func evidenceKind(p uintptr, text string) (string, error) {
	hasText := strings.IndexFunc(text, func(r rune) bool { return r != hiddenBoundary && !unicode.IsSpace(r) }) >= 0
	n := native.pageObjectCount(p)
	if n < 0 || n > 50000 {
		return "", fmt.Errorf("%w: page object count", ErrResourceLimit)
	}
	var kind func(uintptr) int32
	if _, err := dll.FindProc("FPDFPageObj_GetType"); err != nil {
		return "", errors.New("PDF object types unavailable")
	}
	purego.RegisterLibFunc(&kind, uintptr(dll.Handle), "FPDFPageObj_GetType")
	for i := int32(0); i < n; i++ {
		if obj := native.pageObject(p, i); obj != 0 && kind(obj) == 3 {
			if hasText {
				return "mixed", nil
			}
			return "image-only", nil
		}
	}
	if hasText {
		return "text", nil
	}
	return "no-text", nil
}

// Map normalized byte boundaries back to original rune boundaries. Refuse
// partial normalization segments. Do not normalize the saved locator.
func evidenceMatches(source, query string, nfc bool) ([][2]int, error) {
	if query == "" {
		return nil, nil
	}
	boundaries := make([]int, len(source)+1)
	if nfc {
		var it norm.Iter
		it.InitString(norm.NFC, source)
		var normalized strings.Builder
		boundaries = []int{0}
		pos := 0
		for !it.Done() {
			start := it.Pos()
			part := it.Next()
			pos += utf8.RuneCountInString(source[start:it.Pos()])
			normalized.Write(part)
			for range len(part) {
				boundaries = append(boundaries, -1)
			}
			boundaries[len(boundaries)-1] = pos
		}
		source = normalized.String()
		query = norm.NFC.String(query)
	} else {
		n := 0
		for j := range source {
			boundaries[j] = n
			n++
		}
		boundaries[len(source)] = n
	}
	var spans [][2]int
	total := 0
	for at := 0; at < len(source); {
		j := strings.Index(source[at:], query)
		if j < 0 {
			break
		}
		j += at
		a, b := boundaries[j], boundaries[j+len(query)]
		if a >= 0 && b > a {
			total += b - a
			if b-a > 10000 || total > 1<<20 || len(spans) >= 4096 {
				return nil, fmt.Errorf("%w: evidence match limit", ErrResourceLimit)
			}
			spans = append(spans, [2]int{a, b})
		}
		at = j + 1
	}
	return spans, nil
}

func arabicWord(q string) bool {
	n := utf8.RuneCountInString(q)
	return n >= 2 && n <= 64 && strings.IndexFunc(q, func(r rune) bool {
		return r < 0x621 || r > 0x6ff || r == 0x640 || !unicode.IsLetter(r) || !unicode.Is(unicode.Arabic, r)
	}) < 0
}

// Keep literal hits first. Try only whitespace-delimited runs whose glyphs
// progress left to right on one upright baseline. Never reverse a number,
// combining sequence, embedded script, phrase or the source locator.
func rtlCandidates(d inspectedPage, query string, rotation int) [][2]int {
	if rotation != 0 || !arabicWord(query) {
		return nil
	}
	q := []rune(query)
	slices.Reverse(q)
	if string(q) == query {
		return nil
	}
	var out [][2]int
	for i := 0; i+len(q) <= len(d.text); i++ {
		end := i + len(q)
		if i > 0 && !unicode.IsSpace(d.text[i-1]) || end < len(d.text) && !unicode.IsSpace(d.text[end]) || !slices.Equal(d.text[i:end], q) {
			continue
		}
		ok := true
		var prev Region
		for j, k := range d.indexes[i:end] {
			if k < 0 || k >= len(d.chars) {
				ok = false
				break
			}
			c := d.chars[k]
			b := c.box
			if b.Left >= b.Right || b.Bottom >= b.Top || j > 0 && (prev.Left+prev.Right >= b.Left+b.Right || prev.Top <= b.Bottom || prev.Bottom >= b.Top || b.Left-prev.Right > max(prev.Top-prev.Bottom, b.Top-b.Bottom)) {
				ok = false
				break
			}
			prev = b
		}
		if ok {
			out = append(out, [2]int{i, end})
		}
	}
	return out
}
