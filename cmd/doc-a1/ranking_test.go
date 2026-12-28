//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	documents "github.com/nexus-scholar/scholar-documents"
)

func TestRankCommand(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium unavailable")
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "source.pdf")
	dest := filepath.Join(dir, "hit.json")
	if err := os.WriteFile(p, fixture(), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	args := []string{"-rank", "01", "-span", "03", "-save", dest, "--", "-evidence repeated", p}
	if err := rankCommand(args, &out); err != nil {
		t.Fatal(err)
	}
	var r documents.RankedResult
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || !r.Complete || len(r.Results) != 1 || len(r.Results[0].Spans) != 4 {
		t.Fatal("bad report", err)
	}
	var loc documents.Locator
	data, err := os.ReadFile(dest)
	if err != nil || json.Unmarshal(data, &loc) != nil || loc.Text != "repeated" || loc.Region != r.Results[0].Spans[2].Region || loc.Region == r.Results[0].Spans[0].Region {
		t.Fatal("selection", err)
	}
	if err := run([]string{"doc-a1", "reopen", p, dest, dest + ".png"}); err != nil {
		t.Fatal(err)
	}
	if err := rankCommand(args, &bytes.Buffer{}); !os.IsExist(err) {
		t.Fatal("existing output", err)
	}
	for _, tc := range [][]string{{"-save", dest + "1", "-rank", "0", "evidence", p}, {"-save", dest + "1", "-span", "3", "evidence", p}, {"-rank", "1", "evidence", p}} {
		if e := rankCommand(tc, &bytes.Buffer{}); e == nil {
			t.Fatal("invalid selection")
		}
	}
	out.Reset()
	if e := rankCommand([]string{"-save", dest + "1", "evidence", p, p + ".missing"}, &out); !errors.Is(e, documents.ErrPartial) || !json.Valid(out.Bytes()) {
		t.Fatal("partial", e)
	}
	if _, err := os.Stat(dest + "1"); !os.IsNotExist(err) {
		t.Fatal("incomplete or invalid report published a locator")
	}
}
