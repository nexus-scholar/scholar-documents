//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	documents "github.com/nexus-scholar/scholar-documents"
)

func TestEvidenceCommand(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium unavailable")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "résultat دراسة.pdf")
	if err := os.WriteFile(p, fixture(), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	dest := filepath.Join(dir, "hit.json")
	args := []string{"-hit", "02", "-save", dest, p, "1", "repeated evidence"}
	if e := evidenceCommand(append([]string{"-lang", "fra+ara"}, args...), &out); !errors.Is(e, documents.ErrPartial) {
		t.Fatal(e)
	}
	var r documents.EvidenceReport
	if json.Unmarshal(out.Bytes(), &r) != nil || r.Complete || len(r.Hits) != 2 || r.OCR.Status != "failed" {
		t.Fatal("partial report not retained")
	}
	if _, e := os.Stat(dest); !os.IsNotExist(e) {
		t.Fatal("incomplete export")
	}
	out.Reset()
	if e := evidenceCommand(args, &out); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(dest)
	var loc documents.Locator
	if e != nil || json.Unmarshal(b, &loc) != nil || loc.Region != r.Hits[1].Source.Region {
		t.Fatal("wrong selection", e)
	}
	if e := reopenOCR([]string{p, dest, dest + ".png"}); e == nil {
		t.Fatal("text locator accepted as OCR")
	}
	if e := run([]string{"doc-a1", "reopen", p, dest, dest + ".png"}); e != nil {
		t.Fatal(e)
	}
	if e := evidenceCommand(args, &out); !os.IsExist(e) {
		t.Fatal("replaced existing locator")
	}
}

func TestEvidenceRejectsRTLInference(t *testing.T) {
	dir := t.TempDir()
	pdf := filepath.Join(dir, "sample.pdf")
	if err := os.WriteFile(pdf, fixture(), 0600); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(dir, "result.json")
	for _, option := range []string{"-rtl-word", "--rtl-word=true", "-rtl-word=false"} {
		var out bytes.Buffer
		err := evidenceCommand([]string{option, "-save", dest, "-hit", "1", pdf, "1", "ملح"}, &out)
		if err == nil || !strings.Contains(err.Error(), "rtl-word") || out.Len() != 0 {
			t.Fatalf("%s must fail before searching: %v, %d output bytes", option, err, out.Len())
		}
		if _, e := os.Stat(dest); !os.IsNotExist(e) {
			t.Fatal("unsupported flag published a locator")
		}
	}
}
