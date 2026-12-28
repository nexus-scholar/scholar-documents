//go:build windows

package documents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

// Original two-page paper. Repeated mentions have different source spans.
func citationPDF(body, bibliography string) []byte {
	page := func(n int) string {
		return fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 600 800] /Resources << /Font << /F1 5 0 R >> >> /Contents %d 0 R >>", n)
	}
	return reviewPDF([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>", page(6), page(7), "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", reviewStream(body), reviewStream(bibliography)})
}
func citationLines(lines ...string) string {
	var b strings.Builder
	for i, line := range lines {
		fmt.Fprintf(&b, "BT /F1 11 Tf 40 %d Td (%s) Tj ET\n", 740-18*i, line)
	}
	return b.String()
}

const (
	citationFirst  = "[1] Chen, R. 2021. A synthetic comparison."
	citationSecond = "[2] Idris, N. 2024. Measuring the response."
)

func TestCitationsWalkthrough(t *testing.T) {
	pdf := citationPDF(citationLines("We measured a response [2].", "We measured a response [2] and compared it with controls [1].", "Other observations [9] and groups [1, 2]."), citationLines("References", citationFirst, citationSecond, "Journal of Examples, volume 2."))
	d := openClipFixture(t, pdf)
	got, err := d.Citations(t.Context())
	if err != nil || !got.Complete || got.Digest != d.digest || len(got.Mentions) != 5 || len(got.References) != 2 {
		t.Fatalf("mentions=%d references=%d err=%v", len(got.Mentions), len(got.References), err)
	}
	for i, want := range []int{2, 2, 1, 0, 0} {
		m := got.Mentions[i]
		if m.Source.Page != 1 || m.Reference != want || m.Source.ContextBefore == "" || m.Source.Digest != d.digest {
			t.Fatal(i, m)
		}
		if want == 0 {
			if m.Status != "unresolved" || m.Reason == "" {
				t.Fatal(i, m)
			}
			continue
		}
		ref := got.References[want-1]
		if m.Status != "suggested" || m.Number != want || ref.Number != want || ref.Source.Page != 2 || ref.Source.Text != []string{citationFirst, citationSecond}[want-1] || m.Source.Text != fmt.Sprintf("[%d]", want) {
			t.Fatal(i, m, ref)
		}
		for _, loc := range []Locator{m.Source, ref.Source} {
			if _, err := Reopen(d.path, loc); err != nil {
				t.Fatal(i, err)
			}
		}
	}
	a, b := got.Mentions[0].Source, got.Mentions[1].Source
	if a.Region == b.Region || slices.Equal(a.CharacterIndices, b.CharacterIndices) {
		t.Fatal("collapsed repeats")
	}
	if name := os.Getenv("DOC_CITATION_PDF"); name != "" {
		f, err := os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.Write(pdf)
		if e := f.Close(); e != nil || err != nil {
			t.Fatal(err, e)
		}
	}
	b.Text = "[1]"
	if _, err := Reopen(d.path, b); err == nil {
		t.Fatal("accepted changed marker")
	}
	if err := os.WriteFile(d.path, append(pdf, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Reopen(d.path, a); err == nil {
		t.Fatal("accepted changed source")
	}
}
func TestCitationsWithhold(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		refs       []string
		status     string
	}{
		{"duplicate", "See results [1].", []string{"References", citationFirst, citationFirst, citationSecond}, "ambiguous"},
		{"two sections", "See results [1].", []string{"References", citationFirst, citationSecond, "Bibliography"}, "ambiguous"},
		{"no heading", "See results [1].", []string{citationFirst, citationSecond}, "unresolved"},
		{"array", "x[1] = 4", []string{"References", citationFirst, citationSecond}, "unresolved"},
		{"listing", "See results [1].", []string{"References", "[1] item one", "[2] item two"}, "unresolved"},
		{"no layer", "See results [1].", nil, "unresolved"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := openClipFixture(t, citationPDF(citationLines(tc.body), citationLines(tc.refs...)))
			r, e := d.Citations(t.Context())
			if e != nil || !r.Complete || len(r.Mentions) == 0 || r.Mentions[0].Status != tc.status || r.Mentions[0].Reference != 0 || r.Mentions[0].Reason == "" {
				t.Fatal(e, r.Mentions)
			}
		})
	}
}
func TestCitationsIncomplete(t *testing.T) {
	d := openClipFixture(t, citationPDF(citationLines("See results [1].")+"q 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n", citationLines("References", citationFirst, citationSecond)))
	r, err := d.Citations(t.Context())
	if !errors.Is(err, ErrPartial) || r.Complete || len(r.Issues) == 0 || len(r.Mentions) != 1 || r.Mentions[0].Reference != 0 || r.Mentions[0].Source.Provenance.Coverage != "partial" {
		t.Fatal(err, len(r.Issues), len(r.Mentions))
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, e := d.Citations(ctx); !errors.Is(e, context.Canceled) || len(r.Mentions) > 0 {
		t.Fatal("cancelled report", e)
	}
}

func TestCitationBoundaries(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		refs       []string
	}{
		{"range endpoints", "The established results [1]-[2] are similar.", nil},
		{"equation", "Use Equation [1] for estimation.", nil},
		{"expression", "The output function [1] = 3.", nil},
		{"data index", "The array index [1] was excluded.", nil},
		{"incomplete duplicate", "The measured result [1].", []string{citationFirst, citationSecond, "[1]"}},
		{"merged labels", "The measured result [1].", []string{citationFirst + " [2] Other study.", citationSecond}},
		{"inconsistent sequence", "The measured result [1].", []string{citationFirst, "[3] Tang, L. 2024. Observations."}},
		{"numbered nonentry", "The measured result [3].", []string{citationFirst, citationSecond, "[3] Continue."}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.refs == nil {
				tc.refs = []string{citationFirst, citationSecond}
			}
			d := openClipFixture(t, citationPDF(citationLines(tc.body), citationLines(append([]string{"References"}, tc.refs...)...)))
			r, e := d.Citations(t.Context())
			if e != nil || len(r.Mentions) == 0 {
				t.Fatal(e)
			}
			for _, m := range r.Mentions {
				if m.Reference != 0 || m.Reason == "" {
					t.Fatal("unsupported link", m.Source.Text)
				}
			}
		})
	}
}

