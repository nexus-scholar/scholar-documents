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

func TestNavigationReport(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("requires PDFium")
	}
	dir := t.TempDir()
	pdf, loc := filepath.Join(dir, "study.pdf"), filepath.Join(dir, "line.json")
	if err := os.WriteFile(pdf, fixture(), 0600); err != nil {
		t.Fatal(err)
	}
	invoke := func(args ...string) (navigationReport, error) {
		t.Helper()
		var buf bytes.Buffer
		e := navigate(args, &buf)
		var r navigationReport
		if err := json.Unmarshal(buf.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		return r, e
	}
	r, err := invoke(pdf, "1", "line", "2", loc)
	if err != nil || r.Status != "abstained" || len(r.Lines) != 2 || r.OrderReason == "" || len(r.Order) != 0 {
		t.Fatal("single column", err)
	}
	if e := run([]string{"doc-a1", "reopen", pdf, loc, filepath.Join(dir, "out.png")}); e != nil {
		t.Fatal(e)
	}
	if r, err = invoke(pdf, "1", "line", "2", loc); err == nil || r.Status != "error" {
		t.Fatal("overwrote locator")
	}
	if r, err = invoke(pdf, "2"); err == nil || r.Status != "error" || r.Error == "" {
		t.Fatal("invalid page")
	}
	if err := os.WriteFile(pdf, fixtureWithExtra("q 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err = invoke(pdf, "1", "line", "1", loc+".bad")
	if !errors.Is(err, documents.ErrPartial) || r.Status != "partial" || len(r.Issues) == 0 || len(r.Lines) > 0 {
		t.Fatal("partial navigation", err)
	}
	if _, e := os.Stat(loc + ".bad"); !os.IsNotExist(e) {
		t.Fatal("published on partial coverage")
	}
}
