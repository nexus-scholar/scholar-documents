//go:build windows

package documents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func openClipFixture(t *testing.T, data []byte) *Document {
	t.Helper()
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	path := filepath.Join(t.TempDir(), "clip.pdf")
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

// The translated Type3 font paints the first A inside the explicit clip even
// though PDFium reports its character box outside. Keep the second A fixed.
func TestRectClipTranslatedType3Omission(t *testing.T) {
	body := func(text string, x int) []byte {
		return reviewPDF([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
			"<< /Type /Font /Subtype /Type3 /FontBBox [-250 -250 850 950] /FontMatrix [0.001 0 0 0.001 0.25 0] /CharProcs << /A 6 0 R >> /Encoding << /Type /Encoding /Differences [65 /A] >> /FirstChar 65 /LastChar 65 /Widths [600] /Resources << >> >>",
			reviewStream(fmt.Sprintf("q 120 20 60 160 re W n BT /F1 70 Tf 1 0 0 1 %d 75 Tm (%s) Tj ET Q\n", x, text)),
			reviewStream("600 0 d0\n-250 0 700 700 re f\n"),
		})
	}
	source := body("AA", 80)
	with := openClipFixture(t, source)
	without := openClipFixture(t, body("A", 122))
	for _, width := range []int{800, 1600} {
		a := renderClipPage(t, with, 1, width)
		b := renderClipPage(t, without, 1, width)
		darker := 0
		for i := 0; i < len(a); i += 4 {
			if a[i] < b[i] {
				darker++
			}
		}
		t.Logf("width %d: %d darker pixels from first glyph", width, darker)
		if darker == 0 {
			t.Fatalf("first glyph did not paint at %d", width)
		}
	}
	r, err := with.Search("A")
	if !errors.Is(err, ErrPartial) || r.Complete || len(r.Pages) != 1 || len(r.Failures) != 0 || len(r.Matches) != 1 {
		t.Fatalf("expected one retained match and partial coverage, got %d matches, complete=%v err=%v", len(r.Matches), r.Complete, err)
	}
	want := PageIssue{Digest: sha256.Sum256(source), EngineDigest: engineDigest, FilterRevision: filterRevision, Page: 1, Start: 0, End: 1, Reason: clipOmission}
	if !slices.Equal(r.Issues, []PageIssue{want}) || len(r.NoTextPages) != 0 || r.Pages[0].Raw != "AA" || r.Pages[0].Visible != "\uFFFCA" {
		t.Fatalf("incorrect omission or v6 output: %+v %+v", r.Issues, r.Pages)
	}
	loc := r.Matches[0]
	if r.Run.Coverage != "partial" || loc.Provenance.Coverage != "partial" || loc.Visibility != "uncertain" || !slices.Equal(loc.CharacterIndices, []int{1}) || loc.ContextBefore != "" {
		t.Fatalf("retained occurrence lost its identity: %+v", loc)
	}
	if _, err := Reopen(with.path, loc); err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{800, 1600} {
		if _, err := with.RenderHighlightAtWidth(loc, width); err != nil {
			t.Fatal(err)
		}
	}
	legacy := loc
	legacy.Provenance = LocatorProvenance{}
	legacy.ContextBefore = string(hiddenBoundary)
	if _, err := Reopen(with.path, legacy); err == nil || !strings.Contains(err.Error(), "unresolved clip omission") {
		t.Fatalf("legacy context crossing omission: %v", err)
	}
	bad := loc
	bad.CharacterIndices = []int{0}
	if _, err := with.RenderHighlight(bad); err == nil || !strings.Contains(err.Error(), "unresolved clip omission") {
		t.Fatalf("omitted glyph selected: %v", err)
	}
	bad = loc
	bad.Provenance.Coverage = "complete"
	if _, err := Reopen(with.path, bad); err == nil {
		t.Fatal("accepted complete coverage for a clipped context")
	}
}

func TestClipIssuesPreserveOtherMatchesAndSeparateFailures(t *testing.T) {
	data := bytes.Replace(fixturePDF(), []byte("20 20 40 20 re"), []byte("99 75 49 20 re"), 1)
	d := openClipFixture(t, data)
	load := native.loadPage
	defer func() { native.loadPage = load }()
	native.loadPage = func(h uintptr, index int32) uintptr {
		if index == 1 {
			return 0
		}
		return load(h, index)
	}
	r, err := d.Search("stable result")
	native.loadPage = load
	if !errors.Is(err, ErrPartial) || r.Complete || len(r.Pages) != 2 || len(r.Matches) != 2 || len(r.Failures) != 1 || r.Failures[0].Page != 2 || !slices.Equal(r.NoTextPages, []int{1}) {
		t.Fatalf("mixed coverage: %+v %v", r, err)
	}
	if len(r.Issues) == 0 || r.Run.Coverage != "partial" {
		t.Fatalf("missing omissions: %+v", r)
	}
	raw := []rune(r.Pages[1].Raw)
	last := r.Issues[len(r.Issues)-1]
	if last.Page != 3 || last.End != len(raw) || last.End-last.Start < 3 || !strings.HasSuffix(string(raw[last.Start:last.End]), "999") {
		t.Fatalf("suffix not covered: %+v %q", r.Issues, raw)
	}
	for _, m := range r.Matches {
		if m.Visibility != "not-verified" || m.Provenance.Coverage != "partial" || m.Page != 3 || !slices.Contains(m.Provenance.Warnings, incompleteWarning) {
			t.Fatalf("unaffected passage lost run provenance: %+v", m)
		}
		if _, err := Reopen(d.path, m); err != nil {
			t.Fatal(err)
		}
	}
	legacy := r.Matches[0]
	legacy.Provenance.Coverage = "complete"
	legacy.Provenance.Warnings = []string{visibilityWarning}
	if _, err := Reopen(d.path, legacy); err != nil {
		t.Fatalf("unaffected legacy v6 passage: %v", err)
	}
	if err := os.WriteFile(d.path, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Reopen(d.path, legacy); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("changed source: %v", err)
	}
}

func TestRectClipSubstitutedFontDoesNotReportFalseAbsence(t *testing.T) {
	body := func(glyph string) []byte {
		return reviewPDF([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
			"<< /Type /Font /Subtype /Type1 /BaseFont /Generic-Symbol-BoldItalic /FontDescriptor 6 0 R >>",
			reviewStream("q 111 20 69 160 re W n BT /F1 70 Tf 80 75 Td (" + glyph + ") Tj ET Q\n"),
			"<< /Type /FontDescriptor /FontName /Generic-Symbol-BoldItalic /Flags 96 /FontBBox [-400 -400 1500 1500] /ItalicAngle -20 /Ascent 900 /Descent -200 /CapHeight 700 /StemV 300 /FontWeight 900 >>",
		})
	}
	d := openClipFixture(t, body("f"))
	empty := openClipFixture(t, body(""))
	for _, width := range []int{800, 1600} {
		if bytes.Equal(renderClipPage(t, d, 1, width), renderClipPage(t, empty, 1, width)) {
			t.Fatalf("substituted glyph did not paint at %d", width)
		}
	}
	r, err := d.Search("f")
	// Different substitute metrics may put the character box inside the clip.
	if err == nil && len(r.Matches) == 1 && r.Matches[0].Visibility == "uncertain" {
		return
	}
	if !errors.Is(err, ErrPartial) || len(r.Matches) != 0 || len(r.Issues) != 1 || r.Issues[0].Start != 0 || r.Issues[0].End != 1 || len(r.NoTextPages) != 0 {
		t.Fatalf("substituted glyph lost silently or promoted: %+v %v", r, err)
	}
}

func renderClipPage(t *testing.T, d *Document, page, width int) []byte {
	t.Helper()
	im, err := d.render(page, nil, width)
	if err != nil {
		t.Fatal(err)
	}
	return im.(*image.RGBA).Pix
}

func TestClipOmissionCancellationDiscardsIssues(t *testing.T) {
	// Put the ambiguous page first, then cancel as the next page opens.
	data := bytes.Replace(fixturePDF(), []byte("20 20 40 20 re"), []byte("99 75 49 20 re"), 1)
	data = bytes.Replace(data, []byte("/Kids [3 0 R 4 0 R 5 0 R]"), []byte("/Kids [5 0 R 4 0 R 3 0 R]"), 1)
	d := openClipFixture(t, data)
	if r, err := d.SearchPages("hidden", 1, 1); !errors.Is(err, ErrPartial) || len(r.Issues) == 0 || len(r.Matches) != 1 {
		t.Fatalf("fixture missing issue: %+v %v", r, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	load := native.loadPage
	defer func() { native.loadPage = load }()
	native.loadPage = func(h uintptr, index int32) uintptr {
		if index == 1 {
			cancel()
		}
		return load(h, index)
	}
	r, err := d.SearchContext(ctx, "hidden")
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(r, SearchResult{}) {
		t.Fatalf("cancellation published a partial result: %+v %v", r, err)
	}
}

func TestClipSuffixDoesNotJoinSurroundingText(t *testing.T) {
	// The clip ends at x=148, well before the final digits. Removing only
	// those digits keeps the same page and the same painted prefix.
	body := func(line string) []byte {
		stream := "q 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (" + line + ") Tj ET Q\nBT /F1 14 Tf 40 40 Td (end) Tj ET\n"
		return fixturePDFWithStream(false, "20 20 280 280", stream)
	}
	full := openClipFixture(t, body("hidden marker 999"))
	noDigits := openClipFixture(t, body("hidden marker "))
	noPrefix := openClipFixture(t, body(""))
	r, err := full.SearchPages("hidden", 3, 3)
	if !errors.Is(err, ErrPartial) || len(r.Matches) != 1 || len(r.Issues) == 0 {
		t.Fatalf("prefix unavailable: %+v %v", r, err)
	}
	loc := r.Matches[0]
	if loc.Visibility != "uncertain" || loc.Rotation != 90 || loc.CropBox != (Region{20, 20, 280, 280}) || loc.ContextAfter == "" || strings.ContainsRune(loc.ContextAfter, hiddenBoundary) {
		t.Fatalf("incorrect prefix context: %+v", loc)
	}
	for _, width := range []int{800, 1600} {
		all := renderClipPage(t, full, 3, width)
		if !bytes.Equal(all, renderClipPage(t, noDigits, 3, width)) || bytes.Equal(all, renderClipPage(t, noPrefix, 3, width)) {
			t.Fatalf("expected visible prefix and clipped digits at width %d", width)
		}
		h, err := full.RenderHighlightAtWidth(loc, width)
		if err != nil {
			t.Fatal(err)
		}
		// The rotated crop places the baseline at (80-20)/260 of page
		// width. The highlight's red left edge should be close to it.
		x := width
		pix := h.(*image.RGBA).Pix
		for i := 0; i < len(pix); i += 4 {
			if pix[i] == 255 && pix[i+1] == 0 && pix[i+2] == 0 {
				x = min(x, i/4%width)
			}
		}
		if x < width*21/100 || x > width*25/100 {
			t.Fatalf("unexpected highlight edge %d at width %d", x, width)
		}
	}
	filtered := r.Pages[0].Visible
	joined := strings.ReplaceAll(filtered, string(hiddenBoundary), "")
	if joined == filtered || !strings.Contains(joined, "end") {
		t.Fatalf("fixture has no internal boundary: %q", filtered)
	}
	for _, query := range []string{"999", "hidden marker 999", joined} {
		miss, err := full.SearchPages(query, 3, 3)
		if !errors.Is(err, ErrPartial) || len(miss.Matches) != 0 || !slices.Equal(miss.Issues, r.Issues) {
			t.Fatalf("query %q: %+v %v", query, miss, err)
		}
	}
	bad := loc
	bad.ContextAfter = ""
	if _, err := Reopen(full.path, bad); err == nil {
		t.Fatal("arbitrarily shortened context accepted")
	}
	bad.ContextAfter = strings.TrimPrefix(filtered, "hidden")
	if _, err := Reopen(full.path, bad); err == nil || !strings.Contains(err.Error(), "unresolved clip omission") {
		t.Fatalf("legacy context crossing omission: %v", err)
	}
}
