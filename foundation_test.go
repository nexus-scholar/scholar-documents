package documents

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// fixturePDF is generated from this test and contains no third-party content.
// Physical page 2 is blank. Page 3 is cropped and rotated. Its visible phrase
// occurs at two deliberately different positions; a third is clipped away.
func fixturePDF() []byte {
	return fixturePDFWithInheritedBounds(false)
}

func fixturePDFWithInheritedBounds(inherited bool) []byte {
	return fixturePDFWithBounds(inherited, "20 20 280 280")
}

func fixturePDFWithBounds(inherited bool, crop string) []byte {
	stream := "BT /F1 14 Tf 40 200 Td (stable result 42.75 mg) Tj ET\nBT /F1 14 Tf 40 130 Td (stable result 42.75 mg) Tj ET\nq 20 20 40 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n"
	return fixturePDFWithStream(inherited, crop, stream)
}

func fixturePDFWithStream(inherited bool, crop, stream string) []byte {
	imageStream := "q 100 0 0 100 80 80 cm /Im1 Do Q\n"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << /XObject << /Im1 9 0 R >> >> /Contents 7 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /CropBox [20 20 280 280] /Rotate 90 /Resources << /Font << /F1 6 0 R >> /XObject << /Im1 9 0 R >> >> /Contents 8 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(imageStream), imageStream),
		fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream),
		"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length 3 >>\nstream\nabc\nendstream",
	}
	objects[4] = strings.Replace(objects[4], "/CropBox [20 20 280 280]", "/CropBox ["+crop+"]", 1)
	if inherited {
		objects[1] = strings.Replace(objects[1], "/Type /Pages", "/Type /Pages /MediaBox [0 0 300 300]", 1)
		for _, i := range []int{2, 3, 4} {
			objects[i] = strings.Replace(objects[i], "/MediaBox [0 0 300 300] ", "", 1)
		}
	}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, n := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), xref)
	return b.Bytes()
}

func TestEffectiveBoundsIntersectMediaAndCrop(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "intersection.pdf")
	if err := os.WriteFile(p, fixturePDFWithBounds(true, "-20 -30 320 330"), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	res, err := doc.Search("stable result 42.75 mg")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Matches) != 2 {
		t.Fatalf("matches: %d", len(res.Matches))
	}
	if got := res.Matches[1].CropBox; got != (Region{0, 0, 300, 300}) {
		t.Fatalf("effective page bounds: %+v", got)
	}
	if _, err = Reopen(p, res.Matches[1]); err != nil {
		t.Fatal(err)
	}
}

func TestInheritedBoundsSearchAndReopen(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "inherited.pdf")
	if err := os.WriteFile(p, fixturePDFWithInheritedBounds(true), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	if _, err = doc.Render(1); err != nil {
		t.Fatal(err)
	}
	res, err := doc.Search("stable result 42.75 mg")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Matches) != 2 {
		t.Fatalf("matches: %d", len(res.Matches))
	}
	loc := res.Matches[1]
	if loc.CropBox != (Region{20, 20, 280, 280}) || loc.Rotation != 90 {
		t.Fatalf("effective geometry: %+v", loc)
	}
	doc.Close()
	if _, err = Reopen(p, loc); err != nil {
		t.Fatal(err)
	}
}

func TestLocatorValidationDoesNotScanUnrelatedPages(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "scope.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	res, err := doc.Search("stable result 42.75 mg")
	if err != nil {
		t.Fatal(err)
	}
	loc := res.Matches[1]
	original := native.loadPage
	native.loadPage = func(h uintptr, index int32) uintptr {
		if index == 0 {
			return 0
		}
		return original(h, index)
	}
	defer func() { native.loadPage = original }()
	if _, err = doc.Search(loc.Text); err == nil {
		t.Fatal("expected unrelated page search to fail")
	}
	if _, err = Reopen(p, loc); err != nil {
		t.Fatalf("reopen consulted another page: %v", err)
	}
	if _, err = doc.RenderHighlight(loc); err != nil {
		t.Fatalf("highlight consulted another page: %v", err)
	}
	invalid := loc
	invalid.Page = 0
	if _, err = doc.RenderHighlight(invalid); err == nil || !strings.Contains(err.Error(), "invalid saved locator") {
		t.Fatalf("invalid page was not rejected before searching: %v", err)
	}
}

