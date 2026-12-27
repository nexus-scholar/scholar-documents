package documents

import (
	"crypto/sha256"
	"encoding/json"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestEffectiveBoundsIntersectMediaAndCrop(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "intersection.pdf")
	if err := os.WriteFile(p, fixturePDFWithBounds(true, "-20 -30 320 330"), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	res, err := doc.Search("stable result 42.75 mg")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Matches) != 2 {
		t.Fatalf("matches: %d", len(res.Matches))
	}
	if got := res.Matches[1].CropBox; got != (Region{0, 0, 300, 300}) {
		t.Fatalf("effective page bounds: %+v", got)
	}
	if _, err = Reopen(p, res.Matches[1]); err != nil {
		t.Fatal(err)
	}
}

func TestInheritedBoundsSearchAndReopen(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "inherited.pdf")
	if err := os.WriteFile(p, fixturePDFWithInheritedBounds(true), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	if _, err = doc.Render(1); err != nil {
		t.Fatal(err)
	}
	res, err := doc.Search("stable result 42.75 mg")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Matches) != 2 {
		t.Fatalf("matches: %d", len(res.Matches))
	}
	loc := res.Matches[1]
	if loc.CropBox != (Region{20, 20, 280, 280}) || loc.Rotation != 90 {
		t.Fatalf("effective geometry: %+v", loc)
	}
	doc.Close()
	if _, err = Reopen(p, loc); err != nil {
		t.Fatal(err)
	}
}

func TestLocatorValidationDoesNotScanUnrelatedPages(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "scope.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	res, err := doc.Search("stable result 42.75 mg")
	if err != nil {
		t.Fatal(err)
	}
	loc := res.Matches[1]
	original := native.loadPage
	native.loadPage = func(h uintptr, index int32) uintptr {
		if index == 0 {
			return 0
		}
		return original(h, index)
	}
	defer func() { native.loadPage = original }()
	if _, err = doc.Search(loc.Text); err == nil {
		t.Fatal("expected unrelated page search to fail")
	}
	if _, err = Reopen(p, loc); err != nil {
		t.Fatalf("reopen consulted another page: %v", err)
	}
	if _, err = doc.RenderHighlight(loc); err != nil {
		t.Fatalf("highlight consulted another page: %v", err)
	}
	invalid := loc
	invalid.Page = 0
	if _, err = doc.RenderHighlight(invalid); err == nil || !strings.Contains(err.Error(), "invalid saved locator") {
		t.Fatalf("invalid page was not rejected before searching: %v", err)
	}
}

