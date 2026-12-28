//go:build windows

package documents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPreviousFilterLocatorRecheckedWithCurrentFilter(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "fixture.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r, err := d.Search("stable result")
	if err != nil || len(r.Matches) != 2 {
		t.Fatalf("search: %v", err)
	}
	legacy := r.Matches[1]
	legacy.FilterRevision = previousFilterRevision
	legacy.Provenance.FilterRevision = previousFilterRevision
	if _, err := Reopen(p, legacy); err != nil {
		t.Fatalf("valid previous locator: %v", err)
	}
	if _, err := d.RenderHighlight(legacy); err != nil {
		t.Fatalf("render previous locator: %v", err)
	}
	legacy.ContextAfter += " changed"
	if _, err := Reopen(p, legacy); err == nil {
		t.Fatal("accepted mismatched previous locator")
	}
	if _, err := d.RenderHighlight(legacy); err == nil {
		t.Fatal("rendered mismatched previous locator")
	}
}

func TestPreviousVisibleLocatorWithNowHiddenContextReopens(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "crop.pdf")
	stream := "BT /F1 14 Tf 40 100 Td (-12.5 mg 999) Tj ET\n"
	if err := os.WriteFile(p, fixturePDFWithStream(false, "20 20 100 280", stream), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	r, err := d.Search("-12.5 mg")
	if err != nil || len(r.Matches) != 1 {
		t.Fatalf("search: %v", err)
	}
	legacy := r.Matches[0]
	legacy.FilterRevision = previousFilterRevision
	legacy.Provenance.FilterRevision = previousFilterRevision
	legacy.ContextAfter = " 999"
	if _, err := Reopen(p, legacy); err != nil {
		t.Fatalf("valid previous selection with historical context: %v", err)
	}
	if _, err := d.RenderHighlight(legacy); err != nil {
		t.Fatalf("render valid previous selection: %v", err)
	}
	legacy.ContextAfter = " 998"
	if _, err := Reopen(p, legacy); err == nil {
		t.Fatal("accepted altered historical context")
	}
	// A v6-shaped locator for the old out-of-crop suffix must not reopen.
	lock.Lock()
	page, err := d.page(3)
	if err != nil {
		lock.Unlock()
		t.Fatal(err)
	}
	data, err := inspectPageWithPreviousContext(context.Background(), page, legacy.CropBox, true)
	native.closePage(page)
	lock.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	pos := -1
	for i := 0; i+3 <= len(data.previousText); i++ {
		if string(data.previousText[i:i+3]) == "999" {
			pos = i
			break
		}
	}
	if pos < 0 {
		t.Fatal("synthetic previous text lacks suffix")
	}
	suffix := r.Matches[0]
	suffix.FilterRevision = previousFilterRevision
	suffix.Provenance.FilterRevision = previousFilterRevision
	suffix.Text = "999"
	suffix.CharacterIndices = append([]int(nil), data.previousIndexes[pos:pos+3]...)
	suffix.ContextBefore = string(data.previousText[max(0, pos-16):pos])
	suffix.ContextAfter = string(data.previousText[pos+3 : min(len(data.previousText), pos+19)])
	suffix.Region, suffix.Visibility, err = selectionGeometry(data, suffix.CharacterIndices)
	if err != nil {
		t.Fatal(err)
	}
	suffix.Provenance.Visibility = suffix.Visibility
	if _, err = Reopen(p, suffix); err == nil {
		t.Fatal("reopened old hidden suffix")
	}
	if _, err = d.RenderHighlight(suffix); err == nil {
		t.Fatal("rendered old hidden suffix")
	}
}
