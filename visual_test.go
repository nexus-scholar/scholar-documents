//go:build windows

package documents

import (
	"encoding/json"
	"image"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func assertVisualBox(t *testing.T, im image.Image, want image.Rectangle) {
	t.Helper()
	b := im.Bounds()
	got := image.Rectangle{Min: image.Pt(b.Max.X, b.Max.Y)}
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			r, g, bl, _ := im.At(x, y).RGBA()
			if r == 65535 && g == 0 && bl == 0 {
				if x < got.Min.X {
					got.Min.X = x
				}
				if y < got.Min.Y {
					got.Min.Y = y
				}
				if x+1 > got.Max.X {
					got.Max.X = x + 1
				}
				if y+1 > got.Max.Y {
					got.Max.Y = y + 1
				}
			}
		}
	}
	for _, delta := range []int{got.Min.X - want.Min.X, got.Min.Y - want.Min.Y, got.Max.X - want.Max.X, got.Max.Y - want.Max.Y} {
		if delta < -2 || delta > 2 {
			t.Fatalf("highlight box got %v want %v", got, want)
		}
	}
}

func TestVisualEvidenceOnImagePage(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "scan.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := d.MarkRegion(1, Region{90, 90, 150, 150})
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	d, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	im, err := d.RenderRegionAtWidth(loc, 1600)
	if err != nil {
		t.Fatal(err)
	}
	assertVisualBox(t, im, image.Rect(480, 800, 800, 1120))
	bad := loc
	bad.Region.Right = bad.CropBox.Right + 1
	if _, err = d.RenderRegionAtWidth(bad, 800); err == nil {
		t.Fatal("accepted out of bounds")
	}
	// Page 2 shares page 1's geometry. Editable metadata cannot authenticate
	// which of those pages the user originally selected.
	changedPage := loc
	changedPage.Page = 2
	if _, err = d.RenderRegionAtWidth(changedPage, 800); err != nil {
		t.Fatalf("same-geometry page is a valid editable record: %v", err)
	}
}

func TestVisualRegionTooSmallAtResolution(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "input.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	loc, err := d.MarkRegion(1, Region{40, 140, 40.01, 150})
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{800, 2400} {
		if _, err = d.RenderRegionAtWidth(loc, width); err == nil || !strings.Contains(err.Error(), "too small at this render resolution") {
			t.Fatalf("width %d: %v", width, err)
		}
	}
}

func TestVisualEvidenceValidation(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "fixture.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	for _, r := range []Region{{0, 0, 0, 1}, {0, 0, 1, 0}, {-1, 0, 1, 1}, {0, 0, math.NaN(), 1}, {0, 0, math.Inf(1), 1}} {
		if _, err := d.MarkRegion(1, r); err == nil {
			t.Fatalf("accepted invalid region %+v", r)
		}
	}
	loc, err := d.MarkRegion(3, Region{40, 100, 100, 150})
	if err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(loc)
	if err != nil {
		t.Fatal(err)
	}
	var restored VisualLocator
	if err = json.Unmarshal(data, &restored); err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{800, 1600} {
		im, err := d.RenderRegionAtWidth(restored, width)
		if err != nil {
			t.Fatal(err)
		}
		assertVisualBox(t, im, image.Rect(width*80/260, width*20/260, width*130/260, width*80/260))
	}
	changed := restored
	changed.Rotation = (changed.Rotation + 90) % 360
	if _, err = d.RenderRegionAtWidth(changed, 800); err == nil {
		t.Fatal("accepted rotation change")
	}
	changed = restored
	changed.Page = 1
	if _, err = d.RenderRegionAtWidth(changed, 800); err == nil {
		t.Fatal("accepted different page geometry")
	}
	other := filepath.Join(dir, "other.pdf")
	if err = os.WriteFile(other, fixturePDFWithBounds(false, "30 30 280 280"), 0600); err != nil {
		t.Fatal(err)
	}
	d2, err := Open(other)
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()
	if _, err = d2.RenderRegionAtWidth(restored, 800); err == nil {
		t.Fatal("accepted different document")
	}
	data = fixturePDF()
	data[len(data)-3] ^= 1
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RenderRegionAtWidth(restored, 800); err == nil {
		t.Fatal("accepted changed source")
	}
}
