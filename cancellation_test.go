//go:build windows

package documents

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func cancellationFixture(t *testing.T) (string, *Document) {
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

func TestCancelledSearchReturnsNoResults(t *testing.T) {
	_, doc := cancellationFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r, err := doc.SearchContext(ctx, "stable result")
	if !errors.Is(err, context.Canceled) || len(r.Pages) != 0 || len(r.Matches) != 0 {
		t.Fatalf("cancelled search: %+v %v", r, err)
	}
}

func TestCancellationDuringSearchDiscardsPages(t *testing.T) {
	_, doc := cancellationFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	orig := native.loadPage
	native.loadPage = func(h uintptr, i int32) uintptr {
		p := orig(h, i)
		if i == 1 {
			cancel()
		}
		return p
	}
	defer func() { native.loadPage = orig }()
	r, err := doc.SearchContext(ctx, "stable result")
	if !errors.Is(err, context.Canceled) || len(r.Pages) != 0 || len(r.Matches) != 0 {
		t.Fatalf("cancelled search returned stale pages: %+v %v", r, err)
	}
}

func TestCancellationAndPageFailureDiscardPages(t *testing.T) {
	_, doc := cancellationFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	original := native.loadPage
	native.loadPage = func(h uintptr, i int32) uintptr {
		if i == 1 {
			cancel()
			return 0
		}
		return original(h, i)
	}
	defer func() { native.loadPage = original }()
	r, err := doc.SearchContext(ctx, "stable result")
	if !errors.Is(err, context.Canceled) || len(r.Pages) != 0 || len(r.Matches) != 0 {
		t.Fatalf("cancelled page failure returned stale pages: %+v %v", r, err)
	}
}

func TestCancelledSearchWhileEngineBusy(t *testing.T) {
	_, doc := cancellationFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	started := make(chan struct{})
	lock.Lock()
	go func() { close(started); _, err := doc.SearchContext(ctx, "stable result"); done <- err }()
	<-started
	select {
	case err := <-done:
		lock.Unlock()
		cancel()
		t.Fatalf("search finished while engine was busy: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-done:
		lock.Unlock()
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("busy engine: %v", err)
		}
	case <-time.After(2 * time.Second):
		lock.Unlock()
		t.Fatal("cancellation waited for busy engine")
	}
}

func TestCancellationAfterTemporaryObjectDisableRestoresState(t *testing.T) {
	_, doc := cancellationFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	original := native.renderBitmap
	defer func() { native.renderBitmap = original }()
	calls := 0
	native.renderBitmap = func(bitmap, page uintptr, x, y, w, h, rotate, flags int32) {
		original(bitmap, page, x, y, w, h, rotate, flags)
		calls++
		if calls == 2 {
			cancel()
		}
	}
	r, err := doc.SearchContext(ctx, "stable result")
	native.renderBitmap = original
	if !errors.Is(err, context.Canceled) || len(r.Pages) != 0 || len(r.Matches) != 0 {
		t.Fatalf("cancelled visibility check: %+v %v", r, err)
	}
	result, err := doc.Search("stable result 42.75 mg")
	if err != nil || len(result.Matches) != 2 {
		t.Fatalf("search after cancellation: %v", err)
	}
}

func TestCancellationDuringCombinedBaselineStopsRendering(t *testing.T) {
	_, doc := cancellationFixture(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	original := native.renderBitmap
	defer func() { native.renderBitmap = original }()
	calls := 0
	native.renderBitmap = func(bitmap, page uintptr, x, y, w, h, rotate, flags int32) {
		original(bitmap, page, x, y, w, h, rotate, flags)
		calls++
		if calls == 3 {
			cancel()
		}
	}
	r, err := doc.SearchContext(ctx, "stable result")
	native.renderBitmap = original
	if !errors.Is(err, context.Canceled) || len(r.Pages) != 0 || len(r.Matches) != 0 || calls != 3 {
		t.Fatalf("cancelled combined baseline: results=%+v err=%v renders=%d", r, err, calls)
	}
	result, err := doc.Search("stable result 42.75 mg")
	if err != nil || len(result.Matches) != 2 {
		t.Fatalf("search after cancellation: %v", err)
	}
}
