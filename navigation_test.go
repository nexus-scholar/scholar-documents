//go:build windows

package documents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
)

func navFixture(t *testing.T, s string) *Document {
	b := fixturePDFWithStream(false, "20 20 280 280", s)
	return openClipFixture(t, bytes.Replace(b, []byte("/Rotate 90"), []byte("/Rotate  0"), 1))
}

func navText(x, y, size int, s string) string {
	return fmt.Sprintf("BT /F1 %d Tf %d %d Td (%s) Tj ET\n", size, x, y, s)
}

func navColumns() string {
	s := navText(31, 257, 12, "2. Measurements")
	for i := 0; i < 4; i++ {
		s += navText(31, 232-i*13, 7, "We recorded the mean rate.") + navText(162, 232-i*13, 7, "The mean rate was -1.2e-3 mg.")
	}
	return s
}

func TestNavigateColumns(t *testing.T) {
	d := navFixture(t, navColumns())
	r, e := d.NavigatePage(t.Context(), 3)
	if e != nil || len(r.Lines) != 9 || len(r.Order) != 8 || r.Lines[0].Kind != "section" || r.Lines[0].Column != 0 {
		t.Fatalf("lines=%d order=%v reason=%s err=%v", len(r.Lines), r.Order, r.OrderReason, e)
	}
	seen := map[int]bool{}
	for i, id := range r.Order {
		if id < 1 || id > len(r.Lines) || seen[id] {
			t.Fatal("invalid order", id)
		}
		seen[id] = true
		l := r.Lines[id-1]
		loc := l.Source
		want := []string{"We recorded the mean rate.", "The mean rate was -1.2e-3 mg."}[i/4]
		if l.Column != i/4+1 || loc.Text != want || loc.Digest != d.digest || loc.Page != 3 || loc.Region.Bottom > float64(233-i%4*13) || loc.Region.Bottom < float64(228-i%4*13) {
			t.Fatal("wrong occurrence", i, l.Column, loc.Region, loc.Text)
		}
		if _, e := Reopen(d.path, loc); e != nil {
			t.Fatal(e)
		}
	}
	if slices.IsSorted(r.Order) {
		t.Fatal("fixture did not exercise interleaving")
	}
	if _, e := d.RenderHighlightAtWidth(r.Lines[r.Order[1]-1].Source, 1600); e != nil {
		t.Fatal(e)
	}
}

func TestNavigateFigure(t *testing.T) {
	image := "q 120 0 0 75 42 144 cm /Im1 Do Q\n"
	caption := navText(42, 130, 9, "Figure 2. Sample distribution") + navText(42, 116, 9, "Second line of the caption.")
	d := navFixture(t, image+caption)
	r, e := d.NavigatePage(t.Context(), 3)
	if e != nil || len(r.Figures) != 1 || len(r.Lines) != 2 || r.Lines[0].Kind != "caption" || r.Figures[0].Caption != 1 || r.Figures[0].Source.Region != (Region{42, 144, 162, 219}) {
		t.Fatal("unique figure", len(r.Figures), e)
	}
	if _, e := d.RenderRegionAtWidth(r.Figures[0].Source, 1600); e != nil {
		t.Fatal(e)
	}
	d = navFixture(t, image+navText(42, 130, 9, "Figure 1. Results")+navText(42, 115, 9, "Figure 2. Results"))
	r, e = d.NavigatePage(t.Context(), 3)
	if e != nil || len(r.Figures) != 1 || r.Figures[0].Caption != 0 || r.Figures[0].Reason == "" {
		t.Fatal("ambiguous caption guessed")
	}
}

