//go:build windows

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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

func TestCollectionJunctionAncestors(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("requires native PDFium")
	}
	root := t.TempDir()
	source := filepath.Join(root, "source")
	nested := filepath.Join(source, "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	pdf := filepath.Join(nested, "study.pdf")
	if err := os.WriteFile(pdf, fixture(), 0600); err != nil {
		t.Fatal(err)
	}
	shortcut := filepath.Join(root, "shortcut")
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Junction -Path $env:DOC_LINK -Target $env:DOC_TARGET -ErrorAction Stop | Out-Null")
	cmd.Env = append(os.Environ(), "DOC_LINK="+shortcut, "DOC_TARGET="+source)
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("create test junction: %v %s", err, b)
	}
	linkedDir := filepath.Join(shortcut, "nested")
	linkedPDF := filepath.Join(linkedDir, "study.pdf")
	for _, p := range []string{shortcut, linkedDir, linkedPDF} {
		t.Run(filepath.Base(p), func(t *testing.T) {
			save := filepath.Join(t.TempDir(), "out.json")
			var buf bytes.Buffer
			err := collectionCommand([]string{"-save", save, "repeated evidence", p}, &buf)
			var r documents.CollectionResult
			if json.Unmarshal(buf.Bytes(), &r) != nil || !errors.Is(err, documents.ErrPartial) || r.Complete || len(r.Documents) != 0 || len(r.Files) != 1 || r.Files[0].Status != "skipped" || r.Files[0].Path != p || r.Files[0].Document != 0 {
				t.Fatalf("unexpected junction coverage: error=%v complete=%t documents=%d", err, r.Complete, len(r.Documents))
			}
			if _, e := os.Stat(save); !os.IsNotExist(e) {
				t.Fatal("saved incomplete locator")
			}
		})
	}
	paths := []string{linkedDir, pdf, linkedPDF}
	r, err := documents.SearchCollection(t.Context(), "repeated evidence", paths, documents.CollectionOptions{})
	if !errors.Is(err, documents.ErrPartial) || r.Complete || len(r.Documents) != 1 || len(r.Documents[0].Matches) != 2 || r.Files[1].Document != 1 || !slices.Equal(r.RetryPaths(), []string{linkedDir, linkedPDF}) {
		t.Fatal("wrong alias or retry mapping", err)
	}
	if err := os.Remove(shortcut); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(source, shortcut); err != nil {
		t.Fatal(err)
	}
	fresh, err := documents.SearchCollection(t.Context(), r.Query, r.RetryPaths(), documents.CollectionOptions{})
	if err != nil || !fresh.Complete || len(fresh.Files) != 2 || len(fresh.Documents) != 1 || len(fresh.Documents[0].Matches) != 2 {
		t.Fatal("ordinary folder and file retry failed", err)
	}
}

func TestCollectionDecimalSelectors(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("requires native PDFium")
	}
	dir := t.TempDir()
	var extra string
	for _, y := range []int{270, 250, 230, 180, 160, 140, 80, 60} {
		extra += fmt.Sprintf("BT /F1 12 Tf 20 %d Td (repeated evidence) Tj ET\n", y)
	}
	var tenth [32]byte
	for i := 1; i <= 10; i++ {
		b := append(fixtureWithExtra(extra), []byte(fmt.Sprintf("\n%% copy %d\n", i))...)
		if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("%02d.pdf", i)), b, 0600); err != nil {
			t.Fatal(err)
		}
		if i == 10 {
			tenth = sha256.Sum256(b)
		}
	}
	save := filepath.Join(t.TempDir(), "tenth.json")
	err := collectionCommand([]string{"-save", save, "-file", "010", "-match", "010", "repeated evidence", dir}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(save)
	if err != nil {
		t.Fatal(err)
	}
	var loc documents.Locator
	if err := json.Unmarshal(b, &loc); err != nil {
		t.Fatal(err)
	}
	if loc.Digest != tenth {
		t.Error("selected the wrong file")
	}
	if loc.HistoricalOrdinal != 10 || loc.Region.Bottom < 55 || loc.Region.Bottom > 65 {
		t.Errorf("selected occurrence %d", loc.HistoricalOrdinal)
	}
}
