package documents

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCropPartialTextRetainsUnresolvedSuffix(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	path := filepath.Join(t.TempDir(), "crop.pdf")
	stream := "BT /F1 14 Tf 40 100 Td (-12.5 mg 999) Tj ET\n"
	if err := os.WriteFile(path, fixturePDFWithStream(false, "20 20 100 280", stream), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	result, err := doc.Search("999")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Pages[2].Raw, "999") {
		t.Fatal("fixture must retain outside text in raw PDFium layer")
	}
	if len(result.Matches) != 1 || result.Matches[0].Visibility != "uncertain" {
		t.Fatalf("unresolved suffix: matches=%d", len(result.Matches))
	}
	visible, err := doc.Search("-12.5 mg")
	if err != nil || len(visible.Matches) != 1 {
		t.Fatalf("visible control: %d, %v", len(visible.Matches), err)
	}
	if visible.Matches[0].Visibility != "uncertain" {
		t.Fatal("partially cropped text must remain uncertain")
	}
	across, err := doc.Search("-12.5 mg 999")
	if err != nil || len(across.Matches) != 1 || across.Matches[0].Visibility != "uncertain" {
		t.Fatalf("unresolved full text: matches=%d err=%v", len(across.Matches), err)
	}
	if _, err := Reopen(path, visible.Matches[0]); err != nil {
		t.Fatalf("visible control failed reopen: %v", err)
	}
}

func TestCropStrokeOutsideBoxRemainsUncertain(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	path := filepath.Join(t.TempDir(), "stroke-crop.pdf")
	stream := "q 12 w BT /F1 14 Tf 1 Tr 102 80 Td (H) Tj ET Q\n"
	if err := os.WriteFile(path, fixturePDFWithStream(false, "20 20 100 280", stream), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	page := native.loadPage(doc.handle, 2)
	if page == 0 {
		t.Fatal("page unavailable")
	}
	defer native.closePage(page)
	text := native.loadText(page)
	if text == 0 {
		t.Fatal("text unavailable")
	}
	defer native.closeText(text)
	object := native.textObject(text, 0)
	if object == 0 {
		t.Fatal("object unavailable")
	}
	for _, size := range []int{800, 1600} {
		before, e := bitmap(page, size, size)
		if e != nil {
			t.Fatal(e)
		}
		if native.setActive(object, 0) == 0 {
			t.Fatal("disable failed")
		}
		after, e := bitmap(page, size, size)
		restored := native.setActive(object, 1)
		if e != nil || restored == 0 {
			t.Fatal("render or restoration failed")
		}
		if bytes.Equal(before, after) {
			t.Fatalf("stroke did not paint at %d", size)
		}
	}
	result, err := doc.Search("H")
	if err != nil || len(result.Matches) != 1 || result.Matches[0].Visibility != "uncertain" {
		t.Fatalf("visible stroke lost or promoted: matches=%d err=%v", len(result.Matches), err)
	}
}