func TestNavigateLimits(t *testing.T) {
	d := navFixture(t, navColumns()+"q .5 w 25 240 249 0 re 25 215 249 0 re 25 189 249 0 re S Q\n")
	r, err := d.NavigatePage(t.Context(), 3)
	if err != nil || len(r.Order) > 0 || r.OrderReason == "" {
		t.Fatal("ruled table offered as columns")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	r, err = d.NavigatePage(ctx, 3)
	if !errors.Is(err, context.Canceled) || len(r.Lines) > 0 {
		t.Fatal("cancelled page published")
	}
	if err := os.WriteFile(d.path, []byte("replaced"), 0600); err != nil {
		t.Fatal(err)
	}
	if r, err = d.NavigatePage(t.Context(), 3); err == nil || len(r.Lines) > 0 {
		t.Fatal("stale page published")
	}
}

func TestNavigateCaptionAmbiguity(t *testing.T) {
	images := "q 85 0 0 74 36 151 cm /Im1 Do Q\nq 85 0 0 74 145 151 cm /Im1 Do Q\n"
	d := navFixture(t, images+navText(36, 135, 9, "Figure 2. Comparison between both groups"))
	r, err := d.NavigatePage(t.Context(), 3)
	if err != nil || len(r.Figures) != 2 {
		t.Fatal("panel count", err)
	}
	for _, f := range r.Figures {
		if f.Caption != 0 || f.Reason == "" {
			t.Fatal("guessed panel ownership")
		}
	}
	r, err = navFixture(t, images+"1 g 30 140 220 90 re f\n").NavigatePage(t.Context(), 3)
	if err != nil || len(r.Figures) != 0 {
		t.Fatal("covered images reported", err)
	}
}

func TestNavigateHeadingAndReferences(t *testing.T) {
	d := navFixture(t, navText(30, 245, 10, "MATERIALS AND METHODS")+navText(30, 224, 9, "Figure 2 shows the relation.")+navText(30, 204, 9, "Fig. 2: Response")+navText(30, 185, 9, "2.1 Results"))
	r, err := d.NavigatePage(t.Context(), 3)
	if err != nil || len(r.Lines) != 4 || len(r.Order) != 0 || r.OrderReason == "" {
		t.Fatal("single column", err)
	}
	for i, k := range []string{"section", "text", "caption", "section"} {
		if r.Lines[i].Kind != k {
			t.Errorf("line %d classification %q", i, r.Lines[i].Kind)
		}
	}
}

func TestNavigateSourceSafety(t *testing.T) {
	d := navFixture(t, navColumns())
	before, e := d.Search("We recorded")
	if e != nil {
		t.Fatal(e)
	}
	r, e := d.NavigatePage(t.Context(), 3)
	if e != nil {
		t.Fatal(e)
	}
	after, e := d.Search("We recorded")
	if e != nil || len(before.Matches) != 4 || len(after.Matches) != 4 {
		t.Fatal("lost search hits")
	}
	for i, a := range after.Matches {
		if !slices.Equal(a.CharacterIndices, before.Matches[i].CharacterIndices) || a.Region != before.Matches[i].Region {
			t.Fatal("source order changed")
		}
	}
	tampered := r.Lines[1].Source
	tampered.Text = "invented"
	if _, e := Reopen(d.path, tampered); e == nil {
		t.Fatal("accepted altered line")
	}
	if _, e := Reopen(navFixture(t, navColumns()+"\n").path, r.Lines[1].Source); e == nil {
		t.Fatal("accepted wrong source")
	}
	partial := navFixture(t, navColumns()+"q 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n")
	r, err := partial.NavigatePage(t.Context(), 3)
	if !errors.Is(err, ErrPartial) || len(r.Issues) == 0 || len(r.Lines)+len(r.Figures)+len(r.Order) != 0 {
		t.Fatal("silent omission", err)
	}
	rotated := openClipFixture(t, fixturePDF())
	r, err = rotated.NavigatePage(t.Context(), 3)
	if err != nil || r.OrderReason == "" || len(r.Order) != 0 {
		t.Fatal("rotation", err)
	}
	r, err = rotated.NavigatePage(t.Context(), 2)
	if err != nil || r.OrderReason == "" || len(r.Lines) != 0 {
		t.Fatal("blank", err)
	}
}

func TestNavigateTinyFooter(t *testing.T) {
	d := navFixture(t, navColumns()+"BT /F1 8 Tf 1 0 0 0.01 146 25.3 Tm (13) Tj ET\n")
	r, e := d.NavigatePage(t.Context(), 3)
	if e != nil || len(r.Order) != 0 || r.OrderReason == "" {
		t.Fatal("ignored collapsed projection")
	}
	for _, l := range r.Lines {
		if l.Source.Text == "13" {
			t.Fatal("unrenderable locator")
		}
	}
}

func TestNavigateCancelAtRender(t *testing.T) {
	d := navFixture(t, navColumns())
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	render := native.renderBitmap
	defer func() { native.renderBitmap = render }()
	native.renderBitmap = func(b, p uintptr, x, y, w, h, rotation, flags int32) {
		render(b, p, x, y, w, h, rotation, flags)
		cancel()
	}
	r, err := d.NavigatePage(ctx, 3)
	if !errors.Is(err, context.Canceled) || len(r.Lines) > 0 || len(r.Order) > 0 {
		t.Fatal("late cancellation", err)
	}
}

func TestNavigationExample(t *testing.T) {
	s := navColumns() + "q 120 0 0 75 42 85 cm /Im1 Do Q\n" + navText(42, 70, 9, "Figure 2. Sample distribution")
	d := navFixture(t, s)
	r, e := d.NavigatePage(t.Context(), 3)
	if e != nil || len(r.Order) != 8 || len(r.Figures) != 1 || r.Figures[0].Caption != 10 || r.Lines[0].Kind != "section" {
		t.Fatal("example navigation", r.OrderReason, e)
	}
	if name := os.Getenv("DOC_NAV_PDF"); name != "" {
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.Write(d.data)
		if e := f.Close(); err != nil || e != nil {
			t.Fatal(err, e)
		}
	}
}

func TestNavigationHeight(t *testing.T) {
	b := fixturePDFWithStream(false, "20 20 280 3500", navColumns())
	old := []byte("/MediaBox [0 0 300 300] /CropBox")
	b = bytes.Replace(b, old, []byte("/MediaBox[0 0 300 3600] /CropBox"), 1)
	b = bytes.Replace(b, []byte("/Rotate 90"), []byte("/Rotate  0"), 1)
	d := openClipFixture(t, b)
	r, e := d.NavigatePage(t.Context(), 3)
	if e != nil || len(r.Lines) != 0 || len(r.Order) > 0 || r.OrderReason == "" || r.Info.HeightPageUnits < 3400 {
		t.Fatal("over-height page", e)
	}
}

func TestNavigationCompetingCaptionDirections(t *testing.T) {
	img := "q 130 0 0 78 81 135 cm /Im1 Do Q\n"
	above := navText(81, 221, 8, "Figure 1. Upper panel")
	below := navText(81, 118, 8, "Figure 2. Lower panel")
	for _, tc := range []struct {
		name, stream string
		want         int
		ambiguous    bool
	}{
		{"unique", img + below, 1, false},
		{"above only", img + above, 0, false},
		{"opposite sides", img + above + below, 0, true},
		{"other column", img + navText(220, 221, 8, "Fig. 1. Plot") + below, 2, false},
		{"between images", img + "q 130 0 0 68 81 39 cm /Im1 Do Q\n" + below, 0, true},
		{"spans two captions", img + navText(81, 118, 8, "Fig. 2. West. Fig. 3. East."), 0, true},
		{"intervening material", img + navText(81, 130, 6, "Body text between") + below, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := navFixture(t, tc.stream)
			r, e := d.NavigatePage(t.Context(), 3)
			if e != nil || len(r.Figures) == 0 {
				t.Fatal(e)
			}
			for _, f := range r.Figures {
				if f.Caption != tc.want || f.Reason == "" || tc.ambiguous && !strings.Contains(f.Reason, "ambiguous") {
					t.Errorf("link %d %q", f.Caption, f.Reason)
				}
				if _, e := d.RenderRegionAtWidth(f.Source, 800); e != nil {
					t.Fatal(e)
				}
			}
		})
	}
}