func TestDirectReopenUsesSavedRangeWithoutSearch(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "direct.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	result, err := doc.Search("stable result 42.75 mg")
	if err != nil || len(result.Matches) != 2 {
		t.Fatalf("fixture: %v", err)
	}
	loc := result.Matches[1]
	if len(loc.CharacterIndices) != len([]rune(loc.Text)) {
		t.Fatal("selection range missing")
	}
	if loc.ContextBefore == "" && loc.ContextAfter == "" {
		t.Fatal("surrounding context missing")
	}
	doc.Close()
	searches := searchInvocations.Load()
	got, err := Reopen(p, loc)
	if err != nil {
		t.Fatal(err)
	}
	doc, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	for _, width := range []int{800, 1600} {
		im, e := doc.RenderHighlightAtWidth(got, width)
		if e != nil {
			t.Fatal(e)
		}
		if im.Bounds().Dx() != width {
			t.Fatalf("width: %d", im.Bounds().Dx())
		}
		left, right := width, -1
		for y := im.Bounds().Min.Y; y < im.Bounds().Max.Y; y++ {
			for x := 0; x < width; x++ {
				r, g, b, _ := im.At(x, y).RGBA()
				if r == 65535 && g == 0 && b == 0 {
					left = min(left, x)
					right = max(right, x)
				}
			}
		}
		center := (left + right) / 2
		// Fixture's second authored line at y=130 appears near 42% of the
		// rotated crop width. This expectation does not use extracted geometry.
		if right < 0 || center < width*37/100 || center > width*48/100 {
			t.Fatalf("highlight at width %d is in wrong region", width)
		}
	}
	if searchInvocations.Load() != searches {
		t.Fatal("reopen ran passage search")
	}
	bad := loc
	bad.CharacterIndices = append([]int(nil), loc.CharacterIndices...)
	bad.CharacterIndices[0]++
	if _, err = Reopen(p, bad); err == nil {
		t.Fatal("tampered range accepted")
	}
	bad = loc
	bad.ContextBefore += "x"
	if _, err = Reopen(p, bad); err == nil {
		t.Fatal("tampered context accepted")
	}
	bad = loc
	bad.HistoricalOrdinal = 999
	if _, err = Reopen(p, bad); err != nil {
		t.Fatalf("historical ordinal must not determine identity: %v", err)
	}
	other := result.Matches[0]
	other.HistoricalOrdinal = loc.HistoricalOrdinal
	checked, err := Reopen(p, other)
	if err != nil || checked.Region != result.Matches[0].Region {
		t.Fatal("ordinal overrode the saved page range")
	}
	for name, mutate := range map[string]func(*Locator){
		"after context": func(l *Locator) { l.ContextAfter += "x" },
		"page":          func(l *Locator) { l.Page = 1 },
		"crop":          func(l *Locator) { l.CropBox.Left++ },
		"rotation":      func(l *Locator) { l.Rotation = 0 },
		"engine":        func(l *Locator) { l.EngineDigest[0] ^= 1 },
		"filter":        func(l *Locator) { l.FilterRevision += "-old" },
	} {
		t.Run("reject "+name, func(t *testing.T) {
			bad := loc
			mutate(&bad)
			if _, e := Reopen(p, bad); e == nil {
				t.Fatal("tampered locator accepted")
			}
		})
	}
}

