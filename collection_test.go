//go:build windows

package documents

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func collectionFixture(t *testing.T, dir, name string, b []byte) string {
	t.Helper()
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("requires native PDFium")
	}
	p := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, b, 0600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestCollectionSearchAndReopen(t *testing.T) {
	dir := t.TempDir()
	a := collectionFixture(t, dir, "a.PDF", fixturePDF())
	b := collectionFixture(t, dir, "sub/étude 2.pdf", fixturePDF())
	c := collectionFixture(t, dir, "z.pdf", fixturePDFWithInheritedBounds(true))
	note := collectionFixture(t, dir, "readme.txt", []byte("ignored"))
	progress := make(chan CollectionProgress, 16)
	before := searchInvocations.Load()
	r, err := SearchCollection(t.Context(), "stable result", []string{b, dir, b}, CollectionOptions{Recursive: true, Progress: progress})
	if err != nil || !r.Complete || len(r.Documents) != 2 || len(r.Files) != 6 || searchInvocations.Load()-before != 2 {
		t.Fatalf("dedup: %v files=%d docs=%d", err, len(r.Files), len(r.Documents))
	}
	close(progress)
	var events []CollectionProgress
	for e := range progress {
		events = append(events, e)
	}
	if !reflect.DeepEqual(events, []CollectionProgress{{1, 0}, {1, 1}, {1, 2}, {1, 3}, {2, 0}, {4, 0}, {5, 0}, {5, 1}, {5, 2}, {5, 3}, {6, 0}}) {
		t.Fatal("unexpected work order", events)
	}
	for i, want := range []string{b, a, note, b, c, b} {
		f := r.Files[i]
		if f.Path != want || f.Document != []int{1, 1, 0, 1, 2, 1}[i] || f.Input != []int{1, 2, 2, 2, 2, 3}[i] {
			t.Errorf("file %d mapping %+v", i, f)
		}
	}
	for _, d := range r.Documents {
		if len(d.Matches) != 2 || d.Matches[1].Page != 3 || d.Matches[1].Digest != d.Digest || len(d.NoTextPages) != 2 {
			t.Fatal("lost coverage or occurrence")
		}
	}
	loc := r.Documents[0].Matches[1]
	if _, err := Reopen(a, loc); err != nil {
		t.Fatal(err)
	}
	if _, err := Reopen(c, loc); err == nil {
		t.Fatal("accepted different bytes")
	}
	collectionFixture(t, dir, "a.PDF", []byte("replaced"))
	if _, err := Reopen(a, loc); err == nil {
		t.Fatal("accepted replacement")
	}
	if _, err := Reopen(b, loc); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionPartialAndRetry(t *testing.T) {
	dir := t.TempDir()
	p := collectionFixture(t, dir, "partial.pdf", fixturePDF())
	duplicate := collectionFixture(t, dir, "copy.pdf", fixturePDF())
	bad := collectionFixture(t, dir, "broken.pdf", []byte("wrong format"))
	missing := filepath.Join(dir, "missing.pdf")
	d, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	d.Close()
	load := native.loadPage
	native.loadPage = func(h uintptr, i int32) uintptr {
		if i == 1 {
			return 0
		}
		return load(h, i)
	}
	defer func() { native.loadPage = load }()
	paths := []string{bad, p, duplicate, missing}
	r, err := SearchCollection(t.Context(), "stable", paths, CollectionOptions{})
	if !errors.Is(err, ErrPartial) || r.Complete || len(r.Files) != 4 || !reflect.DeepEqual(r.RetryPaths(), paths) {
		t.Fatalf("retry %v %+v", err, r.Files)
	}
	for i, status := range []string{"failed", "partial", "partial", "failed"} {
		if r.Files[i].Status != status || r.Files[i].Reason == "" {
			t.Fatalf("file %d", i)
		}
	}
	doc := r.Documents[r.Files[1].Document-1]
	if len(doc.Matches) != 2 || len(doc.Failures) != 1 || doc.Failures[0].Page != 2 {
		t.Fatal("partial work lost")
	}
	native.loadPage = load
	collectionFixture(t, dir, "broken.pdf", fixturePDF())
	collectionFixture(t, dir, "missing.pdf", fixturePDF())
	got, e := SearchCollection(t.Context(), r.Query, r.RetryPaths(), CollectionOptions{})
	if e != nil || !got.Complete || len(got.Documents) != 1 || len(got.RetryPaths()) != 0 || len(got.Documents[0].Matches) != 2 {
		t.Fatal("retry failed", e)
	}
	if doc.Run.ID == got.Documents[0].Run.ID || r.Complete {
		t.Fatal("reused stale work")
	}
}

func TestCollectionCancellation(t *testing.T) {
	p, d := recoveryFixture(t)
	other := collectionFixture(t, t.TempDir(), "next.pdf", fixturePDFWithInheritedBounds(true))
	paths := []string{p, other, p}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	load := native.loadPage
	defer func() { native.loadPage = load }()
	native.loadPage = func(h uintptr, i int32) uintptr {
		if i == 1 {
			cancel()
		}
		return load(h, i)
	}
	r, err := SearchCollection(ctx, "stable", paths, CollectionOptions{})
	if !errors.Is(err, context.Canceled) || len(r.Documents) != 0 || r.Complete || !reflect.DeepEqual(r.RetryPaths(), paths) {
		t.Fatal("published cancelled work", err)
	}
	for _, f := range r.Files {
		if f.Status != "cancelled" || f.Document != 0 {
			t.Fatal("bad cancellation", f.Status)
		}
	}
	native.loadPage = load
	if _, err := d.Search("stable"); err != nil {
		t.Fatal("engine not restored", err)
	}
}

func TestCollectionCoverage(t *testing.T) {
	dir := t.TempDir()
	p := collectionFixture(t, dir, "good.pdf", fixturePDF())
	partial := collectionFixture(t, dir, "mixed.pdf", bytes.Replace(fixturePDF(), []byte("20 20 40 20 re"), []byte("99 75 49 20 re"), 1))
	nested := collectionFixture(t, dir, "nested/file.pdf", fixturePDF())
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0700); err != nil {
		t.Fatal(err)
	}
	r, err := SearchCollection(t.Context(), "999", []string{p, partial, filepath.Join(dir, "empty"), nested}, CollectionOptions{})
	if !errors.Is(err, ErrPartial) || r.Complete || len(r.Documents) != 2 || !reflect.DeepEqual(r.RetryPaths(), []string{partial}) {
		t.Fatalf("coverage: %v", err)
	}
	if len(r.Documents[1].Issues) == 0 || len(r.Documents[1].Failures) != 0 || len(r.Documents[1].Matches) != 0 || r.Files[1].Status != "partial" || r.Files[2].Status != "empty" {
		t.Fatal("partial zero presented as complete")
	}
	r, err = SearchCollection(t.Context(), "STABLE", []string{p, filepath.Join(dir, "empty")}, CollectionOptions{})
	if err != nil || !r.Complete || len(r.Documents[0].Matches) != 0 || len(r.Documents[0].NoTextPages) != 2 {
		t.Fatal("case or no-text handling", err)
	}
	r, err = SearchCollection(t.Context(), "stable", []string{dir}, CollectionOptions{})
	if !errors.Is(err, ErrPartial) || len(r.Files) != 4 || r.Files[3].Status != "skipped" || len(r.Documents[1].Matches) != 2 {
		t.Fatal("shallow scope", err)
	}
}

