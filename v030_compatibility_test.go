//go:build windows

package documents

import (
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