func TestDirectReopenAfterProcessRestart(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	if pdf := os.Getenv("DOC_A1_CHILD_PDF"); pdf != "" {
		b, err := os.ReadFile(os.Getenv("DOC_A1_CHILD_LOCATOR"))
		if err != nil {
			t.Fatal(err)
		}
		var loc Locator
		if err = json.Unmarshal(b, &loc); err != nil {
			t.Fatal(err)
		}
		before := searchInvocations.Load()
		got, err := Reopen(pdf, loc)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := Open(pdf)
		if err != nil {
			t.Fatal(err)
		}
		defer doc.Close()
		for _, width := range []int{800, 1600} {
			im, e := doc.RenderHighlightAtWidth(got, width)
			if e != nil {
				t.Fatal(e)
			}
			left, right := width, -1
			for y := 0; y < im.Bounds().Dy(); y++ {
				for x := 0; x < width; x++ {
					r, g, b, _ := im.At(x, y).RGBA()
					if r == 65535 && g == 0 && b == 0 {
						left = min(left, x)
						right = max(right, x)
					}
				}
			}
			center := (left + right) / 2
			if right < 0 || center < width*37/100 || center > width*48/100 {
				t.Fatalf("fresh-process highlight at width %d is in wrong region", width)
			}
		}
		if searchInvocations.Load() != before {
			t.Fatal("fresh process invoked passage search")
		}
		return
	}
	dir := t.TempDir()
	pdf := filepath.Join(dir, "restart.pdf")
	locPath := filepath.Join(dir, "locator.json")
	if err := os.WriteFile(pdf, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(pdf)
	if err != nil {
		t.Fatal(err)
	}
	result, err := doc.Search("stable result 42.75 mg")
	if err != nil || len(result.Matches) != 2 {
		doc.Close()
		t.Fatalf("fixture: %v", err)
	}
	loc := result.Matches[1]
	doc.Close()
	if loc.Region.Bottom < 125 || loc.Region.Bottom > 145 {
		t.Fatal("wrong second occurrence")
	}
	b, err := json.Marshal(loc)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(locPath, b, 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestDirectReopenAfterProcessRestart$")
	cmd.Env = append(os.Environ(), "DOC_A1_CHILD_PDF="+pdf, "DOC_A1_CHILD_LOCATOR="+locPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fresh process: %v\n%s", err, out)
	}
}

func TestVisibleSecondOccurrenceReopens(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("set SCHOLAR_PDFIUM_DLL to a pinned native PDFium DLL")
	}
	p := filepath.Join(t.TempDir(), "fixture Ω.pdf")
	original := fixturePDF()
	if name := os.Getenv("DOC_TEST_PDF"); name != "" {
		if err := os.WriteFile(name, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(p, original, 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if doc.PageCount() != 3 {
		t.Fatalf("physical pages: %d", doc.PageCount())
	}
	result, err := doc.Search("stable result 42.75 mg")
	if err != nil {
		t.Fatal(err)
	}
	matches := result.Matches
	if len(result.NoTextPages) != 2 || result.NoTextPages[0] != 1 || result.NoTextPages[1] != 2 {
		t.Fatalf("no-text coverage: %v", result.NoTextPages)
	}
	if len(matches) != 2 || matches[0].Page != 3 || matches[1].Page != 3 {
		t.Fatalf("matches: %+v", matches)
	}
	if matches[0].Region == matches[1].Region {
		t.Fatal("different occurrences have identical geometry")
	}
	// The second authored line is at PDF y=130. This expectation is derived
	// from the fixture, independent of PDFium's extraction order.
	if matches[1].Region.Bottom < 125 || matches[1].Region.Bottom > 145 {
		t.Fatalf("second authored occurrence on wrong region: %+v", matches[1].Region)
	}
	hidden, err := doc.Search("hidden marker 999")
	if err != nil || len(hidden.Matches) != 0 {
		t.Fatalf("hidden search returned %v, %v", hidden, err)
	}
	if _, err := doc.Render(3); err != nil {
		t.Fatal(err)
	}
	for _, page := range []int{1, 2} {
		if _, err := doc.Render(page); err != nil {
			t.Fatalf("render page %d: %v", page, err)
		}
	}
	locator := matches[1]
	if locator.Rotation != 90 || locator.CropBox != (Region{20, 20, 280, 280}) || locator.FilterRevision == "" {
		t.Fatalf("page provenance: %+v", locator)
	}
	if err := doc.Close(); err != nil {
		t.Fatal(err)
	}
	resolved, err := Reopen(p, locator)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Region != locator.Region || resolved.Page != 3 || resolved.Digest != sha256.Sum256(original) {
		t.Fatal("locator changed")
	}
	for name, mutate := range map[string]func(*Locator){
		"text":       func(l *Locator) { l.Text = "never printed" },
		"region":     func(l *Locator) { l.Region = matches[0].Region },
		"visibility": func(l *Locator) { l.Visibility = "verified" },
	} {
		t.Run("reject forged "+name, func(t *testing.T) {
			bad := locator
			mutate(&bad)
			if _, err := Reopen(p, bad); err == nil {
				t.Fatal("accepted inconsistent locator")
			}
			d, e := Open(p)
			if e != nil {
				t.Fatal(e)
			}
			defer d.Close()
			if _, e = d.RenderHighlight(bad); e == nil {
				t.Fatal("direct highlight accepted inconsistent locator")
			}
		})
	}
	wrongProfile := locator
	wrongProfile.FilterRevision = "obsolete"
	if _, err := Reopen(p, wrongProfile); err == nil {
		t.Fatal("accepted different filter revision")
	}
	doc, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	highlight, err := doc.RenderHighlight(resolved)
	if err != nil {
		t.Fatal(err)
	}
	if name := os.Getenv("DOC_TEST_IMAGE"); name != "" {
		f, e := os.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if e = png.Encode(f, highlight); e != nil {
			t.Fatal(e)
		}
		f.Close()
	}
	doc.Close()
	if err := os.WriteFile(p, append(original, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Reopen(p, locator); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("changed bytes: %v", err)
	}
}

func TestPartiallyClippedVisiblePrefixIsUncertain(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "clip.pdf")
	data := bytes.Replace(fixturePDF(), []byte("20 20 40 20 re"), []byte("99 75 49 20 re"), 1)
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	prefix, err := doc.Search("hidden")
	if err != nil || len(prefix.Matches) != 1 {
		t.Fatalf("visible prefix unavailable: %v", err)
	}
	for _, m := range prefix.Matches {
		if m.Visibility != "uncertain" {
			t.Fatal("partially clipped object silently treated as verified")
		}
		reopened, e := Reopen(p, m)
		if e != nil {
			t.Fatalf("uncertain match unavailable: %v", e)
		}
		if reopened.Visibility != "uncertain" {
			t.Fatal("uncertain visibility was promoted")
		}
		forged := m
		forged.Visibility = "not-verified"
		if _, e = Reopen(p, forged); e == nil {
			t.Fatal("altered visibility accepted")
		}
	}
}

func TestRectangularPartialClipExcludesInvisibleSuffix(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "partial.pdf")
	data := bytes.Replace(fixturePDF(), []byte("20 20 40 20 re"), []byte("99 75 49 20 re"), 1)
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	visible, err := doc.Search("hidden")
	if err != nil || len(visible.Matches) != 1 {
		t.Fatalf("visible prefix: %v", err)
	}
	invisible, err := doc.Search("999")
	if err != nil {
		t.Fatal(err)
	}
	if len(invisible.Matches) != 0 {
		t.Fatalf("fully clipped suffix returned %d matches", len(invisible.Matches))
	}
	if !strings.Contains(invisible.Pages[2].Raw, "999") {
		t.Fatal("raw text did not retain clipped suffix")
	}
	if !strings.ContainsRune(invisible.Pages[2].Visible, hiddenBoundary) {
		t.Fatal("missing boundary at removed text")
	}
	if _, err := doc.Search(string(hiddenBoundary)); err == nil {
		t.Fatal("reserved boundary accepted as a search query")
	}
	if _, err := Reopen(p, visible.Matches[0]); err != nil {
		t.Fatalf("visible prefix did not reopen: %v", err)
	}
}

func TestStrokedGlyphOutsideCharacterBoxIsRetained(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	stream := "q 30 70 70 30 re W n 12 w BT /F1 14 Tf 1 Tr 102 80 Td (H) Tj ET Q\n"
	p := filepath.Join(t.TempDir(), "stroke.pdf")
	if err := os.WriteFile(p, fixturePDFWithStream(false, "20 20 280 280", stream), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	page := native.loadPage(doc.handle, 2)
	if page == 0 {
		t.Fatal("page unavailable")
	}
	defer native.closePage(page)
	textPage := native.loadText(page)
	if textPage == 0 {
		t.Fatal("text unavailable")
	}
	defer native.closeText(textPage)
	object := native.textObject(textPage, 0)
	if object == 0 {
		t.Fatal("text object unavailable")
	}
	for _, size := range []int{800, 1600} {
		before, e := bitmap(page, size, size)
		if e != nil {
			t.Fatal(e)
		}
		if native.setActive(object, 0) == 0 {
			t.Fatal("disable failed")
		}
		after, e := bitmap(page, size, size)
		restored := native.setActive(object, 1)
		if e != nil || restored == 0 {
			t.Fatal("render or restoration failed")
		}
		if bytes.Equal(before, after) {
			t.Fatalf("stroke did not paint at %d", size)
		}
	}
	r, err := doc.Search("H")
	if err != nil || len(r.Matches) != 1 || r.Matches[0].Visibility != "uncertain" {
		t.Fatalf("visible stroked glyph was lost or promoted: matches=%d err=%v", len(r.Matches), err)
	}
}

func TestTransformedRectangularClips(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	for name, matrix := range map[string]string{"translated": "1 0 0 1 20 10", "scaled": "1.5 0 0 1.5 -30 -20", "rotated": "0 1 -1 0 250 0"} {
		t.Run(name, func(t *testing.T) {
			stream := "BT /F1 14 Tf 40 200 Td (stable result 42.75 mg) Tj ET\nq " + matrix + " cm 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n"
			p := filepath.Join(t.TempDir(), "transform.pdf")
			if err := os.WriteFile(p, fixturePDFWithStream(false, "20 20 280 280", stream), 0600); err != nil {
				t.Fatal(err)
			}
			doc, err := Open(p)
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()
			prefix, err := doc.Search("hidden")
			if err != nil || len(prefix.Matches) != 1 {
				t.Fatalf("visible prefix: %v", err)
			}
			suffix, err := doc.Search("999")
			if err != nil || len(suffix.Matches) != 0 {
				t.Fatalf("clipped suffix: %v", err)
			}
			if _, err = Reopen(p, prefix.Matches[0]); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestShearedClipRemainsUncertain(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	stream := "q 1 0.25 0 1 0 0 cm 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n"
	p := filepath.Join(t.TempDir(), "sheared.pdf")
	if err := os.WriteFile(p, fixturePDFWithStream(false, "20 20 280 280", stream), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	result, err := doc.Search("999")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Matches) != 1 || result.Matches[0].Visibility != "uncertain" {
		t.Fatal("sheared clip must remain uncertain")
	}
}

func TestUnsupportedClipRetainsUncertainty(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	stream := "BT /F1 14 Tf 40 200 Td (stable result 42.75 mg) Tj ET\nq 99 75 m 148 75 l 148 95 l 120 95 l 99 90 l h W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n"
	p := filepath.Join(t.TempDir(), "polygon.pdf")
	if err := os.WriteFile(p, fixturePDFWithStream(false, "20 20 280 280", stream), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	suffix, err := doc.Search("999")
	if err != nil || len(suffix.Matches) != 1 {
		t.Fatalf("unresolved clipped suffix: %v", err)
	}
	if suffix.Matches[0].Visibility != "uncertain" {
		t.Fatal("unsupported clip was not marked uncertain")
	}
}

func TestNestedFormClipRemainsUncertain(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	form := "q 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n"
	content := "q 1 0 0 1 20 10 cm /Fm1 Do Q\n"
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << /XObject << /Fm1 4 0 R >> >> /Contents 6 0 R >>", fmt.Sprintf("<< /Type /XObject /Subtype /Form /BBox [0 0 300 300] /Resources << /Font << /F1 5 0 R >> >> /Length %d >>\nstream\n%sendstream", len(form), form), "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(content), content)}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, n := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), x)
	p := filepath.Join(t.TempDir(), "form.pdf")
	if err := os.WriteFile(p, b.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	suffix, err := doc.Search("999")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range suffix.Matches {
		if m.Visibility != "uncertain" {
			t.Fatal("nested form text was not marked uncertain")
		}
	}
	if len(suffix.Matches) != 1 {
		t.Fatalf("nested form should be retained for review, got %d", len(suffix.Matches))
	}
}

func TestInvisibleLayerPreservesRawAndReportsOmission(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	stream := "q 100 0 0 100 80 80 cm /Im1 Do Q\nBT /F1 14 Tf 40 200 Td (visible control) Tj ET\nBT /F1 14 Tf 40 100 Td 3 Tr (image-layer-token) Tj ET\n"
	p := filepath.Join(t.TempDir(), "mixed.pdf")
	if err := os.WriteFile(p, fixturePDFWithStream(false, "20 20 280 280", stream), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	control, err := doc.Search("visible control")
	if err != nil || len(control.Matches) != 1 {
		t.Fatalf("visible control: %v", err)
	}
	result, err := doc.Search("image-layer-token")
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Matches) != 0 {
		t.Fatal("invisible text found in filtered search")
	}
	if !strings.Contains(result.Pages[2].Raw, "image-layer-token") {
		t.Fatal("raw layer was lost")
	}
	if !strings.Contains(strings.Join(result.Warnings, " "), "Page 3:") || !strings.Contains(strings.Join(result.Warnings, " "), "OCR") {
		t.Fatal("missing page-specific omission warning")
	}
}

func TestOpaqueOverlayDoesNotCreateVerifiedClaim(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	stream := "BT /F1 14 Tf 40 100 Td (obsolete 999) Tj ET\nq 1 1 1 rg 30 90 180 30 re f Q\nBT /F1 14 Tf 40 100 Td (current 111) Tj ET\n"
	p := filepath.Join(t.TempDir(), "overlay.pdf")
	if err := os.WriteFile(p, fixturePDFWithStream(false, "20 20 280 280", stream), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	control, err := doc.Search("current 111")
	if err != nil || len(control.Matches) != 1 {
		t.Fatalf("visible replacement: %v", err)
	}
	hidden, err := doc.Search("obsolete 999")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(hidden.Pages[2].Raw, "obsolete 999") {
		t.Fatal("missing raw text")
	}
	if len(hidden.Matches) != 1 {
		t.Fatalf("overlay limitation changed: %d matches", len(hidden.Matches))
	}
	if !strings.Contains(strings.Join(hidden.Warnings, " "), "overlapping") {
		t.Fatal("missing overlay uncertainty warning")
	}
	for _, m := range hidden.Matches {
		if m.Visibility == "verified" {
			t.Fatal("overlaid content claimed verified")
		}
	}
}

func TestOversizedReplacement(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "large.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	res, err := d.Search("stable result 42.75 mg")
	if err != nil || len(res.Matches) != 2 {
		t.Fatalf("fixture %v", err)
	}
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate((256 << 20) + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err = Open(p); err == nil {
		t.Fatal("opened oversized input")
	}
	if _, err = Reopen(p, res.Matches[1]); err == nil {
		t.Fatal("reopened oversized replacement")
	}
	if _, err = d.Search("stable"); err == nil {
		t.Fatal("searched oversized replacement")
	}
}

func TestNativeGeometryAcrossGoroutines(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "parallel.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			doc, err := Open(p)
			if err != nil {
				errs <- err
				return
			}
			defer doc.Close()
			runtime.GC()
			r, err := doc.Search("stable result 42.75 mg")
			if err != nil {
				errs <- err
				return
			}
			if len(r.Matches) != 2 || r.Matches[1].Region.Bottom < 125 || r.Matches[1].Region.Bottom > 145 {
				errs <- fmt.Errorf("incorrect concurrent geometry")
				return
			}
			_, err = doc.RenderHighlight(r.Matches[1])
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

func TestCharacterBoxFailureIsExplicit(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "fixture.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	original := native.charBox
	native.charBox = func(uintptr, int32, *float64, *float64, *float64, *float64) int32 { return 0 }
	defer func() { native.charBox = original }()
	if _, err = d.Search("stable"); err == nil || !strings.Contains(err.Error(), "geometry unavailable") {
		t.Fatalf("missing geometry was not reported: %v", err)
	}
}

func TestMissingAndDamaged(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	path := filepath.Join(t.TempDir(), "input.pdf")
	if _, err := Open(path); !os.IsNotExist(err) {
		t.Fatalf("missing: %v", err)
	}
	if err := os.WriteFile(path, []byte("not a PDF"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("unsupported: %v", err)
	}
	if err := os.WriteFile(path, []byte("%PDF-1.7\nbroken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("damaged: %v", err)
	}
}
