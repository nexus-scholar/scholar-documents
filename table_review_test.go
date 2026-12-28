//go:build windows

package documents

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
)

// Original synthetic measurements on a page cropped by 20 units on each side.
func measurementStream(top int, rules bool) string {
	var b strings.Builder
	if rules {
		for _, y := range []int{top + 13, top - 5, top - 54} {
			fmt.Fprintf(&b, "q 0.5 w 30 %d m 265 %d l S Q\n", y, y)
		}
	}
	for i, row := range [][]string{{"Site", "Mass", "Flux"}, {"East", "-12.5 mg", "+1.2E-3 W"}, {"West", "0.25 mg", "2.4e+5 W"}, {"East", "-12.5 mg", "0.013 W"}} {
		for j, x := range []int{35, 110, 195} {
			fmt.Fprintf(&b, "BT /F1 10 Tf %d %d Td (%s) Tj ET\n", x, top-16*i, row[j])
		}
	}
	return b.String()
}

func measurementDoc(t *testing.T, stream string) *Document {
	t.Helper()
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	return openClipFixture(t, []byte(strings.ReplaceAll(string(fixturePDFWithStream(false, "20 20 280 280", stream)), "/Rotate 90", "/Rotate 0 ")))
}

func TestSuggestTablesMeasurements(t *testing.T) {
	for _, rules := range []bool{false, true} {
		d := measurementDoc(t, measurementStream(230, rules))
		out, err := d.SuggestTables(t.Context(), 3)
		if err != nil || len(out.Tables) != 1 {
			t.Fatalf("rules=%v %v %s tables=%d", rules, err, out.Reason, len(out.Tables))
		}
		tab := out.Tables[0]
		if len(tab.Cells) != 12 || tab.Kind != map[bool]string{true: "rule-pair", false: "whitespace"}[rules] {
			t.Fatalf("rules=%v kind=%s cells=%d reason=%s", rules, tab.Kind, len(tab.Cells), tab.Reason)
		}
		for i, want := range []string{"Site", "Mass", "Flux", "East", "-12.5 mg", "+1.2E-3 W", "West", "0.25 mg", "2.4e+5 W", "East", "-12.5 mg", "0.013 W"} {
			c := tab.Cells[i]
			if c.Text != want || c.Row != 1+i/3 || c.Column != 1+i%3 || c.Source.Page != 3 || c.Source.Digest != d.digest || c.Source.CropBox.Left != 20 || !validVisualRegion(c.Source.Region, tab.Source.Region) {
				t.Fatalf("%d %q %v", i, c.Text, c.Source.Region)
			}
			if i >= 3 && i%3 != 0 && (c.RowHeader != i-i%3+1 || c.ColumnHeader != i%3+1) {
				t.Fatalf("bad header links %d", i)
			}
		}
		if tab.Cells[4].Source.Region.Bottom <= tab.Cells[10].Source.Region.Top {
			t.Fatal("repeated value drift")
		}
		for _, w := range []int{800, 1600} {
			for _, loc := range []VisualLocator{tab.Source, tab.Cells[4].Source, tab.Cells[10].Source} {
				if _, err := d.RenderRegionAtWidth(loc, w); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
}

func TestSuggestTablesUnsafeValues(t *testing.T) {
	base := measurementStream(230, true)
	for name, stream := range map[string]string{
		"sign":          base + "1 g 109 213 5 12 re f\n",
		"decimal":       base + "1 g 124 213 4 4 re f\n",
		"unit":          base + "1 g 135 210 16 15 re f\n",
		"extra sign":    strings.ReplaceAll(base, "-12.5", "12.5") + "0 g 105 217 4 1 re f\n",
		"split":         strings.Replace(base, "(-12.5 mg)", "(-) Tj ET BT /F1 10 Tf 114 214 Td (12.5 mg)", 1),
		"malformed":     strings.Replace(base, "+1.2E-3", "+1.2E-", 1),
		"missing":       strings.Replace(base, "(0.25 mg)", "()", 1),
		"merged header": strings.Replace(base, "(Flux)", "()", 1),
		"superscript":   base + "BT /F1 6 Tf 242 218 Td (2) Tj ET\n",
	} {
		t.Run(name, func(t *testing.T) {
			out, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
			if err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != 0 || out.Tables[0].Reason == "" {
				t.Fatalf("err=%v regions=%d, unsafe text or missing review region", err, len(out.Tables))
			}
		})
	}
}

func TestSuggestTablesSeparateBodies(t *testing.T) {
	for _, rules := range []bool{true, false} {
		d := measurementDoc(t, measurementStream(250, rules)+measurementStream(130, rules))
		out, err := d.SuggestTables(t.Context(), 3)
		if err != nil || len(out.Tables) != 2 || out.Tables[0].Source.Region.Bottom <= out.Tables[1].Source.Region.Top {
			t.Fatalf("rules=%v count=%d %v", rules, len(out.Tables), err)
		}
	}
}

func TestSuggestTablesProseAndState(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 5; i++ {
		fmt.Fprintf(&b, "BT /F1 9 Tf 35 %d Td (Results for row %d) Tj ET BT /F1 9 Tf 165 %d Td (from sample %d) Tj ET\n", 220-16*i, i, 220-16*i, i)
	}
	d := measurementDoc(t, b.String())
	for _, page := range []int{1, 2, 3} {
		out, err := d.SuggestTables(t.Context(), page)
		if err != nil || len(out.Tables) != 0 || out.Reason == "" {
			t.Fatalf("prose or blank %d: %v %d", page, err, len(out.Tables))
		}
	}
	between := "q .5 w 30 235 m 265 235 l 30 145 m 265 145 l S Q\n"
	if res, err := measurementDoc(t, between+b.String()).SuggestTables(t.Context(), 3); err != nil || len(res.Tables) != 0 {
		t.Fatalf("prose between rules: %d %v", len(res.Tables), err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if out, err := d.SuggestTables(ctx, 3); !errors.Is(err, context.Canceled) || len(out.Tables) != 0 {
		t.Fatal("cancel")
	}
	if err := os.WriteFile(d.path, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := d.SuggestTables(t.Context(), 3); err == nil || len(out.Tables) != 0 {
		t.Fatal("stale source")
	}
}

func TestSuggestTablesLocalRules(t *testing.T) {
	base := measurementStream(230, true)
	for _, tc := range []struct {
		name, extra string
		want        int
	}{
		{"vertical dividers", "q .5 w 90 176 m 90 243 l 180 176 m 180 243 l S Q\n", 12},
		{"short divider", "q .5 w 90 176 m 90 213 l S Q\n", 0},
		{"divider and overpaint", "q .5 w 90 176 m 90 243 l S Q 1 g 109 213 5 12 re f\n", 0},
		{"competing label", "BT /F1 9 Tf 100 239 Td (Group) Tj ET\n", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := measurementDoc(t, base+tc.extra).SuggestTables(t.Context(), 3)
			if err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != tc.want {
				t.Fatalf("err=%v count=%d wrong cell result", err, len(out.Tables))
			}
		})
	}
}

func TestSuggestTablesDenseGrid(t *testing.T) {
	var b strings.Builder
	for i := 0; i <= 32; i++ {
		y := 260 - 7*i
		fmt.Fprintf(&b, "q .4 w 30 %d m 265 %d l S Q\n", y, y)
		if i < 32 {
			fmt.Fprintf(&b, "BT /F1 5 Tf 35 %d Td (Site) Tj ET BT /F1 5 Tf 160 %d Td (1.2) Tj ET\n", y-5, y-5)
		}
	}
	out, err := measurementDoc(t, b.String()).SuggestTables(t.Context(), 3)
	if err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != 0 || out.Tables[0].Source.Region != (Region{30, 36, 265, 260}) {
		t.Fatalf("dense grid: %v count=%d %s", err, len(out.Tables), out.Reason)
	}
}

func TestSuggestTablesCancelPaint(t *testing.T) {
	d := measurementDoc(t, measurementStream(230, false))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	old := native.renderBitmap
	defer func() { native.renderBitmap = old }()
	calls := 0
	native.renderBitmap = func(b, p uintptr, x, y, w, h, r, f int32) {
		old(b, p, x, y, w, h, r, f)
		calls++
		if calls == 2 {
			cancel()
		}
	}
	if out, err := d.SuggestTables(ctx, 3); !errors.Is(err, context.Canceled) || len(out.Tables) > 0 || calls != 2 {
		t.Fatalf("cancellation %v calls %d", err, calls)
	}
	native.renderBitmap = old
	if out, err := d.SuggestTables(t.Context(), 3); err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != 12 {
		t.Fatalf("subsequent call %v", err)
	}
}

func TestSuggestTablesWhitespaceSafety(t *testing.T) {
	base := measurementStream(230, false)
	for name, stream := range map[string]string{
		"multilevel":       base + "BT /F1 10 Tf 110 245 Td (Group) Tj ET\n",
		"overlay":          base + "1 g 109 213 5 12 re f\n",
		"duplicate header": base + "BT /F1 10 Tf 110 230 Td (Other) Tj ET\n",
		"no heading":       strings.Replace(base, "(Flux)", "()", 1),
	} {
		t.Run(name, func(t *testing.T) {
			res, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			for _, tab := range res.Tables {
				if len(tab.Cells) > 0 {
					t.Error("unsafe values")
				}
			}
		})
	}
}

func TestSuggestTablesLiteralAndReopen(t *testing.T) {
	stream := strings.ReplaceAll(measurementStream(230, true), "0.25 mg", "-0,25 mg")
	d := measurementDoc(t, stream)
	res, err := d.SuggestTables(t.Context(), 3)
	if err != nil || len(res.Tables) != 1 || len(res.Tables[0].Cells) != 12 {
		t.Fatalf("decimal comma: %v", err)
	}
	c := res.Tables[0].Cells[7]
	if c.Text != "-0,25 mg" || c.Source.Region.Left < 109 || c.Source.Region.Right > 155 || c.Source.Region.Bottom < 195 || c.Source.Region.Top > 207 {
		t.Fatalf("wrong literal/position: %v", c)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	fresh, err := Open(d.path)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	if _, err = fresh.RenderRegionAtWidth(c.Source, 1600); err != nil {
		t.Fatal(err)
	}
	if _, err = measurementDoc(t, stream+"% different bytes\n").RenderRegionAtWidth(c.Source, 800); err == nil {
		t.Fatal("wrong PDF accepted")
	}
}

func TestSuggestTablesUnsupported(t *testing.T) {
	d := measurementDoc(t, measurementStream(230, true))
	if _, err := d.SuggestTables(nil, 3); err == nil {
		t.Fatal("nil context")
	}
	if _, err := d.SuggestTables(t.Context(), 0); err == nil {
		t.Fatal("page zero")
	}
	rot := openClipFixture(t, fixturePDFWithStream(false, "20 20 280 280", measurementStream(230, true)))
	if out, err := rot.SuggestTables(t.Context(), 3); err != nil || out.Reason == "" || len(out.Tables) != 0 {
		t.Fatal("rotation")
	}
	clipped := measurementDoc(t, measurementStream(230, true)+"q 100 80 40 20 re W n BT /F1 10 Tf 110 85 Td (prefix suffix) Tj ET Q\n")
	if out, err := clipped.SuggestTables(t.Context(), 3); !errors.Is(err, ErrPartial) || len(out.Issues) == 0 || len(out.Tables) != 0 {
		t.Fatalf("partial coverage %v", err)
	}
}
