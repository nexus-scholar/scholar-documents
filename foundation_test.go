package documents

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

func TestOversizedReplacement(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "large.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	res, err := d.Search("stable result 42.75 mg")
	if err != nil || len(res.Matches) != 2 {
		t.Fatalf("fixture %v", err)
	}
	f, err := os.OpenFile(p, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate((256 << 20) + 1); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err = Open(p); err == nil {
		t.Fatal("opened oversized input")
	}
	if _, err = Reopen(p, res.Matches[1]); err == nil {
		t.Fatal("reopened oversized replacement")
	}
	if _, err = d.Search("stable"); err == nil {
		t.Fatal("searched oversized replacement")
	}
}

func TestNativeGeometryAcrossGoroutines(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "parallel.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 5)
	for i := 0; i < 5; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			doc, err := Open(p)
			if err != nil {
				errs <- err
				return
			}
			defer doc.Close()
			runtime.GC()
			r, err := doc.Search("stable result 42.75 mg")
			if err != nil {
				errs <- err
				return
			}
			if len(r.Matches) != 2 || r.Matches[1].Region.Bottom < 125 || r.Matches[1].Region.Bottom > 145 {
				errs <- fmt.Errorf("incorrect concurrent geometry")
				return
			}
			_, err = doc.RenderHighlight(r.Matches[1])
			if err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for e := range errs {
		t.Error(e)
	}
}

func TestCharacterBoxFailureIsExplicit(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "fixture.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	original := native.charBox
	native.charBox = func(uintptr, int32, *float64, *float64, *float64, *float64) int32 { return 0 }
	defer func() { native.charBox = original }()
	if _, err = d.Search("stable"); err == nil || !strings.Contains(err.Error(), "geometry unavailable") {
		t.Fatalf("missing geometry was not reported: %v", err)
	}
}

func TestMissingAndDamaged(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	path := filepath.Join(t.TempDir(), "input.pdf")
	if _, err := Open(path); !os.IsNotExist(err) {
		t.Fatalf("missing: %v", err)
	}
	if err := os.WriteFile(path, []byte("not a PDF"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Fatalf("unsupported: %v", err)
	}
	if err := os.WriteFile(path, []byte("%PDF-1.7\nbroken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(path); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("damaged: %v", err)
	}
}