func TestDirectReopenUsesSavedRangeWithoutSearch(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	p := filepath.Join(t.TempDir(), "direct.pdf")
	if err := os.WriteFile(p, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	result, err := doc.Search("stable result 42.75 mg")
	if err != nil || len(result.Matches) != 2 {
		t.Fatalf("fixture: %v", err)
	}
	loc := result.Matches[1]
	if len(loc.CharacterIndices) != len([]rune(loc.Text)) {
		t.Fatal("selection range missing")
	}
	if loc.ContextBefore == "" && loc.ContextAfter == "" {
		t.Fatal("surrounding context missing")
	}
	doc.Close()
	searches := searchInvocations.Load()
	got, err := Reopen(p, loc)
	if err != nil {
		t.Fatal(err)
	}
	doc, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	for _, width := range []int{800, 1600} {
		im, e := doc.RenderHighlightAtWidth(got, width)
		if e != nil {
			t.Fatal(e)
		}
		if im.Bounds().Dx() != width {
			t.Fatalf("width: %d", im.Bounds().Dx())
		}
		left, right := width, -1
		for y := im.Bounds().Min.Y; y < im.Bounds().Max.Y; y++ {
			for x := 0; x < width; x++ {
				r, g, b, _ := im.At(x, y).RGBA()
				if r == 65535 && g == 0 && b == 0 {
					left = min(left, x)
					right = max(right, x)
				}
			}
		}
		center := (left + right) / 2
		// Fixture's second authored line at y=130 appears near 42% of the
		// rotated crop width. This expectation does not use extracted geometry.
		if right < 0 || center < width*37/100 || center > width*48/100 {
			t.Fatalf("highlight at width %d is in wrong region", width)
		}
	}
	if searchInvocations.Load() != searches {
		t.Fatal("reopen ran passage search")
	}
	bad := loc
	bad.CharacterIndices = append([]int(nil), loc.CharacterIndices...)
	bad.CharacterIndices[0]++
	if _, err = Reopen(p, bad); err == nil {
		t.Fatal("tampered range accepted")
	}
	bad = loc
	bad.ContextBefore += "x"
	if _, err = Reopen(p, bad); err == nil {
		t.Fatal("tampered context accepted")
	}
	bad = loc
	bad.HistoricalOrdinal = 999
	if _, err = Reopen(p, bad); err != nil {
		t.Fatalf("historical ordinal must not determine identity: %v", err)
	}
	other := result.Matches[0]
	other.HistoricalOrdinal = loc.HistoricalOrdinal
	checked, err := Reopen(p, other)
	if err != nil || checked.Region != result.Matches[0].Region {
		t.Fatal("ordinal overrode the saved page range")
	}
	for name, mutate := range map[string]func(*Locator){
		"after context": func(l *Locator) { l.ContextAfter += "x" },
		"page":          func(l *Locator) { l.Page = 1 },
		"crop":          func(l *Locator) { l.CropBox.Left++ },
		"rotation":      func(l *Locator) { l.Rotation = 0 },
		"engine":        func(l *Locator) { l.EngineDigest[0] ^= 1 },
		"filter":        func(l *Locator) { l.FilterRevision += "-old" },
	} {
		t.Run("reject "+name, func(t *testing.T) {
			bad := loc
			mutate(&bad)
			if _, e := Reopen(p, bad); e == nil {
				t.Fatal("tampered locator accepted")
			}
		})
	}
}

func TestDirectReopenAfterProcessRestart(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	if pdf := os.Getenv("DOC_A1_CHILD_PDF"); pdf != "" {
		b, err := os.ReadFile(os.Getenv("DOC_A1_CHILD_LOCATOR"))
		if err != nil {
			t.Fatal(err)
		}
		var loc Locator
		if err = json.Unmarshal(b, &loc); err != nil {
			t.Fatal(err)
		}
		before := searchInvocations.Load()
		got, err := Reopen(pdf, loc)
		if err != nil {
			t.Fatal(err)
		}
		doc, err := Open(pdf)
		if err != nil {
			t.Fatal(err)
		}
		defer doc.Close()
		for _, width := range []int{800, 1600} {
			im, e := doc.RenderHighlightAtWidth(got, width)
			if e != nil {
				t.Fatal(e)
			}
			left, right := width, -1
			for y := 0; y < im.Bounds().Dy(); y++ {
				for x := 0; x < width; x++ {
					r, g, b, _ := im.At(x, y).RGBA()
					if r == 65535 && g == 0 && b == 0 {
						left = min(left, x)
						right = max(right, x)
					}
				}
			}
			center := (left + right) / 2
			if right < 0 || center < width*37/100 || center > width*48/100 {
				t.Fatalf("fresh-process highlight at width %d is in wrong region", width)
			}
		}
		if searchInvocations.Load() != before {
			t.Fatal("fresh process invoked passage search")
		}
		return
	}
	dir := t.TempDir()
	pdf := filepath.Join(dir, "restart.pdf")
	locPath := filepath.Join(dir, "locator.json")
	if err := os.WriteFile(pdf, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(pdf)
	if err != nil {
		t.Fatal(err)
	}
	result, err := doc.Search("stable result 42.75 mg")
	if err != nil || len(result.Matches) != 2 {
		doc.Close()
		t.Fatalf("fixture: %v", err)
	}
	loc := result.Matches[1]
	doc.Close()
	if loc.Region.Bottom < 125 || loc.Region.Bottom > 145 {
		t.Fatal("wrong second occurrence")
	}
	b, err := json.Marshal(loc)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(locPath, b, 0600); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestDirectReopenAfterProcessRestart$")
	cmd.Env = append(os.Environ(), "DOC_A1_CHILD_PDF="+pdf, "DOC_A1_CHILD_LOCATOR="+locPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fresh process: %v\n%s", err, out)
	}
}

func TestVisibleSecondOccurrenceReopens(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("set SCHOLAR_PDFIUM_DLL to a pinned native PDFium DLL")
	}
	p := filepath.Join(t.TempDir(), "fixture Ω.pdf")
	original := fixturePDF()
	if name := os.Getenv("DOC_TEST_PDF"); name != "" {
		if err := os.WriteFile(name, original, 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(p, original, 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if doc.PageCount() != 3 {
		t.Fatalf("physical pages: %d", doc.PageCount())
	}
	result, err := doc.Search("stable result 42.75 mg")
	if err != nil {
		t.Fatal(err)
	}
	matches := result.Matches
	if len(result.NoTextPages) != 2 || result.NoTextPages[0] != 1 || result.NoTextPages[1] != 2 {
		t.Fatalf("no-text coverage: %v", result.NoTextPages)
	}
	if len(matches) != 2 || matches[0].Page != 3 || matches[1].Page != 3 {
		t.Fatalf("matches: %+v", matches)
	}
	if matches[0].Region == matches[1].Region {
		t.Fatal("different occurrences have identical geometry")
	}
	// The second authored line is at PDF y=130. This expectation is derived
	// from the fixture, independent of PDFium's extraction order.
	if matches[1].Region.Bottom < 125 || matches[1].Region.Bottom > 145 {
		t.Fatalf("second authored occurrence on wrong region: %+v", matches[1].Region)
	}
	hidden, err := doc.Search("hidden marker 999")
	if err != nil || len(hidden.Matches) != 0 {
		t.Fatalf("hidden search returned %v, %v", hidden, err)
	}
	if _, err := doc.Render(3); err != nil {
		t.Fatal(err)
	}
	for _, page := range []int{1, 2} {
		if _, err := doc.Render(page); err != nil {
			t.Fatalf("render page %d: %v", page, err)
		}
	}
	locator := matches[1]
	if locator.Rotation != 90 || locator.CropBox != (Region{20, 20, 280, 280}) || locator.FilterRevision == "" {
		t.Fatalf("page provenance: %+v", locator)
	}
	if err := doc.Close(); err != nil {
		t.Fatal(err)
	}
	resolved, err := Reopen(p, locator)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Region != locator.Region || resolved.Page != 3 || resolved.Digest != sha256.Sum256(original) {
		t.Fatal("locator changed")
	}
	for name, mutate := range map[string]func(*Locator){
		"text":       func(l *Locator) { l.Text = "never printed" },
		"region":     func(l *Locator) { l.Region = matches[0].Region },
		"visibility": func(l *Locator) { l.Visibility = "verified" },
	} {
		t.Run("reject forged "+name, func(t *testing.T) {
			bad := locator
			mutate(&bad)
			if _, err := Reopen(p, bad); err == nil {
				t.Fatal("accepted inconsistent locator")
			}
			d, e := Open(p)
			if e != nil {
				t.Fatal(e)
			}
			defer d.Close()
			if _, e = d.RenderHighlight(bad); e == nil {
				t.Fatal("direct highlight accepted inconsistent locator")
			}
		})
	}
	wrongProfile := locator
	wrongProfile.FilterRevision = "obsolete"
	if _, err := Reopen(p, wrongProfile); err == nil {
		t.Fatal("accepted different filter revision")
	}
	doc, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	highlight, err := doc.RenderHighlight(resolved)
	if err != nil {
		t.Fatal(err)
	}
	if name := os.Getenv("DOC_TEST_IMAGE"); name != "" {
		f, e := os.Create(name)
		if e != nil {
			t.Fatal(e)
		}
		if e = png.Encode(f, highlight); e != nil {
			t.Fatal(e)
		}
		f.Close()
	}
	doc.Close()
	if err := os.WriteFile(p, append(original, '\n'), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Reopen(p, locator); err == nil || !strings.Contains(err.Error(), "changed") {
		t.Fatalf("changed bytes: %v", err)
	}
}
