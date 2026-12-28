//go:build windows

package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	documents "github.com/nexus-scholar/scholar-documents"
)

func TestReopenRegionRejectsTextAndIncompleteLocators(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	dir := t.TempDir()
	pdf := filepath.Join(dir, "in.pdf")
	visual := filepath.Join(dir, "visual.json")
	textLoc := filepath.Join(dir, "text.json")
	if err := os.WriteFile(pdf, fixture(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"doc-a1", "mark", pdf, "1", "40", "100", "100", "150", visual}); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"doc-a1", "select", pdf, "repeated evidence", textLoc}); err != nil {
		t.Fatal(err)
	}
	bytesVisual, err := os.ReadFile(visual)
	if err != nil {
		t.Fatal(err)
	}
	bytesText, err := os.ReadFile(textLoc)
	if err != nil {
		t.Fatal(err)
	}
	var base map[string]any
	if err = json.Unmarshal(bytesVisual, &base); err != nil {
		t.Fatal(err)
	}
	var text map[string]any
	if err = json.Unmarshal(bytesText, &text); err != nil {
		t.Fatal(err)
	}
	text["Text"] = "tampered"
	cases := map[string]map[string]any{"text locator": text}
	var disguised map[string]any
	if err = json.Unmarshal(bytesText, &disguised); err != nil {
		t.Fatal(err)
	}
	disguised["Schema"] = base["Schema"]
	disguised["Text"] = "tampered"
	cases["text locator with visual schema"] = disguised
	for _, field := range []string{"Rotation", "Region", "CropBox", "Schema"} {
		var m map[string]any
		json.Unmarshal(bytesVisual, &m)
		delete(m, field)
		cases["missing "+field] = m
		m = nil
		json.Unmarshal(bytesVisual, &m)
		m[field] = nil
		cases["null "+field] = m
	}
	for _, container := range []string{"Region", "CropBox"} {
		for _, field := range []string{"Left", "Bottom", "Right", "Top"} {
			var m map[string]any
			json.Unmarshal(bytesVisual, &m)
			delete(m[container].(map[string]any), field)
			cases["missing "+container+" coordinate "+field] = m
			m = nil
			json.Unmarshal(bytesVisual, &m)
			m[container].(map[string]any)[field] = nil
			cases["null "+container+" coordinate "+field] = m
		}
	}
	for name, m := range cases {
		t.Run(name, func(t *testing.T) {
			b, err := json.Marshal(m)
			if err != nil {
				t.Fatal(err)
			}
			input := filepath.Join(t.TempDir(), "bad.json")
			out := filepath.Join(t.TempDir(), "out.png")
			if err = os.WriteFile(input, b, 0600); err != nil {
				t.Fatal(err)
			}
			if err = run([]string{"doc-a1", "reopen-region", pdf, input, out}); err == nil {
				t.Fatal("accepted invalid locator")
			}
			if _, err = os.Stat(out); !os.IsNotExist(err) {
				t.Fatalf("published invalid output: %v", err)
			}
		})
	}
}

func TestReopenRegionReportsTooSmallWithoutPublishing(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	dir := t.TempDir()
	pdf := filepath.Join(dir, "fixture.pdf")
	loc := filepath.Join(dir, "region.json")
	out := filepath.Join(dir, "highlight.png")
	if err := os.WriteFile(pdf, fixture(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"doc-a1", "mark", pdf, "1", "40", "140", "40.01", "150", loc}); err != nil {
		t.Fatal(err)
	}
	err := run([]string{"doc-a1", "reopen-region", pdf, loc, out})
	if err == nil || !strings.Contains(err.Error(), "too small at this render resolution") {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err = os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("published output: %v", err)
	}
}

func TestCoverageDiagnostics(t *testing.T) {
	var out bytes.Buffer
	r := documents.SearchResult{
		Failures: []documents.PageFailure{{Page: 2, Reason: "page unavailable"}, {Page: 4, Reason: "visibility limit"}},
		Issues:   []documents.PageIssue{{Page: 3, Start: 7, End: 12, Reason: "uncertain clip"}},
	}
	writeCoverage(&out, r)
	for _, want := range []string{"Page 2: page unavailable", "Page 4: visibility limit", "Page 3: uncertain clip (raw characters [7, 12))"} {
		if !bytes.Contains(out.Bytes(), []byte(want)) {
			t.Fatalf("missing %q in %q", want, out.String())
		}
	}
}

