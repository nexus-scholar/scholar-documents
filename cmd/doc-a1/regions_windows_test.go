package main

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"testing"

	documents "github.com/nexus-scholar/scholar-documents"
)

func TestReviewRechecksSourceAfterEncoding(t *testing.T) {
	root := t.TempDir()
	check := func() error {
		for _, file := range []string{"page.png", "hit.png", "review.json"} {
			matches, err := filepath.Glob(filepath.Join(root, ".region-review-*", file))
			if err != nil || len(matches) != 1 {
				t.Fatalf("expected staged %s before source check", file)
			}
		}
		return documents.ErrSourceChanged
	}
	im := image.NewRGBA(image.Rect(0, 0, 8, 8))
	err := publishReview(context.Background(), filepath.Join(root, "review"), documents.RegionReport{}, im, im, check)
	if !errors.Is(err, documents.ErrSourceChanged) {
		t.Fatalf("source change: %v", err)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatalf("unexpected review output: %v %v", files, err)
	}
}