func TestNavigationDetachedMaterial(t *testing.T) {
	for name, extra := range map[string]string{
		"numbered footnote": navText(31, 40, 6, "1 An observation below both columns."),
		"rules below prose": "q .6 w 26 74 m 274 74 l 26 96 m 274 96 l S Q\n",
		"outside crop":      navText(8, 26, 6, "**"),
	} {
		t.Run(name, func(t *testing.T) {
			d := navFixture(t, navColumns()+extra)
			r, e := d.NavigatePage(t.Context(), 3)
			if e != nil || len(r.Order) != 8 {
				t.Fatalf("wanted eight prose lines, got %d (%s), %v", len(r.Order), r.OrderReason, e)
			}
			for _, n := range r.Order {
				if r.Lines[n-1].Source.Region.Bottom < 180 {
					t.Fatal("non-body line in order")
				}
			}
			for _, l := range r.Lines {
				if _, e := Reopen(d.path, l.Source); e != nil {
					t.Fatal("bad locator", e)
				}
			}
		})
	}
}

func TestNavigationAdjacentCaptionColumn(t *testing.T) {
	// The upper image overlaps the tail of the label, but the label starts
	// in a different column. A horizontal intersection alone is insufficient.
	d := navFixture(t, "q 110 0 0 70 144 132 cm /Im1 Do Q\n"+navText(61, 117, 8, "Figure 1. Example with a long description"))
	r, e := d.NavigatePage(t.Context(), 3)
	if e != nil || len(r.Figures) != 1 || r.Figures[0].Caption != 0 {
		t.Fatal("offset label associated by intersection alone", e)
	}
}

