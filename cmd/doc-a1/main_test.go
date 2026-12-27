//go:build windows

package main

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func fixture() []byte {
	stream := "BT /F1 12 Tf 20 200 Td (repeated evidence) Tj ET\nBT /F1 12 Tf 20 100 Td (repeated evidence) Tj ET\n"
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>", "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>", fmt.Sprintf("<< /Length %d >>\nstream\n%sendstream", len(stream), stream)}
	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{0}
	for i, o := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, o)
	}
	x := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(offsets))
	for _, n := range offsets[1:] {
		fmt.Fprintf(&b, "%010d 00000 n \n", n)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", len(offsets), x)
	return b.Bytes()
}

func TestWriteNewNeverOverwrites(t *testing.T) {
	dir := t.TempDir()
	source := filepath.Join(dir, "source.pdf")
	original := []byte("original bytes")
	if err := os.WriteFile(source, original, 0600); err != nil {
		t.Fatal(err)
	}
	if err := writeNew(source, []byte("replacement")); !os.IsExist(err) {
		t.Fatalf("existing source: %v", err)
	}
	link := filepath.Join(dir, "hardlink.pdf")
	if err := os.Link(source, link); err != nil {
		t.Fatal(err)
	}
	if err := writeNew(link, []byte("replacement")); !os.IsExist(err) {
		t.Fatalf("hard link: %v", err)
	}
	got, err := os.ReadFile(source)
	if err != nil || string(got) != string(original) {
		t.Fatalf("source changed: %v", err)
	}
	newFile := filepath.Join(dir, "new.json")
	if err := writeNew(newFile, []byte("new")); err != nil {
		t.Fatal(err)
	}
	left, err := filepath.Glob(filepath.Join(dir, ".doc-a1-*"))
	if err != nil || len(left) != 0 {
		t.Fatalf("temporary files not cleaned: %v", err)
	}
}

func TestCommandsRejectSourceAndLocatorOutputs(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	dir := t.TempDir()
	pdf := filepath.Join(dir, "input.pdf")
	data := fixture()
	if err := os.WriteFile(pdf, data, 0600); err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	alias := filepath.Join(dir, "alias.pdf")
	if err := os.Link(pdf, alias); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{pdf, alias} {
		if err := run([]string{"doc-a1", "select", pdf, "repeated evidence", out}); !os.IsExist(err) {
			t.Fatalf("select overwrote existing file: %v", err)
		}
	}
	loc := filepath.Join(dir, "locator.json")
	if err := run([]string{"doc-a1", "select", pdf, "repeated evidence", loc}); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(loc)
	if err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{pdf, alias, loc} {
		if err := run([]string{"doc-a1", "reopen", pdf, loc, out}); !os.IsExist(err) {
			t.Fatalf("reopen overwrote existing file: %v", err)
		}
	}
	after, err := os.ReadFile(pdf)
	if err != nil || sha256.Sum256(after) != digest {
		t.Fatalf("source changed: %v", err)
	}
	again, err := os.ReadFile(loc)
	if err != nil || !bytes.Equal(before, again) {
		t.Fatalf("locator changed: %v", err)
	}
}

func TestFailedSelectionDoesNotPublishOrReplaceOutput(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	dir := t.TempDir()
	pdf := filepath.Join(dir, "input.pdf")
	if err := os.WriteFile(pdf, fixture(), 0600); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing.json")
	if err := run([]string{"doc-a1", "select", pdf, "phrase absent", missing}); err == nil {
		t.Fatal("failed search reported success")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("failed selection published output: %v", err)
	}
	old := filepath.Join(dir, "existing.json")
	before := []byte("prior data")
	if err := os.WriteFile(old, before, 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"doc-a1", "select", pdf, "phrase absent", old}); err == nil {
		t.Fatal("failed search reported success")
	}
	after, err := os.ReadFile(old)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("prior output changed")
	}
}