func TestCollectionRejectsStaleEarlierPath(t *testing.T) {
	p, _ := recoveryFixture(t)
	alias := collectionFixture(t, t.TempDir(), "other.pdf", fixturePDF())
	q := collectionFixture(t, t.TempDir(), "new.pdf", fixturePDFWithInheritedBounds(true))
	load := native.loadPage
	defer func() { native.loadPage = load }()
	calls := 0
	native.loadPage = func(h uintptr, i int32) uintptr {
		calls++
		if calls == 4 {
			if err := os.WriteFile(p, []byte("different"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return load(h, i)
	}
	r, err := SearchCollection(t.Context(), "stable", []string{p, alias, q}, CollectionOptions{})
	if !errors.Is(err, ErrPartial) || r.Files[0].Document != 0 || r.Files[0].Status != "failed" || r.Files[1].Document != 1 || r.Files[2].Document != 2 || len(r.Documents) != 2 || !reflect.DeepEqual(r.RetryPaths(), []string{p}) {
		t.Fatal("stale source or lost alias", err)
	}
	if _, err := Reopen(alias, r.Documents[0].Matches[1]); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionInputLimits(t *testing.T) {
	p, d := recoveryFixture(t)
	for _, q := range []string{"", string(hiddenBoundary), string(bytes.Repeat([]byte{'x'}, 10001))} {
		if _, err := SearchCollection(t.Context(), q, []string{p}, CollectionOptions{}); err == nil {
			t.Fatal("invalid query accepted")
		}
	}
	for _, paths := range [][]string{nil, make([]string, maxSelections+1)} {
		if _, err := SearchCollection(t.Context(), "a", paths, CollectionOptions{}); err == nil {
			t.Fatal("invalid selection")
		}
	}
	tiny := collectionBudget{matches: 1, indices: 1000, issues: 10}
	if r, err := d.searchBounded(t.Context(), "stable", 0, 0, &tiny); !errors.Is(err, ErrResourceLimit) || len(r.Matches) != 0 || r.Complete {
		t.Fatal("published truncated matches", err)
	}
	if _, status, _ := searchFile(t.Context(), p, d.digest, "stable", &collectionBudget{pages: 2}); status != "failed" {
		t.Fatal("page limit ignored")
	}
	remaining := int64(1)
	if _, err := collectionDigest(p, &remaining); !errors.Is(err, ErrResourceLimit) {
		t.Fatal("byte limit ignored")
	}
	dir := filepath.Dir(p)
	collectionFixture(t, dir, "second.pdf", fixturePDF())
	v := inventory{ctx: t.Context(), remaining: 1}
	v.visit(1, dir, 0)
	if len(v.files) != 1 || v.files[0].Path != dir || v.files[0].Status != "failed" {
		t.Fatal("arbitrary directory prefix visited")
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	roots := []string{dir, p}
	r, err := SearchCollection(ctx, "a", roots, CollectionOptions{Recursive: true})
	if !errors.Is(err, context.DeadlineExceeded) || len(r.Files) != 2 || !reflect.DeepEqual(r.RetryPaths(), roots) {
		t.Fatal("lost unvisited roots")
	}
}

func TestCollectionAllPagesFailed(t *testing.T) {
	p, _ := recoveryFixture(t)
	load := native.loadPage
	defer func() { native.loadPage = load }()
	native.loadPage = func(h uintptr, i int32) uintptr { return 0 }
	r, err := SearchCollection(t.Context(), "stable", []string{p}, CollectionOptions{})
	if !errors.Is(err, ErrPartial) || r.Files[0].Status != "failed" || r.Complete || len(r.Documents[0].Failures) != 3 || len(r.RetryPaths()) != 1 {
		t.Fatal("failed pages reported as absence", err)
	}
}

func TestCollectionCancelledWaitingForEngine(t *testing.T) {
	p, _ := recoveryFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	lock.Lock()
	defer lock.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := SearchCollection(ctx, "stable", []string{p}, CollectionOptions{})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ignored deadline waiting to open")
	}
}

func TestCollectionDirectoryLoop(t *testing.T) {
	dir := t.TempDir()
	collectionFixture(t, dir, "a.pdf", fixturePDF())
	link := filepath.Join(dir, "loop")
	if err := os.Symlink(dir, link); err != nil {
		t.Skip("directory symlinks unavailable")
	}
	r, err := SearchCollection(t.Context(), "stable", []string{dir}, CollectionOptions{Recursive: true})
	if !errors.Is(err, ErrPartial) || len(r.Files) != 2 || r.Files[1].Status != "skipped" || !reflect.DeepEqual(r.RetryPaths(), []string{link}) {
		t.Fatal("loop was followed or silently skipped", err)
	}
}

func TestCollectionSourceFailureIsLocal(t *testing.T) {
	a, _ := recoveryFixture(t)
	b := collectionFixture(t, t.TempDir(), "copy.pdf", fixturePDF())
	load := native.loadPage
	defer func() { native.loadPage = load }()
	changed := false
	native.loadPage = func(h uintptr, i int32) uintptr {
		if !changed {
			changed = true
			if err := os.WriteFile(a, []byte("replaced"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return load(h, i)
	}
	r, err := SearchCollection(t.Context(), "stable result", []string{a, b, b}, CollectionOptions{})
	if !errors.Is(err, ErrPartial) || r.Complete || len(r.Files) != 3 || len(r.Documents) != 1 || r.Files[0].Status != "failed" || r.Files[0].Document != 0 || r.Files[1].Status != "complete" || r.Files[1].Document != 1 || r.Files[2].Document != 1 || len(r.Documents[0].Matches) != 2 || !reflect.DeepEqual(r.RetryPaths(), []string{a}) {
		t.Fatalf("source failure affected surviving copies: %v, statuses %s/%s/%s", err, r.Files[0].Status, r.Files[1].Status, r.Files[2].Status)
	}
	if _, err := Reopen(b, r.Documents[0].Matches[1]); err != nil {
		t.Fatal(err)
	}
}

func TestCollectionRechecksAncestor(t *testing.T) {
	first, _ := recoveryFixture(t)
	dir := t.TempDir()
	path := collectionFixture(t, dir, "source/nested/first.pdf", fixturePDF())
	next := collectionFixture(t, dir, "next.pdf", fixturePDFWithInheritedBounds(true))
	original, moved := filepath.Join(dir, "source"), filepath.Join(dir, "moved")
	load := native.loadPage
	defer func() { native.loadPage = load }()
	calls := 0
	native.loadPage = func(h uintptr, i int32) uintptr {
		calls++
		if calls == 4 {
			if err := os.Rename(original, moved); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Junction -Path $env:DOC_LINK -Target $env:DOC_TARGET -ErrorAction Stop | Out-Null")
			cmd.Env = append(os.Environ(), "DOC_LINK="+original, "DOC_TARGET="+moved)
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("create junction: %v %s", err, b)
			}
		}
		return load(h, i)
	}
	r, err := SearchCollection(t.Context(), "stable", []string{first, path, next}, CollectionOptions{})
	if !errors.Is(err, ErrPartial) || r.Files[1].Document != 0 || len(r.Documents) != 2 || !reflect.DeepEqual(r.RetryPaths(), []string{path}) {
		t.Fatal("revalidation followed a new ancestor junction", err)
	}
}

func TestCollectionChangedBeforeOpenCannotPoisonDigest(t *testing.T) {
	p, d := recoveryFixture(t)
	if err := os.WriteFile(p, []byte("not a pdf"), 0600); err != nil {
		t.Fatal(err)
	}
	doc, status, _ := searchFile(t.Context(), p, d.digest, "stable", &collectionBudget{pages: 3})
	if doc != nil || status != "failed" {
		t.Fatal("assigned replacement format failure to the original digest")
	}
}