func TestNavigationRulesEnclosingBody(t *testing.T) {
	d := navFixture(t, navColumns()+"q .6 w 24 245 m 275 245 l 24 184 m 275 184 l S Q\n")
	r, e := d.NavigatePage(t.Context(), 3)
	if e != nil || len(r.Order) > 0 {
		t.Fatal("grid boundary ignored", e)
	}
}

func TestNavigationOuterRulesAndDivider(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		want        int
	}{
		{"margin rules", "q .6 w 24 260 m 275 260 l 24 42 m 275 42 l S Q\n", 8},
		{"spanning break", navText(100, 211, 7, "2. Measurements across groups"), 0},
		{"inside and outside", "q .6 w 24 210 m 275 210 l 24 42 m 275 42 l S Q\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := navFixture(t, navColumns()+tc.extra)
			r, err := d.NavigatePage(t.Context(), 3)
			if err != nil || len(r.Order) != tc.want {
				t.Fatalf("order=%v reason=%s err=%v", r.Order, r.OrderReason, err)
			}
		})
	}
}

func TestNavigationScriptBoundaries(t *testing.T) {
	d := navFixture(t, navColumns())
	r, e := d.NavigatePage(t.Context(), 3)
	if e != nil || len(r.Order) != 8 {
		t.Fatal("control", e)
	}
	for _, tc := range []struct {
		name, txt string
		box       Region
		want      int
	}{
		{"running header", "عنوان", Region{30, 255, 70, 262}, 8},
		{"inside prose", "عنوان", Region{30, 210, 70, 216}, 0},
		{"near body", "عنوان", Region{30, 240, 70, 247}, 0},
		{"direction control", "\u202e", Region{30, 211, 70, 217}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := r
			page.Lines = append(slices.Clone(r.Lines), NavigationLine{Kind: "text", Source: Locator{Text: tc.txt, Region: tc.box}})
			order, _, why := page.columns()
			if len(order) != tc.want || slices.Contains(order, len(page.Lines)) {
				t.Fatalf("order=%v reason=%s", order, why)
			}
		})
	}
}

func TestNavigationOutOfCropMargins(t *testing.T) {
	crop := Region{20, 20, 280, 280}
	if !detachedMarginBox(Region{10, 22, 18, 26}, crop) {
		t.Fatal("missed disjoint margin")
	}
	for _, b := range []Region{{10, 22, 24, 26}, {10, 95, 16, 100}, {22, 28, 22, 30}, {22, 26, 29, 33}} {
		if detachedMarginBox(b, crop) {
			t.Fatal("ignored cropped, interior or degenerate geometry", b)
		}
	}
}