func TestVisualCommandsFreshProcess(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	if os.Getenv("DOC_VISUAL_CHILD") == "1" {
		if err := run(os.Args[len(os.Args)-5:]); err != nil {
			t.Fatal(err)
		}
		return
	}
	dir := t.TempDir()
	pdf := filepath.Join(dir, "input.pdf")
	loc := filepath.Join(dir, "region.json")
	output := filepath.Join(dir, "render.png")
	if err := os.WriteFile(pdf, fixture(), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"doc-a1", "mark", pdf, "1", "40", "100", "100", "150", loc}); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestVisualCommandsFreshProcess$", "--", "doc-a1", "reopen-region", pdf, loc, output)
	cmd.Env = append(os.Environ(), "DOC_VISUAL_CHILD=1")
	if b, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fresh process: %v %s", err, b)
	}
	if _, err := os.Stat(output); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(output)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	im, err := png.Decode(f)
	if err != nil {
		t.Fatal(err)
	}
	for _, pt := range [][2]int{{107, 400}, {266, 532}} {
		found := false
		for y := pt[1] - 2; y <= pt[1]+2; y++ {
			for x := pt[0] - 2; x <= pt[0]+2; x++ {
				r, g, b, _ := im.At(x, y).RGBA()
				if r == 65535 && g == 0 && b == 0 {
					found = true
				}
			}
		}
		if !found {
			t.Fatalf("missing expected highlight corner near %v", pt)
		}
	}
}

func TestInterruptedPublicationDoesNotPublish(t *testing.T) {
	if dest := os.Getenv("DOC_A1_INTERRUPT_DEST"); dest != "" {
		ready := os.Getenv("DOC_A1_INTERRUPT_READY")
		err := writeNewWithLink(dest, []byte("new output"), func(_, _ string) error {
			if e := os.WriteFile(ready, []byte("ready"), 0600); e != nil {
				return e
			}
			time.Sleep(30 * time.Second)
			return nil
		})
		t.Fatalf("child unexpectedly returned: %v", err)
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source.pdf")
	old := filepath.Join(dir, "old.json")
	dest := filepath.Join(dir, "new.json")
	ready := filepath.Join(dir, "ready")
	for _, p := range []string{source, old} {
		if err := os.WriteFile(p, []byte("original"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestInterruptedPublicationDoesNotPublish$")
	cmd.Env = append(os.Environ(), "DOC_A1_INTERRUPT_DEST="+dest, "DOC_A1_INTERRUPT_READY="+ready)
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	deadline := time.After(10 * time.Second)
	for {
		if _, e := os.Stat(ready); e == nil {
			break
		}
		select {
		case e := <-done:
			t.Fatalf("child exited before interruption: %v", e)
		case <-deadline:
			cmd.Process.Kill()
			<-done
			t.Fatal("child did not reach publication")
		case <-time.After(10 * time.Millisecond):
		}
	}
	if err = cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-done
	if _, err = os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("interrupted output was published: %v", err)
	}
	for _, p := range []string{source, old} {
		b, e := os.ReadFile(p)
		if e != nil || string(b) != "original" {
			t.Fatalf("existing input or output changed: %v", e)
		}
	}
}

func TestFailedPublicationCleansTemporaryFile(t *testing.T) {
	dir := t.TempDir()
	dest := filepath.Join(dir, "new.json")
	injected := errors.New("injected link failure")
	if err := writeNewWithLink(dest, []byte("new"), func(string, string) error { return injected }); !errors.Is(err, injected) {
		t.Fatalf("publish failure: %v", err)
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatalf("failed publication left final output: %v", err)
	}
	left, err := filepath.Glob(filepath.Join(dir, ".doc-a1-*"))
	if err != nil || len(left) != 0 {
		t.Fatalf("failed publication left temporary file: %v", err)
	}
}

func fixture() []byte {
	return fixtureWithExtra("")
}

func fixtureWithExtra(extra string) []byte {
	stream := "BT /F1 12 Tf 20 200 Td (repeated evidence) Tj ET\nBT /F1 12 Tf 20 100 Td (repeated evidence) Tj ET\n" + extra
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

func TestPartialSelectionDoesNotPublishSecondOccurrence(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	dir := t.TempDir()
	pdf := filepath.Join(dir, "partial.pdf")
	data := fixtureWithExtra("q 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n")
	if err := os.WriteFile(pdf, data, 0600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "result.json")
	args := []string{"doc-a1", "select", pdf, "repeated evidence", out}
	if err := run(args); !errors.Is(err, documents.ErrPartial) {
		t.Fatalf("partial search: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatalf("published a selection: %v", err)
	}
	if err := os.WriteFile(out, []byte("prior output"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := run(args); !errors.Is(err, documents.ErrPartial) {
		t.Fatalf("partial search with existing output: %v", err)
	}
	if got, err := os.ReadFile(out); err != nil || string(got) != "prior output" {
		t.Fatalf("changed prior output: %v", err)
	}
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
