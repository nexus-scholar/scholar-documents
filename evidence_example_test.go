//go:build windows

package documents

import (
	"fmt"
	"image"
	"image/draw"
	"os"
	"testing"
)

// Generate an image-only page and a mixed page from the same authored text.
// The walkthrough can run without sharing a real research paper.
func TestEvidenceWalkthrough(t *testing.T) {
	text := "BT /F1 20 Tf 40 640 Td (The control measurement was -12.50 mg.) Tj ET\n" +
		"BT /F1 20 Tf 40 590 Td (The second control was -12.50 mg.) Tj ET\n"
	native := openClipFixture(t, evidencePDF(text))
	im, err := native.Render(1)
	if err != nil {
		t.Fatal(err)
	}
	gray := image.NewGray(im.Bounds())
	draw.Draw(gray, gray.Bounds(), im, image.Point{}, draw.Src)
	const resource = "<< /XObject << /Im 6 0 R >> /Font << /F1 5 0 R >> >>"
	page := func(content int) string {
		return fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Resources %s /MediaBox [0 0 600 800] /Contents %d 0 R >>", resource, content)
	}
	const raster = "q 600 0 0 800 0 0 cm /Im Do Q\n"
	data := reviewPDF([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>", page(7), page(8),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>",
		fmt.Sprintf("<< /Type /XObject /Subtype /Image /Width %d /Height %d /ColorSpace /DeviceGray /BitsPerComponent 8 /Length %d >>\nstream\n%s\nendstream", gray.Rect.Dx(), gray.Rect.Dy(), len(gray.Pix), gray.Pix),
		reviewStream(raster), reviewStream(raster + "BT /F1 20 Tf 40 720 Td (R\351sultat du laboratoire) Tj ET\n")})
	doc := openClipFixture(t, data)
	for i, kind := range []string{"image-only", "mixed"} {
		r, e := doc.InspectEvidence(t.Context(), i+1, "control", EvidenceOptions{})
		if e != nil || !r.Complete || r.PageKind != kind || len(r.Hits) != 0 {
			t.Fatal("unexpected native text", e, r.PageKind)
		}
	}
	if path := os.Getenv("DOC_EVIDENCE_PDF"); path != "" {
		f, e := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
		if e != nil {
			t.Fatal(e)
		}
		_, e = f.Write(data)
		if closeErr := f.Close(); e != nil || closeErr != nil {
			t.Fatal(e, closeErr)
		}
	}
	if exe := os.Getenv("DOC_OCR_EXE"); exe != "" {
		opts := EvidenceOptions{OCR: &TesseractOptions{Executable: exe, DataDir: os.Getenv("DOC_OCR_DATA"), Languages: "fra+eng"}}
		r, e := doc.InspectEvidence(t.Context(), 2, "control", opts)
		if e != nil || len(r.Hits) != 2 || r.OCR.Suppressed == 0 || len(r.OCR.Profile.ModelDigests) != 2 {
			t.Fatal(e, len(r.Hits), r.OCR.Status, r.OCR.Reason)
		}
		loc, e := r.OCRLocator(2)
		if e != nil {
			t.Fatal(e)
		}
		if _, e := doc.RenderOCRAtWidth(loc, 1600); e != nil {
			t.Fatal(e)
		}
	}
}
