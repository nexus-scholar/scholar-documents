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

func TestCitationCommand(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium unavailable")
	}
	dir := t.TempDir()
	pdf := filepath.Join(dir, "sample paper.pdf")
	stream := "BT /F1 8 Tf 20 85 Td (See also [1], and again [1].) Tj ET\nBT /F1 8 Tf 20 70 Td (References) Tj ET\nBT /F1 8 Tf 20 55 Td ([1] Test A. 2024. Sample.) Tj ET\nBT /F1 8 Tf 20 40 Td ([2] Test B. 2023. Control.) Tj ET\n"
	if err := os.WriteFile(pdf, fixtureWithExtra(stream), 0600); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"mention", "reference"} {
		out := filepath.Join(dir, kind+".json")
		var buf bytes.Buffer
		if err := citationCommand([]string{pdf, kind, "02", out}, &buf); err != nil {
			t.Fatal(err)
		}
		var r documents.CitationReport
		if err := json.Unmarshal(buf.Bytes(), &r); err != nil || !r.Complete || len(r.Mentions) != 2 || r.Mentions[1].Reference != 1 || len(r.References) != 2 {
			t.Fatal(err, r)
		}
		want := r.Mentions[1].Source
		if kind == "reference" {
			want = r.References[1].Source
		}
		data, err := os.ReadFile(out)
		var got documents.Locator
		if err != nil || json.Unmarshal(data, &got) != nil || got.Text != want.Text || got.Region != want.Region || got.Digest != want.Digest {
			t.Fatal("wrong span", err)
		}
		if err := run([]string{"doc-a1", "reopen", pdf, out, out + ".png"}); err != nil {
			t.Fatal(err)
		}
		if err := citationCommand([]string{pdf, kind, "1", out}, &buf); !os.IsExist(err) {
			t.Fatal("overwrote", err)
		}
	}
	for _, args := range [][]string{{pdf, "mention", "0", pdf}, {pdf, "reference", "3", pdf}, {pdf, "other", "1", pdf}} {
		if err := citationCommand(args, &bytes.Buffer{}); err == nil {
			t.Fatal("bad selection")
		}
	}
	if err := os.WriteFile(pdf, fixtureWithExtra(stream+"q 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	dst := filepath.Join(dir, "partial.json")
	if err := citationCommand([]string{pdf, "mention", "1", dst}, &buf); !errors.Is(err, documents.ErrPartial) || !json.Valid(buf.Bytes()) {
		t.Fatal(err)
	}
	if _, e := os.Stat(dst); !os.IsNotExist(e) {
		t.Fatal("published partial")
	}
}
