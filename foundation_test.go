package documents

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fixturePDF is generated from this test and contains no third-party content.
// Physical page 2 is blank. Page 3 is cropped and rotated. Its visible phrase
// occurs at two deliberately different positions; a third is clipped away.
func fixturePDF() []byte {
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
