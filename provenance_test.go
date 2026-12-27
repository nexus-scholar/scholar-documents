//go:build windows

package documents

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestSearchPreservesRunProvenance(t *testing.T) {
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
	defer doc.Close()
	first, err := doc.Search("stable result 42.75 mg")
	if err != nil {
		t.Fatal(err)
	}
	second, err := doc.Search("stable result 42.75 mg")
	if err != nil {
		t.Fatal(err)
	}
	if first.Run.ID == "" || first.Run.ID == second.Run.ID || first.Run.Coverage != "complete" {
		t.Fatalf("run identity: %+v", first.Run)
	}
	if len(first.Matches) != 2 {
		t.Fatal("fixture matches unavailable")
	}
	loc := first.Matches[1]
	if loc.Provenance.RunID != first.Run.ID || loc.Provenance.Coverage != "complete" || loc.Provenance.Engine != "PDFium" || loc.Provenance.Model != "none" || loc.Provenance.TextLayer != "filtered" || len(loc.Provenance.Warnings) == 0 {
		t.Fatalf("locator provenance: %+v", loc.Provenance)
	}
	if _, err = Reopen(p, loc); err != nil {
		t.Fatal(err)
	}
	single, err := doc.SearchPages(loc.Text, loc.Page, loc.Page)
	if err != nil || len(single.Matches) == 0 {
		t.Fatalf("range: %v", err)
	}
	for _, run := range []SearchResult{first, single} {
		raw, err := json.Marshal(run.Matches[0])
		if err != nil {
			t.Fatal(err)
		}
		var saved Locator
		if err = json.Unmarshal(raw, &saved); err != nil {
			t.Fatal(err)
		}
		reopened, err := Reopen(p, saved)
		if err != nil {
			t.Fatal(err)
		}
		prov := reopened.Provenance
		start, end := 1, doc.PageCount()
		if run.Run.ID == single.Run.ID {
			start, end = loc.Page, loc.Page
		}
		if prov.RequestedFirst != start || prov.RequestedLast != end || prov.DocumentPages != doc.PageCount() {
			t.Fatalf("scope: %+v", prov)
		}
		saved.Provenance.DocumentPages++
		if _, err = Reopen(p, saved); err == nil {
			t.Fatal("accepted wrong page count")
		}
	}
	legacy := loc
	legacy.Provenance = LocatorProvenance{}
	got, err := Reopen(p, legacy)
	if err != nil || got.Provenance.RunID != "" {
		t.Fatalf("legacy locator was changed or rejected: %v", err)
	}
	// A new well-formed run identifier cannot be authenticated from an editable
	// locator. It must remain explicitly unverified display provenance.
	changedRun := loc
	changedRun.Provenance.RunID = "00000000000000000000000000000000"
	got, err = Reopen(p, changedRun)
	if err != nil || got.Provenance.Authenticity != "unverified" {
		t.Fatalf("run metadata claim: %v", err)
	}
	for name, mutate := range map[string]func(*LocatorProvenance){
		"engine":       func(p *LocatorProvenance) { p.Engine = "other" },
		"filter":       func(p *LocatorProvenance) { p.FilterRevision = "other" },
		"layer":        func(p *LocatorProvenance) { p.TextLayer = "raw" },
		"visibility":   func(p *LocatorProvenance) { p.Visibility = "other" },
		"authenticity": func(p *LocatorProvenance) { p.Authenticity = "verified" },
		"run id":       func(p *LocatorProvenance) { p.RunID = "invalid" },
	} {
		t.Run(name, func(t *testing.T) {
			bad := loc
			mutate(&bad.Provenance)
			if _, err := Reopen(p, bad); err == nil {
				t.Fatal("inconsistent provenance accepted")
			}
		})
	}
}

func TestRunIDFailureAndUnknownEngineVersion(t *testing.T) {
	if _, err := newRunID(bytes.NewReader(nil)); err == nil {
		t.Fatal("missing randomness accepted")
	}
	if v := knownEngineVersion([32]byte{}); v != "unknown" {
		t.Fatalf("unrecognized engine version: %s", v)
	}
}

func TestPartialRunMarksLocatorProvenance(t *testing.T) {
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
	defer doc.Close()
	original := native.loadPage
	native.loadPage = func(h uintptr, i int32) uintptr {
		if i == 1 {
			return 0
		}
		return original(h, i)
	}
	defer func() { native.loadPage = original }()
	r, err := doc.SearchPages("stable result", 1, 3)
	if !errors.Is(err, ErrPartial) || r.Run.Coverage != "partial" || len(r.Matches) != 2 {
		t.Fatalf("partial: %v", err)
	}
	for _, loc := range r.Matches {
		if loc.Provenance.RequestedFirst != 1 || loc.Provenance.RequestedLast != 3 || loc.Provenance.DocumentPages != 3 || loc.Provenance.RunID != r.Run.ID || loc.Provenance.Coverage != "partial" || len(loc.Provenance.Warnings) == 0 {
			t.Fatalf("missing partial provenance: %+v", loc.Provenance)
		}
	}
}
