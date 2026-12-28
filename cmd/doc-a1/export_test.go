//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A consumer can replace a source while the CLI is blocked on its report.
type replacingWriter struct {
	bytes.Buffer
	path string
}

func (w *replacingWriter) Write(data []byte) (int, error) {
	if err := os.WriteFile(w.path, []byte("changed during report"), 0600); err != nil {
		return 0, err
	}
	return w.Buffer.Write(data)
}

func TestEvidenceChecksSourceAfterReport(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium unavailable")
	}
	dir := t.TempDir()
	p, dest := filepath.Join(dir, "study.pdf"), filepath.Join(dir, "hit.json")
	if err := os.WriteFile(p, fixture(), 0600); err != nil {
		t.Fatal(err)
	}
	out := replacingWriter{path: p}
	err := evidenceCommand([]string{"-save", dest, "-hit", "2", p, "1", "repeated evidence"}, &out)
	if !json.Valid(out.Bytes()) {
		t.Fatal("expected a complete report before replacement")
	}
	if err == nil {
		t.Fatal("export succeeded after source changed")
	}
	if _, e := os.Stat(dest); !os.IsNotExist(e) {
		t.Fatal("stale locator published")
	}
}

func TestSelectRejectsUnrenderableHit(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium unavailable")
	}
	p := filepath.Join(t.TempDir(), "tiny.pdf")
	// The second occurrence has a nonzero PDF box
	// but a subpixel height at the 800 px default reopen width.
	data := fixtureWithExtra("BT /F1 8 Tf 1 0 0 0.01 40 250.3 Tm (tiny) Tj ET\nBT /F1 8 Tf 1 0 0 0.01 40 25.5 Tm (tiny) Tj ET\n")
	if err := os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	dest := p + ".json"
	if err := run([]string{"doc-a1", "select", p, "tiny", dest}); err == nil {
		t.Fatal("published unusable locator")
	} else if !strings.Contains(err.Error(), "highlight") {
		t.Fatal(err)
	}
	if _, e := os.Stat(dest); !os.IsNotExist(e) {
		t.Fatal("unusable locator published")
	}
}
func TestBoundedLocatorReads(t *testing.T) {
	dir := t.TempDir()
	name := filepath.Join(dir, "large.json")
	data := append([]byte("{}"), bytes.Repeat([]byte(" "), 8<<20)...)
	if err := os.WriteFile(name, data, 0600); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"reopen", "reopen-region", "reopen-ocr"} {
		out := name + ".png"
		err := run([]string{"doc-a1", mode, filepath.Join(dir, "missing.pdf"), name, out})
		if err == nil || !strings.Contains(err.Error(), "locator exceeds limit") {
			t.Errorf("%s: %v", mode, err)
		}
		if _, e := os.Stat(out); !os.IsNotExist(e) {
			t.Fatal("oversized input published a render")
		}
	}
}
