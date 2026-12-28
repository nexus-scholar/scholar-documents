//go:build windows

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	documents "github.com/nexus-scholar/scholar-documents"
)

func TestCollectionCommand(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("requires native PDFium")
	}
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.pdf"), filepath.Join(dir, "étude 2.PDF")
	loc, png := filepath.Join(dir, "loc.json"), filepath.Join(dir, "out.png")
	for _, p := range []string{a, b} {
		if err := os.WriteFile(p, fixture(), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	invoke := func(args ...string) (documents.CollectionResult, error) {
		buf.Reset()
		err := collectionCommand(args, &buf)
		var r documents.CollectionResult
		if e := json.Unmarshal(buf.Bytes(), &r); e != nil {
			t.Fatal(e)
		}
		return r, err
	}
	r, e := invoke("--", "-leading", dir)
	if e != nil || !r.Complete || len(r.Documents) != 1 || len(r.Documents[0].Matches) != 0 {
		t.Fatal("literal option", e)
	}
	r, e = invoke("-save", loc, "repeated evidence", a, filepath.Join(dir, "missing.pdf"))
	if !errors.Is(e, documents.ErrPartial) || r.Complete || len(r.Documents[0].Matches) != 2 {
		t.Fatal("missing partial report", e)
	}
	if _, err := os.Stat(loc); !os.IsNotExist(err) {
		t.Fatal("published incomplete locator")
	}
	r, e = invoke("-file", "2", "-match", "2", "-save", loc, "repeated evidence", dir)
	if e != nil || len(r.Files) != 2 || r.Files[1].Document != 1 {
		t.Fatal(e)
	}
	contents, err := os.ReadFile(loc)
	if err != nil {
		t.Fatal(err)
	}
	var l documents.Locator
	if json.Unmarshal(contents, &l) != nil || l.HistoricalOrdinal != 2 || l.Region.Bottom > 110 || l.Region.Bottom < 95 {
		t.Fatal("wrong selected occurrence")
	}
	if _, err := invoke("-save", loc, "repeated evidence", a); err == nil {
		t.Fatal("overwrote locator")
	}
	if _, err := invoke("-save", a, "repeated evidence", a); err == nil {
		t.Fatal("overwrote PDF")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestVisualCommandsFreshProcess$", "--", "doc-a1", "reopen", a, loc, png)
	cmd.Env = append(os.Environ(), "DOC_VISUAL_CHILD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fresh reopen %v %s", err, out)
	}
	if info, e := os.Stat(png); e != nil || info.Size() == 0 {
		t.Fatal("missing highlight")
	}
	if err := os.WriteFile(b, fixtureWithExtra(" "), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"doc-a1", "reopen", b, loc, png + ".new"}); err == nil {
		t.Fatal("changed source accepted")
	}
}
