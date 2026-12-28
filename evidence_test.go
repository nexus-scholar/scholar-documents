//go:build windows

package documents

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func evidencePDF(body string) []byte {
	return reviewPDF([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 800] /Resources << /Font << /F1 5 0 R >> /XObject << /Im 8 0 R >> >> /Contents 6 0 R >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 800] /Contents 7 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica /Encoding /WinAnsiEncoding >>", reviewStream(body), reviewStream(""),
		"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 1 >>\nstream\n!\nendstream"})
}
func TestEvidenceNativeAndMixed(t *testing.T) {
	pdf := evidencePDF(citationLines("Caf\351 control -2.50 mg, DOI 10.42/AB", "The second control -2.50 mg."))
	d := openClipFixture(t, pdf)
	r, err := d.InspectEvidence(t.Context(), 1, "-2.50 mg", EvidenceOptions{})
	if err != nil || r.PageKind != "text" || !r.Complete || r.OCR.Status != "disabled" || len(r.Hits) != 2 || r.Hits[0].Layer != "native" || r.Hits[0].Source.Region == r.Hits[1].Source.Region {
		t.Fatal(err, r.PageKind, len(r.Hits))
	}
	for _, h := range r.Hits {
		if h.Source.Text != "-2.50 mg" || h.Source.Page != 1 || h.Source.Digest != d.digest {
			t.Fatal(h)
		}
		if _, e := Reopen(d.path, *h.Source); e != nil {
			t.Fatal(e)
		}
	}
	literal, e := d.InspectEvidence(t.Context(), 1, "Cafe\u0301", EvidenceOptions{})
	if e != nil || len(literal.Hits) != 0 {
		t.Fatal("unexpected normalization", e)
	}
	nfc, e := d.InspectEvidence(t.Context(), 1, "Cafe\u0301", EvidenceOptions{NFC: true})
	if e != nil || len(nfc.Hits) != 1 || nfc.Hits[0].Source.Text != "Café" {
		t.Fatal("NFC lost original", e)
	}
	if _, e := Reopen(d.path, *nfc.Hits[0].Source); e != nil {
		t.Fatal(e)
	}
	missing, e := d.InspectEvidence(t.Context(), 1, "control", EvidenceOptions{OCR: &TesseractOptions{}})
	if !errors.Is(e, ErrPartial) || missing.Complete || missing.OCR.Status != "failed" || len(missing.Hits) != 2 {
		t.Fatal("missing add-on", e)
	}
	blank, e := d.InspectEvidence(t.Context(), 2, "", EvidenceOptions{})
	if e != nil || blank.PageKind != "no-text" || len(blank.Hits) != 0 {
		t.Fatal(e, blank.PageKind)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if rr, e := d.InspectEvidence(ctx, 1, "control", EvidenceOptions{}); !errors.Is(e, context.Canceled) || len(rr.Hits) != 0 {
		t.Fatal(e)
	}
	if e := os.WriteFile(d.path, []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := d.InspectEvidence(t.Context(), 1, "control", EvidenceOptions{}); e == nil {
		t.Fatal("changed source")
	}
}

func TestEvidenceImageAndOmission(t *testing.T) {
	d := openClipFixture(t, fixturePDF())
	image, e := d.InspectEvidence(t.Context(), 1, "", EvidenceOptions{})
	if e != nil || image.PageKind != "image-only" || !image.Complete || image.OCR.Status != "disabled" {
		t.Fatal(e, image.PageKind)
	}
	clip := openClipFixture(t, fixturePDFWithStream(false, "20 20 280 280", citationLines("outside")+"q 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n"))
	r, e := clip.InspectEvidence(t.Context(), 3, "999", EvidenceOptions{})
	if !errors.Is(e, ErrPartial) || r.Complete || len(r.Issues) == 0 || len(r.Hits) > 0 || strings.Contains(r.NativeText, "999") {
		t.Fatal("clip coverage", e)
	}
}

func TestEvidenceScriptMapping(t *testing.T) {
	text := "العِلْم −٢٫٥ mg | Cafe\u0301 -2,5 µg DOI 10.12/ABC | العِلْم"
	for _, tc := range []struct {
		q string
		n int
	}{{"العِلْم", 2}, {"العلم", 0}, {"−٢٫٥ mg", 1}, {"−٥٫٢ mg", 0}, {"-٢٫٥ mg", 0}, {"-2,5 μg", 0}, {"-2,5 µg", 1}, {"DOI 10.12/ABC", 1}, {"Café", 1}, {"Cafe", 0}} {
		spans, err := evidenceMatches(text, tc.q, true)
		if err != nil || len(spans) != tc.n {
			t.Fatal(tc.q, len(spans), err)
		}
		for _, span := range spans {
			want := tc.q
			if want == "Café" {
				want = "Cafe\u0301"
			}
			if string([]rune(text)[span[0]:span[1]]) != want {
				t.Fatal("rewrote source")
			}
		}
	}
}

func TestEvidenceArabicSourceOrderOnly(t *testing.T) {
	// These two Arabic words are different even though one reverses the other.
	// Check original rune offsets after a decomposed accent, including repeats.
	const text = "Cafe\u0301 ملح حلم ملح −٢٫٥ mg"
	for _, nfc := range []bool{false, true} {
		for _, tc := range []struct {
			query string
			want  [][2]int
		}{
			{"ملح", [][2]int{{6, 9}, {14, 17}}},
			{"حلم", [][2]int{{10, 13}}},
			{"−٢٫٥ mg", [][2]int{{18, 25}}},
			{"٢٫٥−", nil}, {"−٥٫٢ mg", nil}, {"حُلم", nil}, {"م\u200fلح", nil}, {"gm", nil},
		} {
			spans, e := evidenceMatches(text, tc.query, nfc)
			if e != nil || len(spans) != len(tc.want) {
				t.Fatalf("%q NFC=%t: %v %v", tc.query, nfc, spans, e)
			}
			for i, span := range spans {
				if span != tc.want[i] || string([]rune(text)[span[0]:span[1]]) != tc.query {
					t.Fatalf("%q changed source range %v", tc.query, span)
				}
			}
		}
		if spans, e := evidenceMatches("حلم", "ملح", nfc); e != nil || len(spans) != 0 {
			t.Fatal("unrelated spelling matched", spans, e)
		}
	}
}
