//go:build windows

package documents

import (
	"context"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestRankFormula(t *testing.T) {
	for _, tc := range []struct {
		n, df, tf, l int
		avg, want    float64
	}{
		{100, 50, 1, 10, 10, math.Log(2)},
		{4, 1, 3, 20, 10, math.Log(1+3.5/1.5) * 6.6 / 5.1},
		{1, 1, 1, 5, 5, math.Log(4.0 / 3)},
	} {
		if v := bm25(tc.n, tc.df, tc.tf, tc.l, tc.avg); math.Abs(v-tc.want) > 1e-12 || math.IsNaN(v) {
			t.Fatalf("BM25 %v, want %v", v, tc.want)
		}
	}
}

func TestRankWalkthrough(t *testing.T) {
	dir := t.TempDir()
	a := citationPDF(citationLines("Tomato leaves were sampled."), citationLines("A separate control."))
	b := citationPDF(citationLines("Drought caused no yield reduction in tomato."), citationLines("Yield was repeated. Yield remained stable."))
	p := collectionFixture(t, dir, "control.pdf", a)
	q := collectionFixture(t, dir, "study.pdf", b)
	alias := collectionFixture(t, dir, "study copy.pdf", b)
	r, e := RankCollection(t.Context(), "tomato DROUGHT yield tomato", []string{p, q, alias}, CollectionOptions{})
	if e != nil || !r.Complete || len(r.Documents) != 2 || len(r.Files) != 3 || r.PassageCount != 4 || len(r.Results) != 3 || r.Files[2].Document != 2 {
		t.Fatal("rank count", e)
	}
	first := r.Results[0]
	if first.Document != 2 || first.Page != 1 || !strings.Contains(first.Text, "no yield") || !slices.Equal(first.MatchedTerms, []string{"tomato", "drought", "yield"}) || len(first.Spans) != 3 {
		t.Fatal(first)
	}
	for i, l := range first.Spans {
		if l.Text != []string{"Drought", "yield", "tomato"}[i] || l.Digest != r.Documents[1].Digest || l.Provenance.Coverage != "complete" {
			t.Fatal(l)
		}
		if _, err := Reopen(alias, l); err != nil {
			t.Fatal(err)
		}
	}
	for _, v := range r.Results {
		if v.Document == 2 && v.Page == 2 && (len(v.Spans) != 2 || v.Spans[0].Region == v.Spans[1].Region) {
			t.Fatal("repeated yield collapsed")
		}
	}
	exact, err := SearchCollection(t.Context(), "tomato DROUGHT yield tomato", []string{p, q, alias}, CollectionOptions{})
	if err != nil || len(exact.Documents[1].Matches) != 0 {
		t.Fatal("literal behavior changed")
	}
	if _, err := Reopen(p, first.Spans[0]); err == nil {
		t.Fatal("wrong document accepted")
	}
	if out := os.Getenv("DOC_RANK_DIR"); out != "" {
		for _, v := range []struct {
			name string
			data []byte
		}{{"control.pdf", a}, {"study.pdf", b}} {
			f, err := os.OpenFile(filepath.Join(out, v.name), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.Write(v.data)
			if e := f.Close(); err != nil || e != nil {
				t.Fatal(err, e)
			}
		}
	}
}

func TestRankHiddenBoundaryAndPartial(t *testing.T) {
	for _, clip := range []string{"20 20 40 20", "99 75 49 20"} {
		body := citationLines("alpha") + "q " + clip + " re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n" + "BT /F1 10 Tf 40 55 Td (beta) Tj ET\n"
		path := collectionFixture(t, t.TempDir(), "clip.pdf", citationPDF(body, ""))
		r, e := RankCollection(t.Context(), "alpha beta 999", []string{path}, CollectionOptions{})
		if clip[0] == '9' {
			if !errors.Is(e, ErrPartial) || r.Complete || len(r.Documents[0].Issues) == 0 {
				t.Fatal("lost clip coverage", e)
			}
		} else if e != nil || !r.Complete {
			t.Fatal(e)
		}
		if len(r.Results) != 2 || len(r.Documents[0].NoTextPages) != 1 {
			t.Fatal("joined across omission or lost blank", len(r.Results))
		}
		for _, hit := range r.Results {
			if len(hit.Spans) != 1 || hit.Spans[0].Text == "999" || strings.ContainsRune(hit.Text, hiddenBoundary) {
				t.Fatal(hit)
			}
			if _, err := Reopen(path, hit.Spans[0]); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestRankEmptyAndCancelled(t *testing.T) {
	dir := t.TempDir()
	r, e := RankCollection(t.Context(), "query", []string{dir}, CollectionOptions{})
	if e != nil || !r.Complete || r.PassageCount != 0 || r.MeanLength != 0 || len(r.Results) > 0 {
		t.Fatal(e)
	}
	if _, e := RankCollection(t.Context(), " -- ", []string{dir}, CollectionOptions{}); e == nil {
		t.Fatal("no terms")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r, e = RankCollection(ctx, "query", []string{dir}, CollectionOptions{})
	if !errors.Is(e, context.Canceled) || r.Complete || len(r.Results) > 0 || len(r.RetryPaths()) != 1 {
		t.Fatal(e)
	}
}

func TestRankSurvivingGroups(t *testing.T) {
	for _, alias := range []bool{false, true} {
		t.Run(fmt.Sprintf("surviving copy %t", alias), func(t *testing.T) {
			dir := t.TempDir()
			removed := citationPDF(citationLines("alpha beta beta beta"), citationLines("beta"))
			a := collectionFixture(t, dir, "a.pdf", removed)
			b := collectionFixture(t, dir, "b.pdf", citationPDF(citationLines("alpha gamma"), citationLines("beta gamma")))
			c := collectionFixture(t, dir, "c.pdf", removed)
			paths := []string{a, b}
			if alias {
				paths = append(paths, c)
			}
			expected, err := RankCollection(t.Context(), "alpha beta", paths[1:], CollectionOptions{})
			if err != nil {
				t.Fatal(err)
			}
			load := native.loadPage
			defer func() { native.loadPage = load }()
			calls := 0
			native.loadPage = func(h uintptr, n int32) uintptr {
				calls++
				// The first document is finished. Replace it during the next search.
				if calls == 3 {
					if err := os.WriteFile(a, []byte("changed"), 0600); err != nil {
						t.Fatal(err)
					}
				}
				return load(h, n)
			}
			got, e := RankCollection(t.Context(), "alpha beta", paths, CollectionOptions{})
			native.loadPage = load
			if !errors.Is(e, ErrPartial) || got.Complete || calls != 4 || !slices.Equal(got.RetryPaths(), []string{a}) || got.Files[0].Document != 0 || got.Files[1].Document != 1 {
				t.Fatal(e, got.Files, calls)
			}
			if got.MeanLength != expected.MeanLength || got.PassageCount != expected.PassageCount || len(got.Results) != len(expected.Results) {
				t.Fatal("stale term statistics")
			}
			for i, v := range got.Results {
				w := expected.Results[i]
				if v.Document != w.Document || v.Score != w.Score || v.Text != w.Text || v.Spans[0].Digest != w.Spans[0].Digest {
					t.Fatal("stale ranking", i)
				}
				if _, err := Reopen(got.Files[v.Document].Path, v.Spans[0]); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestRankWindowsAndTies(t *testing.T) {
	lines := make([]string, 16)
	for i := range lines {
		lines[i] = "alpha two three four five six seven eight nine ten"
	}
	pdf := citationPDF(citationLines(lines...), citationLines(lines...))
	dir := t.TempDir()
	a := collectionFixture(t, dir, "first.pdf", pdf)
	b := collectionFixture(t, dir, "other.pdf", append(pdf, ' '))
	for run := 0; run < 2; run++ {
		r, e := RankCollection(t.Context(), "ALPHA alpha", []string{b, a}, CollectionOptions{})
		if e != nil || len(r.Results) != 8 || r.PassageCount != 8 || r.MeanLength != 80 || len(r.Terms) != 1 {
			t.Fatal(e, len(r.Results))
		}
		for i, v := range r.Results {
			if v.Document != 1+i/4 || v.Page != 1+(i/2)%2 || v.Length != 80 || len(v.Spans) != 8 || v.Score != r.Results[0].Score || strings.Count(v.Text, "alpha") != 8 {
				t.Fatal("tie or window", i)
			}
			if i%2 == 1 && v.Spans[0].CharacterIndices[0] <= r.Results[i-1].Spans[7].CharacterIndices[0] {
				t.Fatal("overlap")
			}
		}
	}
}

func TestRankKeywords(t *testing.T) {
	text := []rune("Yield µg μg mg +1.25 -1.25 −1.25 1.25 1.2e-3 3E+4 café x2")
	var terms []string
	for i := 0; i < len(text); {
		a, b := nextKeyword(text, i)
		if a == b {
			break
		}
		terms = append(terms, string(text[a:b]))
		i = b
	}
	if !slices.Equal(terms, strings.Fields(string(text))) {
		t.Fatal(terms)
	}
	pdf := citationPDF(citationLines("Drought caused no change at -1.25 mg."), citationLines("A positive change at 1.25 mg."))
	p := collectionFixture(t, t.TempDir(), "measurements.pdf", pdf)
	r, e := RankCollection(t.Context(), "-1.25", []string{p}, CollectionOptions{})
	if e != nil || len(r.Results) != 1 || r.Results[0].Page != 1 || r.Results[0].Spans[0].Text != "-1.25" {
		t.Fatal(e, len(r.Results))
	}
}

func TestRankPageFailureAndLateCancel(t *testing.T) {
	p, d := recoveryFixture(t)
	d.Close()
	load := native.loadPage
	defer func() { native.loadPage = load }()
	native.loadPage = func(h uintptr, n int32) uintptr {
		if n == 1 {
			return 0
		}
		return load(h, n)
	}
	r, e := RankCollection(t.Context(), "stable", []string{p}, CollectionOptions{})
	if !errors.Is(e, ErrPartial) || len(r.Results) == 0 || r.Results[0].Spans[0].Provenance.Coverage != "partial" || r.Documents[0].Failures[0].Page != 2 {
		t.Fatal("page failure", e)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	native.loadPage = func(h uintptr, n int32) uintptr {
		if n == 2 {
			cancel()
		}
		return load(h, n)
	}
	r, e = RankCollection(ctx, "stable", []string{p}, CollectionOptions{})
	if !errors.Is(e, context.Canceled) || len(r.Results) != 0 || r.PassageCount != 0 || len(r.Documents) != 0 || r.Files[0].Status != "cancelled" || len(r.RetryPaths()) != 1 {
		t.Fatal("published on cancellation", e)
	}
}

func TestRankBounds(t *testing.T) {
	var terms []string
	for i := 0; i < 33; i++ {
		terms = append(terms, fmt.Sprint(i))
	}
	for _, q := range []string{strings.Join(terms, " "), strings.Repeat("a", 2001)} {
		if _, e := RankCollection(t.Context(), q, []string{t.TempDir()}, CollectionOptions{}); !errors.Is(e, ErrResourceLimit) {
			t.Fatal("query bound", e)
		}
	}
	_, d := recoveryFixture(t)
	for _, b := range []collectionBudget{
		{matches: 1, indices: 100, rank: &rankScan{terms: map[string]bool{"stable": true}, remaining: 200}},
		{matches: 10, indices: 1, rank: &rankScan{terms: map[string]bool{"stable": true}, remaining: 200}},
		{matches: 10, indices: 100, rank: &rankScan{terms: map[string]bool{"stable": true}, remaining: 1}},
	} {
		if r, e := d.searchBounded(t.Context(), "stable", 0, 0, &b); !errors.Is(e, ErrResourceLimit) || len(r.Matches) != 0 {
			t.Fatal("limit", e)
		}
	}
}
