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
