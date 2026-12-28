package documents

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func reviewPDF(objects []string) []byte {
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

func reviewStream(s string) string {
	return fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(s), s)
}

func TestReviewTrueVisibleCropOmission(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	for _, name := range []string{"Type3Translated", "SubstitutedBoldItalic"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "visible-edge.pdf")
			var font, extra, glyph, crop string
			if name == "Type3Translated" {
				font = "<< /Type /Font /Subtype /Type3 /FontBBox [-250 -250 850 950] /FontMatrix [0.001 0 0 0.001 0.25 0] /CharProcs << /A 6 0 R >> /Encoding << /Type /Encoding /Differences [65 /A] >> /FirstChar 65 /LastChar 65 /Widths [600] /Resources << >> >>"
				extra = reviewStream("600 0 d0\n-250 0 700 700 re f\n")
				glyph = "A"
				crop = "120 20 180 180"
			} else {
				font = "<< /Type /Font /Subtype /Type1 /BaseFont /Generic-Symbol-BoldItalic /FontDescriptor 6 0 R >>"
				extra = "<< /Type /FontDescriptor /FontName /Generic-Symbol-BoldItalic /Flags 96 /FontBBox [-400 -400 1500 1500] /ItalicAngle -20 /Ascent 900 /Descent -200 /CapHeight 700 /StemV 300 /FontWeight 900 >>"
				glyph = "f"
				crop = "100 20 180 180"
			}
			objects := []string{
				"<< /Type /Catalog /Pages 2 0 R >>",
				"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
				fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /CropBox [%s] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>", crop),
				font,
				reviewStream(fmt.Sprintf("BT /F1 70 Tf 80 75 Td (%s) Tj ET\n", glyph)),
				extra,
			}
			if err := os.WriteFile(path, reviewPDF(objects), 0600); err != nil {
				t.Fatal(err)
			}
			d, err := Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer d.Close()
			result, err := d.Search(glyph)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("visible search: %d matches, raw %q filtered %q", len(result.Matches), result.Pages[0].Raw, result.Pages[0].Visible)
			p := native.loadPage(d.handle, 0)
			defer native.closePage(p)
			tx := native.loadText(p)
			defer native.closeText(tx)
			var box Region
			native.charBox(tx, 0, &box.Left, &box.Right, &box.Bottom, &box.Top)
			obj := native.textObject(tx, 0)
			t.Logf("box %+v, bounds %+v, render mode %d", box, result.Pages[0].Info.Bounds, native.renderMode(obj))
			seen := false
			for _, size := range []int{800, 1600} {
				before, e := bitmap(p, size, size)
				if e != nil {
					t.Fatal(e)
				}
				if native.setActive(obj, 0) == 0 {
					t.Fatal("deactivation failed")
				}
				after, e := bitmap(p, size, size)
				if e != nil {
					t.Fatal(e)
				}
				if native.setActive(obj, 1) == 0 {
					t.Fatal("reactivation failed")
				}
				pixelDifference := 0
				for i := 0; i < len(before); i += 4 {
					if before[i] != after[i] {
						pixelDifference++
					}
				}
				t.Logf("raster difference at %d: %d pixels", size, pixelDifference)
				seen = seen || pixelDifference > 0
			}
			if seen && len(result.Matches) == 0 {
				t.Error("visible painted character omitted")
			}
			if name == "SubstitutedBoldItalic" && !seen {
				t.Fatal("substituted-font control did not visibly paint")
			}
		})
	}
}
func TestReviewTranslatedType3FirstOccurrence(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	body := func(content string) []byte {
		return reviewPDF([]string{
			"<< /Type /Catalog /Pages 2 0 R >>",
			"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /CropBox [120 20 180 180] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
			"<< /Type /Font /Subtype /Type3 /FontBBox [-250 -250 850 950] /FontMatrix [0.001 0 0 0.001 0.25 0] /CharProcs << /A 6 0 R >> /Encoding << /Type /Encoding /Differences [65 /A] >> /FirstChar 65 /LastChar 65 /Widths [600] /Resources << >> >>",
			reviewStream(content),
			reviewStream("600 0 d0\n-250 0 700 700 re f\n"),
		})
	}
	fileWith := filepath.Join(t.TempDir(), "with-first.pdf")
	fileWithout := filepath.Join(t.TempDir(), "without-first.pdf")
	if err := os.WriteFile(fileWith, body("BT /F1 70 Tf 1 0 0 1 80 75 Tm (AA) Tj ET\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fileWithout, body("BT /F1 70 Tf 1 0 0 1 122 75 Tm (A) Tj ET\n"), 0600); err != nil {
		t.Fatal(err)
	}
	with, err := Open(fileWith)
	if err != nil {
		t.Fatal(err)
	}
	defer with.Close()
	without, err := Open(fileWithout)
	if err != nil {
		t.Fatal(err)
	}
	defer without.Close()
	result, err := with.Search("A")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("search returns %d matches for raw %q, filtered %q", len(result.Matches), result.Pages[0].Raw, result.Pages[0].Visible)
	p := native.loadPage(with.handle, 0)
	defer native.closePage(p)
	q := native.loadPage(without.handle, 0)
	defer native.closePage(q)
	a := native.loadText(p)
	defer native.closeText(a)
	b := native.loadText(q)
	defer native.closeText(b)
	for i := int32(0); i < native.countChars(a); i++ {
		var box Region
		native.charBox(a, i, &box.Left, &box.Right, &box.Bottom, &box.Top)
		t.Logf("with-first index %d box %+v", i, box)
	}
	var box Region
	native.charBox(b, 0, &box.Left, &box.Right, &box.Bottom, &box.Top)
	t.Logf("without-first index %d box %+v", 0, box)
	for _, size := range []int{800, 1600} {
		before, err := bitmap(p, size, size)
		if err != nil {
			t.Fatal(err)
		}
		after, err := bitmap(q, size, size)
		if err != nil {
			t.Fatal(err)
		}
		different, newInk := 0, 0
		for i := 0; i < len(before); i += 4 {
			if before[i] != after[i] {
				different++
			}
			if before[i] < after[i] {
				newInk++
			}
		}
		t.Logf("width=%d differing=%d darker=%d", size, different, newInk)
		if newInk == 0 {
			t.Fatal("first glyph did not visibly paint")
		}
	}
	if len(result.Matches) != 2 {
		t.Fatal("search omitted visibly painted first glyph")
	}
	for _, match := range result.Matches {
		if match.Visibility != "uncertain" {
			t.Fatalf("mixed crop content must remain uncertain, got %q", match.Visibility)
		}
	}
}
