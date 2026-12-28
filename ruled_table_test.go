//go:build windows

package documents

import (
	"context"
	"errors"
	"fmt"
	"image"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestRuledGridSynthetic(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	stream := "q 1 w 25 100 250 150 re 150 100 m 150 250 l 25 150 m 275 150 l 25 200 m 275 200 l S Q\n" +
		"BT /F1 10 Tf 35 220 Td (Measure) Tj ET\nBT /F1 10 Tf 165 220 Td (mg) Tj ET\n" +
		"BT /F1 10 Tf 35 170 Td (Control) Tj ET\nBT /F1 10 Tf 165 170 Td (-12.5 mg) Tj ET\n" +
		"BT /F1 10 Tf 35 120 Td (Control) Tj ET\nBT /F1 10 Tf 165 120 Td (-12.5 mg) Tj ET\nBT /F1 8 Tf 35 75 Td (Note: approximate) Tj ET\n"
	b := fixturePDFWithStream(false, "20 20 280 280", stream)
	// This first slice accepts unrotated pages only.
	b = []byte(strings.ReplaceAll(string(b), "/Rotate 90", "/Rotate 0 "))
	path := filepath.Join(t.TempDir(), "grid.pdf")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	got, err := d.SuggestRuledTable(context.Background(), 3)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Cells) != 6 || got.Cells[0].Text != "Measure" || got.Cells[1].Text != "mg" || got.Cells[2].Text != "Control" || got.Cells[3].Text != "-12.5 mg" || got.Cells[5].Text != "-12.5 mg" || !strings.Contains(got.PageText, "Note: approximate") {
		t.Fatalf("unexpected result: %+v", got)
	}
	if got.Cells[3].Source.Region == got.Cells[5].Source.Region {
		t.Fatal("repeated values have same region")
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	im, err := reopened.RenderRegionAtWidth(got.Cells[3].Source, 800)
	if err != nil {
		t.Fatal(err)
	}
	assertVisualBox(t, im, image.Rect(400, 246, 785, 400))
	if im.Bounds().Dx() != 800 {
		t.Fatalf("wrong render dimensions: %v", im.Bounds())
	}
	if err := os.WriteFile(path, append(b, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := reopened.RenderRegionAtWidth(got.Cells[3].Source, 800); err == nil {
		t.Fatal("rendered changed source")
	}
}

func TestRuledGridAbstainsAndCancellation(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	stream := "q 1 w 25 100 250 150 re 150 100 m 150 250 l 25 150 m 275 150 l 25 200 m 275 200 l S Q\nBT /F1 10 Tf 145 170 Td (crossing) Tj ET\n"
	b := []byte(strings.ReplaceAll(string(fixturePDFWithStream(false, "20 20 280 280", stream)), "/Rotate 90", "/Rotate 0 "))
	path := filepath.Join(t.TempDir(), "grid.pdf")
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	out, err := d.SuggestRuledTable(context.Background(), 3)
	if err != nil || len(out.Cells) != 0 || !strings.Contains(out.Reason, "crosses") {
		t.Fatalf("got %+v %v", out, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err = d.SuggestRuledTable(ctx, 3)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(out, RuledTable{}) {
		t.Fatalf("cancel: %+v %v", out, err)
	}
	if err := os.WriteFile(path, append(b, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	out, err = d.SuggestRuledTable(context.Background(), 3)
	if err == nil || !reflect.DeepEqual(out, RuledTable{}) {
		t.Fatalf("changed source: %+v %v", out, err)
	}
}

func TestRuledGridAbstainsMissingRuleAndRotation(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	stream := "q 1 w 25 100 250 150 re 150 100 m 150 180 l 25 150 m 275 150 l 25 200 m 275 200 l S Q\n"
	for _, rotated := range []bool{false, true} {
		b := fixturePDFWithStream(false, "20 20 280 280", stream)
		if !rotated {
			b = []byte(strings.ReplaceAll(string(b), "/Rotate 90", "/Rotate 0 "))
		}
		d := openClipFixture(t, b)
		out, err := d.SuggestRuledTable(context.Background(), 3)
		if err != nil || len(out.Cells) != 0 || out.Reason == "" {
			t.Fatalf("rotated %v: %+v %v", rotated, out, err)
		}
	}
}

func TestRuledGridCancellationDuringRender(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	b := []byte(strings.ReplaceAll(string(fixturePDFWithStream(false, "20 20 280 280", "q 1 w 25 100 250 150 re 150 100 m 150 250 l 25 150 m 275 150 l 25 200 m 275 200 l S Q\n")), "/Rotate 90", "/Rotate 0 "))
	d := openClipFixture(t, b)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	original := native.renderBitmap
	defer func() { native.renderBitmap = original }()
	native.renderBitmap = func(b, p uintptr, x, y, w, h, r, f int32) { original(b, p, x, y, w, h, r, f); cancel() }
	out, err := d.SuggestRuledTable(ctx, 3)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(out, RuledTable{}) {
		t.Fatalf("cancel returned %+v %v", out, err)
	}
}

func TestRuledGridPartialCoverage(t *testing.T) {
	source := reviewPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 200 200] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type3 /FontBBox [-250 -250 850 950] /FontMatrix [0.001 0 0 0.001 0.25 0] /CharProcs << /A 6 0 R >> /Encoding << /Type /Encoding /Differences [65 /A] >> /FirstChar 65 /LastChar 65 /Widths [600] /Resources << >> >>",
		reviewStream("q 120 20 60 160 re W n BT /F1 70 Tf 1 0 0 1 80 75 Tm (AA) Tj ET Q\n"),
		reviewStream("600 0 d0\n-250 0 700 700 re f\n"),
	})
	d := openClipFixture(t, source)
	out, err := d.SuggestRuledTable(context.Background(), 1)
	if !errors.Is(err, ErrPartial) || len(out.Issues) == 0 || len(out.Cells) != 0 {
		t.Fatalf("partial %+v %v", out, err)
	}
}

func TestRuledGridShortControl(t *testing.T) {
	var body strings.Builder
	rows := [][2]string{{"Group one climate data", "Recorded at eastern sites"}, {"Group two rainfall data", "Reported for inland sites"}, {"Group three salinity data", "Detected in coastal sites"}}
	for i, row := range rows {
		fmt.Fprintf(&body, "BT /F1 9 Tf 30 %d Td (%s) Tj ET\nBT /F1 9 Tf 165 %d Td (%s) Tj ET\n", 220-14*i, row[0], 220-14*i, row[1])
	}
	grid := "q 0.5 w 25 185 250 46 re 150 185 m 150 231 l 25 199 m 275 199 l 25 213 m 275 213 l S Q\n"
	b := []byte(strings.ReplaceAll(string(fixturePDFWithStream(false, "20 20 280 280", grid+body.String())), "/Rotate 90", "/Rotate 0 "))
	d := openClipFixture(t, b)
	out, err := d.SuggestRuledTable(context.Background(), 3)
	if err != nil || len(out.Cells) != 6 || out.Cells[3].Text != rows[1][1] {
		t.Fatalf("short grid: %+v %v", out, err)
	}
}

func TestRuledGridEmptyAbstains(t *testing.T) {
	grid := "q 1 w 25 100 250 150 re 150 100 m 150 250 l 25 150 m 275 150 l 25 200 m 275 200 l S Q\n"
	b := []byte(strings.ReplaceAll(string(fixturePDFWithStream(false, "20 20 280 280", grid)), "/Rotate 90", "/Rotate 0 "))
	d := openClipFixture(t, b)
	out, err := d.SuggestRuledTable(context.Background(), 3)
	if err != nil || len(out.Cells) != 0 || !strings.Contains(out.Reason, "no extracted") {
		t.Fatalf("empty grid: %+v %v", out, err)
	}
}

func ruledValueFixture(t *testing.T, value, overlay string) *Document {
	t.Helper()
	const grid = "q 1 w 25 100 250 150 re 150 100 m 150 250 l 25 150 m 275 150 l 25 200 m 275 200 l S Q\n"
	stream := grid + "BT /F1 10 Tf 165 170 Td (" + value + ") Tj ET " + overlay + "\n"
	b := fixturePDFWithStream(false, "20 20 280 280", stream)
	return openClipFixture(t, []byte(strings.ReplaceAll(string(b), "/Rotate 90", "/Rotate 0 ")))
}

func TestRuledGridSignPaint(t *testing.T) {
	for _, covered := range []bool{false, true} {
		overlay := ""
		if covered {
			overlay = "1 g 164 169 4 12 re f"
		}
		d := ruledValueFixture(t, "-12.5 mg", overlay)
		out, err := d.SuggestRuledTable(context.Background(), 3)
		if err != nil {
			t.Fatal(err)
		}
		p, err := d.page(3)
		if err != nil {
			t.Fatal(err)
		}
		defer native.closePage(p)
		for _, w := range []int{800, 1600} {
			pix, err := bitmap(p, w, w)
			if err != nil {
				t.Fatal(err)
			}
			// Independent windows from the authored sign and digit positions in the crop.
			sign, digits := 0, 0
			for y := 99 * w / 260; y < 111*w/260; y++ {
				for x := 144 * w / 260; x < 175*w/260; x++ {
					if pix[4*(y*w+x)] < 240 {
						if x < 148*w/260 {
							sign++
						} else {
							digits++
						}
					}
				}
			}
			t.Logf("width %d covered %t sign pixels %d, remaining ink %d", w, covered, sign, digits)
			if (sign == 0) != covered || digits == 0 {
				t.Fatal("invalid visibility control")
			}
		}
		if covered {
			if len(out.Cells) != 0 || out.PageText != "" || out.Reason == "" || out.PageSource.Page != 3 {
				t.Fatalf("covered sign: %+v", out)
			}
		} else if len(out.Cells) != 6 || out.Cells[3].Text != "-12.5 mg" {
			t.Fatalf("visible sign: %+v", out)
		}
	}
}

func TestRuledGridUnsupportedInterior(t *testing.T) {
	for _, tc := range []struct{ name, value, overlay string }{
		{"divider", "-12.5 mg", "0.5 w 210 150 m 210 170 l S"},
		{"decimal", "-12.5 mg", "1 g 179.5 169 2.5 3 re f"},
		{"unit prefix", "-12.5 mg", "1 g 190 169 9 12 re f"},
		{"partial plus", "+12.5 mg", "1 g 167 173.5 2 2 re f"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := ruledValueFixture(t, tc.value, tc.overlay)
			out, err := d.SuggestRuledTable(context.Background(), 3)
			if err != nil || len(out.Cells) != 0 || out.Reason == "" {
				t.Fatalf("ambiguous interior: %+v %v", out, err)
			}
		})
	}
}

func TestRuledGridPaintInterruption(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		cancelAt int
	}{
		{"cancel isolated render", 2}, {"cancel high resolution", 3}, {"disable fails", 0}, {"restore fails", 0},
	} {
		mode := tc.mode
		t.Run(mode, func(t *testing.T) {
			d := ruledValueFixture(t, "-12.5 mg", "1 g 10 10 2 2 re f")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			render, set := native.renderBitmap, native.setActive
			defer func() { native.renderBitmap, native.setActive = render, set }()
			renders, disabled, restored := 0, 0, 0
			native.renderBitmap = func(b, p uintptr, x, y, w, h, r, f int32) {
				render(b, p, x, y, w, h, r, f)
				renders++
				if renders == tc.cancelAt {
					cancel()
				}
			}
			native.setActive = func(obj uintptr, on int32) int32 {
				if on == 0 {
					if mode == "disable fails" && disabled == 1 {
						return 0
					}
					disabled++
				} else {
					restored++
				}
				ok := set(obj, on)
				if mode == "restore fails" && on == 1 && restored == 1 {
					return 0
				}
				return ok
			}
			out, err := d.SuggestRuledTable(ctx, 3)
			if err == nil || !reflect.DeepEqual(out, RuledTable{}) || disabled == 0 || disabled != restored {
				t.Fatalf("err=%v, results=%d, disabled=%d, restored=%d", err, len(out.Cells), disabled, restored)
			}
			if tc.cancelAt > 0 && (!errors.Is(err, context.Canceled) || renders != tc.cancelAt) {
				t.Fatalf("cancellation: %v after %d renders", err, renders)
			}
			native.renderBitmap, native.setActive = render, set
			retry, err := d.SuggestRuledTable(context.Background(), 3)
			if err != nil || len(retry.Cells) != 6 || retry.Cells[3].Text != "-12.5 mg" {
				t.Fatalf("retry: %v %s", err, retry.Reason)
			}
		})
	}
}

func TestRuledGridLocalizesSeparateRules(t *testing.T) {
	const grid = "q 0.5 w 25 100 150 60 re 100 100 m 100 160 l 25 120 m 175 120 l 25 140 m 175 140 l S Q\n"
	const value = "BT /F1 9 Tf 110 128 Td (-3.5 mg) Tj ET\n"
	for _, tc := range []struct {
		name, extra string
		offer       bool
	}{
		{"page header and margin", "q 1 w 22 260 m 270 260 l 220 70 m 220 240 l S Q\n", true},
		{"second grid", "q 1 0 0 1 0 90 cm " + grid + " Q\n", false},
		{"extended vertical divider", "q 1 w 100 160 m 100 185 l S Q\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := fixturePDFWithStream(false, "20 20 280 280", grid+value+tc.extra)
			d := openClipFixture(t, []byte(strings.ReplaceAll(string(b), "/Rotate 90", "/Rotate 0 ")))
			got, err := d.SuggestRuledTable(context.Background(), 3)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.offer {
				if len(got.Cells) != 0 || got.Reason == "" {
					t.Fatal("ambiguous grid offered")
				}
				return
			}
			if len(got.Cells) != 6 || got.Cells[3].Text != "-3.5 mg" {
				t.Fatalf("expected signed value in localized grid: %s", got.Reason)
			}
			for _, w := range []int{800, 1600} {
				im, err := d.RenderRegionAtWidth(got.Cells[3].Source, w)
				if err != nil {
					t.Fatal(err)
				}
				assertVisualBox(t, im, image.Rect(80*w/260, 140*w/260, 155*w/260, 160*w/260))
			}
		})
	}
}

func TestRuledGridOversizedCompetitor(t *testing.T) {
	const first = "q 0.5 w 25 100 150 60 re 100 100 m 100 160 l 25 120 m 175 120 l 25 140 m 175 140 l S Q\nBT /F1 9 Tf 110 128 Td (-3.5 mg) Tj ET\n"
	for _, tc := range []struct{ cols, rows int }{{15, 3}, {16, 3}, {3, 31}, {3, 32}, {16, 1}} {
		t.Run(fmt.Sprintf("%dx%d", tc.cols, tc.rows), func(t *testing.T) {
			var second strings.Builder
			second.WriteString("q 0.5 w 25 190 240 60 re ")
			for j := 1; j < tc.rows; j++ {
				y := 190 + float64(60*j)/float64(tc.rows)
				fmt.Fprintf(&second, "25 %.3f m 265 %.3f l ", y, y)
			}
			for j := 1; j < tc.cols; j++ {
				x := 25 + j*240/tc.cols
				fmt.Fprintf(&second, "%d 190 m %d 250 l ", x, x)
			}
			second.WriteString("S Q\nBT /F1 9 Tf 28 197 Td (5) Tj ET\n")
			b := fixturePDFWithStream(false, "20 20 280 280", first+second.String())
			d := openClipFixture(t, []byte(strings.ReplaceAll(string(b), "/Rotate 90", "/Rotate 0 ")))
			got, err := d.SuggestRuledTable(context.Background(), 3)
			if tc.rows == 1 {
				// The extra strokes only form a single row, not a competing grid.
				if err != nil || len(got.Cells) != 6 || got.Cells[3].Text != "-3.5 mg" {
					t.Fatalf("one-axis competitor blocked valid table: %v %s", err, got.Reason)
				}
				return
			}
			if err != nil || len(got.Cells) != 0 || got.Reason != "no unique complete ruled grid" {
				t.Fatalf("second grid ignored: %d cells, reason %q, err %v", len(got.Cells), got.Reason, err)
			}
		})
	}
}

func TestRuledGridSmallSignedCells(t *testing.T) {
	// Shift the entire table by fractions of a pixel. Check independently
	// authored PDF coordinates, without using the detector's pixel indices.
	for i, value := range []string{"-1.25 mg/L", "+0.03 mmol/L", "-2.0e-3 g", "0.05 %"} {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			offset := float64(i) * 0.13
			stream := fmt.Sprintf("q 1 0 0 1 %.3f %.3f cm %.2f w 25 100 150 30 re 100 100 m 100 130 l 25 110 m 175 110 l 25 120 m 175 120 l S Q\nBT /F1 5 Tf 110 113 Td (%s) Tj ET\n", offset, offset, 0.3+0.2*float64(i), value)
			b := fixturePDFWithStream(false, "20 20 280 280", stream)
			d := openClipFixture(t, []byte(strings.ReplaceAll(string(b), "/Rotate 90", "/Rotate 0 ")))
			got, err := d.SuggestRuledTable(context.Background(), 3)
			if err != nil || len(got.Cells) != 6 || got.Cells[3].Text != value {
				t.Fatalf("value lost: %v %s", err, got.Reason)
			}
			// Verify the known signed text lies inside the returned cell.
			box := got.Cells[3].Source.Region
			if box.Left >= 110 || box.Right <= 140 || box.Bottom >= 113 || box.Top <= 118 {
				t.Fatalf("value outside its cell: %+v", box)
			}
			// The detector quantizes rule centers at 800, even at larger zoom.
			// Bound the known displacement independently of render rounding.
			for _, delta := range []float64{box.Left - 100 - offset, box.Bottom - 110 - offset, box.Right - 175 - offset, box.Top - 120 - offset} {
				if delta < -1.5*260/800 || delta > 1.5*260/800 {
					t.Fatalf("rule displaced beyond detection tolerance: %v", delta)
				}
			}
			for _, width := range []int{800, 1600} {
				im, err := d.RenderRegionAtWidth(got.Cells[3].Source, width)
				if err != nil {
					t.Fatal(err)
				}
				toPx := func(z float64) int { return int(z*float64(width)/260 + 0.5) }
				assertVisualBox(t, im, image.Rect(toPx(box.Left-20), toPx(280-box.Top), toPx(box.Right-20), toPx(280-box.Bottom)))
			}
		})
	}
}
