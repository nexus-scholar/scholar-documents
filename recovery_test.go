//go:build windows

package documents

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDistinctInputStatuses(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "input.pdf")
	if _, err := Open(p); !os.IsNotExist(err) {
		t.Fatalf("missing: %v", err)
	}
	if err := os.WriteFile(p, []byte("not a PDF"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(p); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("unsupported: %v", err)
	}
	if err := os.WriteFile(p, []byte("%PDF-1.7\nbroken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(p); !errors.Is(err, ErrDamaged) {
		t.Fatalf("damaged: %v", err)
	}
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate((256 << 20) + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err = Open(p); !errors.Is(err, ErrResourceLimit) {
		t.Fatalf("limit: %v", err)
	}
}

func TestUnavailableEngineInFreshProcess(t *testing.T) {
	if path := os.Getenv("DOC_A1_MISSING_DLL_CHILD"); path != "" {
		if _, err := Open(path); !errors.Is(err, ErrEngineUnavailable) {
			t.Fatalf("unavailable engine: %v", err)
		}
		return
	}
	dir := t.TempDir()
	pdf := filepath.Join(dir, "fixture.pdf")
	if err := os.WriteFile(pdf, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestUnavailableEngineInFreshProcess$")
	cmd.Env = append(os.Environ(), "DOC_A1_MISSING_DLL_CHILD="+pdf, "SCHOLAR_PDFIUM_DLL="+filepath.Join(dir, "absent.dll"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fresh process: %v\n%s", err, out)
	}
}

func TestEncryptedInputReportsPasswordRequired(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	encoded, err := os.ReadFile("testdata/encrypted-synthetic.pdf.b64")
	if err != nil {
		t.Fatal(err)
	}
	data, err := base64.StdEncoding.DecodeString(strings.Join(strings.Fields(string(encoded)), ""))
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "encrypted.pdf")
	if err = os.WriteFile(p, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = Open(p); !errors.Is(err, ErrPasswordRequired) {
		t.Fatalf("encrypted input returned wrong state: %v", err)
	}
	var wg sync.WaitGroup
	bad := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, e := Open(p)
			if d != nil {
				d.Close()
			}
			if !errors.Is(e, ErrPasswordRequired) {
				bad <- e
			}
		}()
	}
	wg.Wait()
	close(bad)
	for e := range bad {
		t.Errorf("concurrent encrypted input: %v", e)
	}
}

func recoveryFixture(t *testing.T) (string, *Document) {
	t.Helper()
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "fixture.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { doc.Close() })
	return p, doc
}

func TestSearchPageRanges(t *testing.T) {
	_, doc := recoveryFixture(t)
	r, err := doc.SearchPages("stable result 42.75 mg", 3, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Complete || len(r.Pages) != 1 || r.Pages[0].Page != 3 || len(r.Matches) != 2 {
		t.Fatalf("range result: %+v", r)
	}
	r, err = doc.SearchPages("stable result", 1, 2)
	if err != nil || !r.Complete || len(r.Pages) != 2 || len(r.NoTextPages) != 2 || len(r.Matches) != 0 {
		t.Fatalf("empty pages: %+v %v", r, err)
	}
	for _, v := range [][2]int{{0, 1}, {3, 2}, {1, 4}} {
		r, err = doc.SearchPages("stable", v[0], v[1])
		if err == nil || len(r.Pages) != 0 || len(r.Matches) != 0 {
			t.Fatalf("invalid range %v: %+v %v", v, r, err)
		}
	}
}

func TestPageFailureIsPartialAndRecoverable(t *testing.T) {
	_, doc := recoveryFixture(t)
	original := native.loadPage
	native.loadPage = func(h uintptr, index int32) uintptr {
		if index == 1 {
			return 0
		}
		return original(h, index)
	}
	defer func() { native.loadPage = original }()
	r, err := doc.SearchPages("stable result", 1, 3)
	if !errors.Is(err, ErrPartial) || r.Complete || len(r.Failures) != 1 || r.Failures[0].Page != 2 || len(r.Pages) != 2 || len(r.Matches) != 2 {
		t.Fatalf("partial: %+v %v", r, err)
	}
	if r.Pages[0].Page != 1 || r.Pages[1].Page != 3 {
		t.Fatalf("page positions lost: %+v", r.Pages)
	}
	native.loadPage = original
	retry, err := doc.SearchPages("stable result", 2, 2)
	if err != nil || !retry.Complete || len(retry.Pages) != 1 || retry.Pages[0].Page != 2 || len(retry.Failures) != 0 {
		t.Fatalf("retry did not recover page: %+v %v", retry, err)
	}
}

func TestAllRequestedPagesFail(t *testing.T) {
	_, doc := recoveryFixture(t)
	original := native.loadPage
	native.loadPage = func(uintptr, int32) uintptr { return 0 }
	defer func() { native.loadPage = original }()
	r, err := doc.SearchPages("stable", 1, 3)
	if !errors.Is(err, ErrAllPagesFailed) || errors.Is(err, ErrPartial) || r.Complete || len(r.Pages) != 0 || len(r.Failures) != 3 {
		t.Fatalf("all pages failed: %+v %v", r, err)
	}
}

func TestNoMatchesDistinguishesPartialFromComplete(t *testing.T) {
	_, doc := recoveryFixture(t)
	original := native.loadPage
	defer func() { native.loadPage = original }()
	native.loadPage = func(h uintptr, index int32) uintptr {
		if index == 1 {
			return 0
		}
		return original(h, index)
	}
	r, err := doc.SearchPages("not present in fixture", 1, 3)
	if !errors.Is(err, ErrPartial) || r.Complete || len(r.Matches) != 0 || len(r.Failures) != 1 || r.Failures[0].Page != 2 || len(r.Pages) != 2 {
		t.Fatalf("partial zero matches: %+v %v", r, err)
	}
	native.loadPage = original
	r, err = doc.SearchPages("not present in fixture", 1, 3)
	if err != nil || !r.Complete || len(r.Matches) != 0 || len(r.Failures) != 0 || len(r.Pages) != 3 {
		t.Fatalf("complete zero matches: %+v %v", r, err)
	}
}

// All content is synthetic. Each invisible text object is a separate PDF
// object even when it contains the same glyph.
func TestVisibilityCandidateBoundary(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	for _, tc := range []struct {
		name            string
		objects, glyphs int
		fail            bool
	}{
		{"499 objects", 499, 1, false}, {"500 objects", 500, 1, false},
		{"501 objects", 501, 1, true}, {"501 glyphs in one object", 1, 501, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var stream strings.Builder
			stream.WriteString("BT /F1 14 Tf 40 200 Td (visible control) Tj ET\n")
			for i := 0; i < tc.objects; i++ {
				fmt.Fprintf(&stream, "BT /F1 1 Tf 3 Tr %d %d Td (%s) Tj ET\n", 30+i%220, 30+i/220*3, strings.Repeat("x", tc.glyphs))
			}
			p := filepath.Join(t.TempDir(), "fixture.pdf")
			if err := os.WriteFile(p, fixturePDFWithStream(false, "20 20 280 280", stream.String()), 0600); err != nil {
				t.Fatal(err)
			}
			doc, err := Open(p)
			if err != nil {
				t.Fatal(err)
			}
			defer doc.Close()
			r, err := doc.SearchPages("visible control", 1, 3)
			if tc.fail {
				if !errors.Is(err, ErrPartial) || r.Complete || len(r.Pages) != 2 || len(r.Matches) != 0 || len(r.Failures) != 1 || r.Failures[0].Page != 3 || !strings.Contains(r.Failures[0].Reason, "501 candidates, limit 500") {
					t.Fatalf("partial boundary: %+v %v", r, err)
				}
				failed, e := doc.SearchPages("visible control", 3, 3)
				if !errors.Is(e, ErrAllPagesFailed) || len(failed.Failures) != 1 || len(failed.Matches) != 0 {
					t.Fatalf("failed page: %+v %v", failed, e)
				}
			} else {
				if err != nil || !r.Complete || len(r.Failures) != 0 || len(r.Matches) != 1 || r.Matches[0].Page != 3 {
					t.Fatalf("visible control: %+v %v", r, err)
				}
				hidden, e := doc.SearchPages("x", 3, 3)
				if e != nil || !hidden.Complete || len(hidden.Pages) != 1 || hidden.Pages[0].Page != 3 || len(hidden.Matches) != 0 {
					t.Fatalf("hidden text: %+v %v", hidden, e)
				}
				if got, want := strings.Count(hidden.Pages[0].Raw, "x"), tc.objects*tc.glyphs; got != want {
					t.Fatalf("raw hidden glyph count: got %d, want %d", got, want)
				}
			}
		})
	}
}

func TestSourceMutationDiscardsPartialResults(t *testing.T) {
	p, doc := recoveryFixture(t)
	data := fixturePDF()
	original := native.loadPage
	native.loadPage = func(h uintptr, index int32) uintptr {
		if index == 1 {
			changed := append([]byte(nil), data...)
			changed[len(changed)-3] ^= 1
			if err := os.WriteFile(p, changed, 0600); err != nil {
				t.Error(err)
			}
			return 0
		}
		return original(h, index)
	}
	defer func() { native.loadPage = original }()
	r, err := doc.SearchPages("stable result", 1, 3)
	if err == nil || errors.Is(err, ErrPartial) {
		t.Fatalf("source error: %v", err)
	}
	if len(r.Pages) != 0 || len(r.Matches) != 0 || r.Complete {
		t.Fatalf("stale output returned: %+v", r)
	}
}

func TestMissingPageTreeCannotReportComplete(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	const body = "%PDF-1.7\n1 0 obj\n<< /Type /Catalog >>\nendobj\n"
	pdf := fmt.Sprintf("%sxref\n0 2\n0000000000 65535 f \n0000000009 00000 n \ntrailer\n<< /Size 2 /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n", body, len(body))
	p := filepath.Join(t.TempDir(), "missing-pages.pdf")
	if err := os.WriteFile(p, []byte(pdf), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p)
	if d != nil {
		d.Close()
	}
	if !errors.Is(err, ErrDamaged) {
		t.Fatalf("missing page tree: %v", err)
	}
}

func TestSourceMismatchRecovery(t *testing.T) {
	data := fixturePDF()
	d := openClipFixture(t, data)
	report, err := d.Search("stable result")
	if err != nil || len(report.Matches) != 2 {
		t.Fatal(err)
	}
	loc := report.Matches[1]
	mark, err := d.MarkRegion(loc.Page, loc.Region)
	if err != nil {
		t.Fatal(err)
	}
	replacement := append([]byte(nil), data...)
	replacement[len(data)-1] ^= 1
	if err := os.WriteFile(d.path, replacement, 0600); err != nil {
		t.Fatal(err)
	}
	if r, e := d.Search("stable result"); !errors.Is(e, ErrSourceChanged) || len(r.Matches) > 0 || r.Complete {
		t.Fatal("stale search", e)
	}
	if _, e := Reopen(d.path, loc); !errors.Is(e, ErrSourceChanged) {
		t.Fatal("reopen mismatch", e)
	}
	if _, e := d.RenderHighlight(loc); !errors.Is(e, ErrSourceChanged) {
		t.Fatal("text mismatch", e)
	}
	if _, e := d.RenderRegionAtWidth(mark, 800); !errors.Is(e, ErrSourceChanged) {
		t.Fatal("visual mismatch", e)
	}
	if err := os.WriteFile(d.path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, e := Reopen(d.path, loc); e != nil {
		t.Fatal("original bytes did not recover", e)
	}
	if err := os.Remove(d.path); err != nil {
		t.Fatal(err)
	}
	if _, e := Reopen(d.path, loc); !errors.Is(e, os.ErrNotExist) {
		t.Fatal("missing file", e)
	}
}
