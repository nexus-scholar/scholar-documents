package documents

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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
	if !errors.Is(err, ErrPartial) || len(prefix.Matches) != 1 || prefix.Complete || len(prefix.Failures) != 0 {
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
	if !errors.Is(err, ErrPartial) || len(visible.Matches) != 1 {
		t.Fatalf("visible prefix: %v", err)
	}
	invisible, err := doc.Search("999")
	if !errors.Is(err, ErrPartial) || invisible.Complete || len(invisible.Failures) != 0 || len(invisible.Issues) == 0 {
		t.Fatalf("missing clip uncertainty: %+v %v", invisible.Issues, err)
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
			if !errors.Is(err, ErrPartial) || len(prefix.Matches) != 1 {
				t.Fatalf("visible prefix: %v", err)
			}
			suffix, err := doc.Search("999")
			if !errors.Is(err, ErrPartial) || len(suffix.Matches) != 0 {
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
