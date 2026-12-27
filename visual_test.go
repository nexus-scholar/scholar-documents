//go:build windows

package documents

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
)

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
	if _, err = d.RenderRegionAtWidth(loc, 1600); err != nil {
		t.Fatal(err)
	}
	bad := loc
	bad.Region.Right = bad.CropBox.Right + 1
	if _, err = d.RenderRegionAtWidth(bad, 800); err == nil {
		t.Fatal("accepted out of bounds")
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
		if _, err = d.RenderRegionAtWidth(restored, width); err != nil {
			t.Fatal(err)
		}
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
