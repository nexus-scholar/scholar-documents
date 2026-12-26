package documents

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image/png"
	"os"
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
	imageStream := "q 100 0 0 100 80 80 cm /Im1 Do Q\n"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << /XObject << /Im1 9 0 R >> >> /Contents 7 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << >> >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /CropBox [20 20 280 280] /Rotate 90 /Resources << /Font << /F1 6 0 R >> >> /Contents 8 0 R >>",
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
		"occurrence": func(l *Locator) { l.Occurrence = 99 },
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

func TestPartiallyClippedTextIsUncertain(t *testing.T) {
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
	suffix, err := doc.Search("999")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range suffix.Matches {
		if m.Visibility != "uncertain" {
			t.Fatal("partially clipped suffix silently treated as visible")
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
