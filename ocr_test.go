//go:build windows

package documents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"strings"
	"testing"
)

func TestEvidenceRTLWords(t *testing.T) {
	// Both ملح and حلم are words. Geometry cannot decide which was intended.
	text := "ملح حلم ٢٥ mg -3.0"
	d := inspectedPage{text: []rune(text)}
	for i, x := range d.text {
		a := float64(i) * 8
		d.chars = append(d.chars, character{r: x, box: Region{a, 15, a + 7, 25}})
		d.indexes = append(d.indexes, i)
	}
	literal, err := evidenceMatches(text, "ملح", false)
	extra := rtlCandidates(d, "ملح", 0)
	if err != nil || len(literal) != 1 || literal[0] != [2]int{0, 3} || len(extra) != 1 || extra[0] != [2]int{4, 7} || string(d.text) != (text) {
		t.Fatal(literal, extra, err)
	}
	for _, q := range []string{"٢٥", "-٢٥", "mg", "حُلم", "ملح kg", "ملح١", "م\u200fلح", "حلم ملح", "حبببـ", "µg", "hحلم", "−٢٫٥"} {
		if arabicWord(q) || len(rtlCandidates(d, q, 0)) > 0 {
			t.Fatal(q)
		}
	}
	if len(rtlCandidates(d, "ملح", 90)) > 0 {
		t.Fatal("rotated inference")
	}
	d.text[7] = '1'
	if len(rtlCandidates(d, "ملح", 0)) > 0 {
		t.Fatal("attached number")
	}
	d.text[7] = ' '
	d.chars[4], d.chars[6] = d.chars[6], d.chars[4]
	if len(rtlCandidates(d, "ملح", 0)) > 0 {
		t.Fatal("wrong direction")
	}
}

const fakeTSV = tsvHeader + "\n1\t1\t0\t0\t0\t0\t0\t0\t1600\t1600\t-1\t\n4\t1\t1\t1\t1\t0\t30\t40\t500\t40\t-1\t\n"

func fakeWord(x int, s string) string {
	return fmt.Sprintf("5\t1\t1\t1\t1\t1\t%d\t40\t80\t40\t91.234\t%s\n", x, s)
}

func TestEvidenceMixedTextMasksOnlyOverlappingWords(t *testing.T) {
	d := openClipFixture(t, evidencePDF("q 50 0 0 50 60 80 cm /Im Do Q\n"+citationLines("Native")))
	r, err := d.InspectEvidence(t.Context(), 1, "Native", EvidenceOptions{})
	if err != nil || r.PageKind != "mixed" || len(r.Hits) != 1 {
		t.Fatal(r.PageKind, err)
	}
	raster := func() *ocrRaster {
		lock.Lock()
		defer lock.Unlock()
		p, e := d.page(1)
		if e != nil {
			t.Fatal(e)
		}
		defer native.closePage(p)
		data, e := inspectPage(t.Context(), p, r.Info.Bounds)
		if e != nil {
			t.Fatal(e)
		}
		a, e := prepareOCR(t.Context(), p, r.Info, data)
		if e != nil {
			t.Fatal(e)
		}
		return a
	}()
	prof := OCRProfile{Width: 1600, Height: raster.native.Rect.Dy()}
	text := fakeTSV + fakeWord(10, "-12.50") + strings.Replace(fakeWord(110, "Nat1ve"), "\t40\t80", "\t140\t80", 1) + fakeWord(210, "mg") + fakeWord(310, "دراسة") + fakeWord(410, "−٢٫٥")
	o, e := raster.parse([]byte(text), prof, r.Info)
	if e != nil || len(o.Words) != 4 || o.Suppressed != 1 {
		t.Fatal(e, o)
	}
	for q, n := range map[string]int{"-12.50 mg": 0, "Nat1ve": 0, "mg دراسة": 1, "دراسة −٢٫٥": 1, "دراسة −٥٫٢": 0, "12.50": 0} {
		r.Query = q
		hits, e := r.predictions(o)
		if e != nil || len(hits) != n {
			t.Fatal(q, e, hits)
		}
	}
}

