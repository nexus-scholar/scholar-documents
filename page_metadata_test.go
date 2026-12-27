//go:build windows

package documents

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"unsafe"
)

// labeledFixture contains only synthetic text, page labels and a one-pixel image.
func labeledFixture() []byte {
	return labeledFixtureWithTree("<< /Nums [0 << /S /r >> 2 << /S /D /P (S-) >>] >>")
}

func labeledFixtureWithTree(tree string) []byte {
	text := "BT /F1 14 Tf 40 130 Td (visible sentence) Tj ET\n"
	image := "q 100 0 0 100 80 80 cm /Im1 Do Q\n"
	objects := []string{"<< /Type /Catalog /Pages 2 0 R /PageLabels 10 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R 5 0 R] /Count 3 /MediaBox [0 0 300 300] >>", "<< /Type /Page /Parent 2 0 R /Resources << /XObject << /Im1 9 0 R >> >> /Contents 7 0 R >>", "<< /Type /Page /Parent 2 0 R /UserUnit 2 /Resources << >> >>", "<< /Type /Page /Parent 2 0 R /CropBox [20 30 280 270] /Rotate 90 /Resources << /Font << /F1 6 0 R >> >> /Contents 8 0 R >>", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(image), image), fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(text), text), "<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceRGB /BitsPerComponent 8 /Length 3 >>\nstream\nabc\nendstream", "<< /Nums [0 << /S /r >> 2 << /S /D /P (S-) >>] >>"}
	objects[9] = tree
	var b bytes.Buffer
	b.WriteString("%PDF-1.7\n")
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
	return b.Bytes()
}

func TestLabelsCanRepeatOrContainUnicode(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	for name, tc := range map[string]struct {
		tree string
		want []string
	}{
		"repeated": {"<< /Nums [0 << /P (same) >>] >>", []string{"same", "same", "same"}},
		"unicode":  {"<< /Nums [0 << /S /D /P <FEFFD83DDD2C002D> >>] >>", []string{"🔬-1", "🔬-2", "🔬-3"}},
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "labels.pdf")
			if err := os.WriteFile(p, labeledFixtureWithTree(tc.tree), 0600); err != nil {
				t.Fatal(err)
			}
			doc, err := Open(p)
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()
			for i, want := range tc.want {
				info, e := doc.PageInfo(i + 1)
				if e != nil {
					t.Fatal(e)
				}
				if !info.LabelAvailable || info.PDFLabel != want || info.Page != i+1 {
					t.Fatalf("page label mismatch: %+v", info)
				}
			}
		})
	}
}

func TestPageLabelUnavailableAndMalformed(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "fixture.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	info, err := doc.PageInfo(1)
	if err != nil {
		t.Fatal(err)
	}
	if info.LabelAvailable || info.LabelIssue != "unavailable" {
		t.Fatalf("label availability: %+v", info)
	}
	original := native.pageLabel
	defer func() { native.pageLabel = original }()
	for name, stub := range map[string]func(uintptr, int32, *uint16, uint32) uint32{
		"oversized":  func(uintptr, int32, *uint16, uint32) uint32 { return maxPDFLabelBytes + 2 },
		"odd length": func(uintptr, int32, *uint16, uint32) uint32 { return 3 },
		"invalid surrogate": func(_ uintptr, _ int32, p *uint16, _ uint32) uint32 {
			if p != nil {
				u := unsafe.Slice(p, 2)
				u[0] = 0xD800
				u[1] = 0
			}
			return 4
		},
		"changed length": func(_ uintptr, _ int32, p *uint16, _ uint32) uint32 {
			if p == nil {
				return 4
			}
			return 2
		},
	} {
		t.Run(name, func(t *testing.T) {
			native.pageLabel = stub
			info, e := doc.PageInfo(3)
			if e != nil {
				t.Fatal(e)
			}
			if info.LabelAvailable || info.LabelIssue == "" {
				t.Fatalf("invalid label accepted: %+v", info)
			}
			r, e := doc.SearchPages("stable", 3, 3)
			if e != nil {
				t.Fatal(e)
			}
			if len(r.Matches) != 2 || len(r.Warnings) < 2 {
				t.Fatal("invalid label suppressed text or warning")
			}
		})
	}
}

func TestPageInfoRejectsChangedSource(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "fixture.pdf")
	data := fixturePDF()
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	original := native.pageLabel
	defer func() { native.pageLabel = original }()
	mutated := false
	native.pageLabel = func(h uintptr, i int32, pbuf *uint16, n uint32) uint32 {
		if !mutated {
			mutated = true
			b := append([]byte(nil), data...)
			b[len(b)-3] ^= 1
			if e := os.WriteFile(p, b, 0600); e != nil {
				t.Error(e)
			}
		}
		return original(h, i, pbuf, n)
	}
	if _, err = doc.PageInfo(3); err == nil {
		t.Fatal("accepted changed source")
	}
}

func TestPageMetadataAndLabels(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "labels.pdf")
	if err := os.WriteFile(p, labeledFixture(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	want := []string{"i", "ii", "S-1"}
	for i, label := range want {
		info, e := doc.PageInfo(i + 1)
		if e != nil {
			t.Fatal(e)
		}
		if info.Page != i+1 || !info.LabelAvailable || info.PDFLabel != label {
			t.Fatalf("label/page mismatch: %+v", info)
		}
		if i == 1 && (info.WidthPageUnits != 300 || info.HeightPageUnits != 300) {
			t.Fatalf("unexpected PDFium units for /UserUnit 2: %+v", info)
		}
		if i == 2 && (info.Rotation != 90 || info.Bounds != (Region{20, 30, 280, 270}) || info.WidthPageUnits != 240 || info.HeightPageUnits != 260) {
			t.Fatalf("rotated crop: %+v", info)
		}
	}
	r, err := doc.SearchPages("visible sentence", 2, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Complete || len(r.Pages) != 2 || r.Pages[0].Info.PDFLabel != "ii" || r.Pages[1].Info.PDFLabel != "S-1" {
		t.Fatalf("range metadata: %+v", r)
	}
	if _, err = doc.PageInfo(0); err == nil {
		t.Fatal("accepted invalid page")
	}
}