func TestCitationNumberedLinesAndUnicode(t *testing.T) {
	d := openClipFixture(t, citationPDF(citationLines("The caf\351 study [1] confirms a second example [2]."), citationLines("BIBLIOGRAPHY:", "1. Chen, R. 2021. A synthetic comparison.", "2. Idris, N. 2024. Measuring the response.")))
	r, err := d.Citations(t.Context())
	if err != nil || len(r.Mentions) != 2 || len(r.References) != 2 {
		t.Fatal(err, len(r.Mentions))
	}
	for i, m := range r.Mentions {
		if m.Reference != i+1 {
			t.Fatal(m.Reason)
		}
		if _, err := Reopen(d.path, m.Source); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCitationFailuresAndSourceChanges(t *testing.T) {
	original := native.loadPage
	defer func() { native.loadPage = original }()
	d := openClipFixture(t, citationPDF(citationLines("The measured result [1]."), citationLines("References", citationFirst, citationSecond)))
	if _, e := d.Citations(nil); e == nil {
		t.Fatal("nil context")
	}
	native.loadPage = func(h uintptr, n int32) uintptr {
		if n == 1 {
			return 0
		}
		return original(h, n)
	}
	r, e := d.Citations(t.Context())
	if !errors.Is(e, ErrPartial) || len(r.Failures) != 1 || r.Failures[0].Page != 2 || len(r.Mentions) != 1 || r.Mentions[0].Reference != 0 {
		t.Fatal(e)
	}
	native.loadPage = func(uintptr, int32) uintptr { return 0 }
	if r, e := d.Citations(t.Context()); !errors.Is(e, ErrAllPagesFailed) || len(r.Failures) != 2 || r.Complete {
		t.Fatal(e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	native.loadPage = func(h uintptr, n int32) uintptr {
		if n == 1 {
			cancel()
		}
		return original(h, n)
	}
	if r, e := d.Citations(ctx); !errors.Is(e, context.Canceled) || len(r.Mentions) > 0 {
		t.Fatal("cancel published", e)
	}
	native.loadPage = func(h uintptr, n int32) uintptr {
		if n == 1 {
			if err := os.WriteFile(d.path, []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return original(h, n)
	}
	if r, e := d.Citations(t.Context()); e == nil || len(r.Mentions)+len(r.References) > 0 {
		t.Fatal("published stale report")
	}
}

func TestCitationObscuredNumbers(t *testing.T) {
	for _, where := range []string{"mention", "entry"} {
		t.Run(where, func(t *testing.T) {
			body := citationLines("See results [1].")
			refs := citationLines("References", citationFirst, citationSecond)
			if where == "mention" {
				body += "1 g 95 735 20 18 re f\n"
			} else {
				refs += "1 g 39 719 14 14 re f\n"
			}
			d := openClipFixture(t, citationPDF(body, refs))
			r, err := d.Citations(t.Context())
			if err != nil || len(r.Mentions) != 1 || r.Mentions[0].Reference != 0 {
				t.Fatal("linked covered number", err)
			}
		})
	}
}

func TestCitationBlankAndBudget(t *testing.T) {
	d := openClipFixture(t, citationPDF("", citationLines("We measured a response [1].", "References", citationFirst, citationSecond)))
	r, e := d.Citations(t.Context())
	if e != nil || !r.Complete || !slices.Equal(r.NoTextPages, []int{1}) || len(r.Mentions) != 1 || r.Mentions[0].Reference != 0 {
		t.Fatal(e, r.NoTextPages)
	}
	d.Close()
	if _, e := d.Citations(t.Context()); e == nil {
		t.Fatal("closed document")
	}
	d = openClipFixture(t, citationPDF(citationLines("A neutral sentence."), citationLines("Another page.")))
	if r, e := d.Citations(t.Context()); e != nil || !r.Complete || len(r.References)+len(r.Mentions) != 0 {
		t.Fatal("no citation", e)
	}
	count := native.pageCount
	defer func() { native.pageCount = count }()
	native.pageCount = func(uintptr) int32 { return 501 }
	if _, e := d.Citations(t.Context()); !errors.Is(e, ErrResourceLimit) {
		t.Fatal(e)
	}
}

func TestCitationsNoHiddenFallback(t *testing.T) {
	body := citationLines("The measured response [1].") + "q 20 20 40 20 re W n BT /F1 11 Tf 120 470 Td (A hidden mention [2].) Tj ET Q\n"
	d := openClipFixture(t, citationPDF(body, citationLines("References", citationFirst, citationSecond)))
	r, e := d.Citations(t.Context())
	if e != nil || len(r.Mentions) != 1 || r.Mentions[0].Number != 1 {
		t.Fatal(e, len(r.Mentions))
	}
}

func TestCitationUnrelatedNumericFragment(t *testing.T) {
	for _, tc := range []struct {
		extra string
		want  int
	}{
		{"2023.", 1}, {"[1]", 0}, {"1.", 0}, {"[01] Another.", 0}, {"1\\) Duplicate.", 0},
	} {
		d := openClipFixture(t, citationPDF(citationLines("We compared results [1]."), citationLines("References", citationFirst, citationSecond, tc.extra)))
		r, e := d.Citations(t.Context())
		if e != nil || len(r.Mentions) != 1 || r.Mentions[0].Reference != tc.want {
			t.Fatal(tc.extra, e, len(r.Mentions))
		}
	}
}