func TestEvidenceOCRBoundaries(t *testing.T) {
	raster := ocrRaster{native: image.NewAlpha(image.Rect(0, 0, 1600, 1600))}
	prof := OCRProfile{Width: 1600, Height: 1600}
	info := PageInfo{Bounds: Region{0, 0, 300, 300}}
	blank := strings.Replace(fakeWord(120, " "), "\t80\t40", "\t0\t40", 1)
	o, e := raster.parse([]byte(fakeTSV+fakeWord(30, "1")+blank+fakeWord(210, "mg")), prof, info)
	if e != nil || len(o.Words) != 2 || o.Words[0].Line == o.Words[1].Line {
		t.Fatal("empty separator", e)
	}
	for _, v := range []string{"", fakeTSV + "truncated", fakeTSV + fakeWord(1560, "kg"), fakeTSV + strings.Replace(fakeWord(40, "mg"), "91.234", "NaN", 1), fakeTSV + strings.Replace(fakeWord(40, "mg"), "\t80\t40", "\t0\t40", 1)} {
		if _, e := raster.parse([]byte(v), prof, info); e == nil {
			t.Fatal("malformed TSV accepted")
		}
	}
	for _, v := range []string{"", "ara+ara", "fra+eng+", "ara+deu", "../eng"} {
		if _, e := ocrLanguages(v); e == nil {
			t.Fatal(v)
		}
	}
	out := boundedOutput{limit: 3}
	if _, err := out.Write([]byte("1234")); err == nil {
		t.Fatal("unbounded output")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	ocr := TesseractOptions{Executable: "missing.exe"}
	if _, err := ocr.run(ctx, nil, "--version"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestEvidenceOCRReturn(t *testing.T) {
	for _, rotation := range []int{0, 90, 180, 270} {
		pdf := reviewPDF([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 400 500] /CropBox [20 30 320 430] /Rotate %d /Contents 4 0 R >>", rotation), reviewStream("q 30 50 15 20 re f Q\n")})
		d := openClipFixture(t, pdf)
		r, e := d.InspectEvidence(t.Context(), 1, "-12.50 mg", EvidenceOptions{})
		if e != nil {
			t.Fatal(e)
		}
		h := int(1600*r.Info.HeightPageUnits/r.Info.WidthPageUnits + .5)
		p := OCRProfile{Engine: "Tesseract", Version: "tesseract 5.test", Languages: "eng", EngineDigest: [32]byte{9}, ModelDigests: [][32]byte{{7}}, Width: 1600, Height: h}
		raster := ocrRaster{native: image.NewAlpha(image.Rect(0, 0, 1600, h))}
		r.OCR, e = raster.parse([]byte(fakeTSV+fakeWord(30, "-12.50")+fakeWord(130, "mg")), p, r.Info)
		if e != nil {
			t.Fatal(e)
		}
		r.Hits, e = r.predictions(r.OCR)
		if e != nil || len(r.Hits) != 1 || r.Hits[0].Source != nil {
			t.Fatal(e)
		}
		loc, e := r.OCRLocator(1)
		if e != nil {
			t.Fatal(e)
		}
		b, _ := json.Marshal(loc)
		var saved OCRLocator
		if json.Unmarshal(b, &saved) != nil {
			t.Fatal("decode")
		}
		reopened, e := Open(d.path)
		if e != nil {
			t.Fatal(e)
		}
		defer reopened.Close()
		im, e := reopened.RenderOCRAtWidth(saved, 1600)
		if e != nil {
			t.Fatal(e)
		}
		for _, pt := range []image.Point{{30, 40}, {209, 79}} {
			if im.At(pt.X, pt.Y) != (color.RGBA{255, 0, 0, 255}) {
				t.Fatal("wrong projected box", rotation, pt)
			}
		}
		for _, change := range []func(*OCRLocator){func(l *OCRLocator) { l.Text = "12.50 mg" }, func(l *OCRLocator) { l.Profile.Languages = "ara" }, func(l *OCRLocator) { l.Region.Page = 2 }, func(l *OCRLocator) { l.Region.Region.Left++ }} {
			bad := saved
			change(&bad)
			if _, e := reopened.RenderOCRAtWidth(bad, 1600); e == nil {
				t.Fatal("tampered record")
			}
		}
		if e := os.WriteFile(d.path, []byte("changed bytes"), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := reopened.RenderOCRAtWidth(saved, 1600); e == nil {
			t.Fatal("changed source")
		}
	}
}
