//go:build windows

package documents

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// CollectionOptions controls expansion. By default only directly contained
// PDF files are selected. Each explicit file is tried regardless of extension.
type CollectionOptions struct {
	Recursive bool
	// Optional best-effort start notifications. Keep the channel open until
	// return. Updates are dropped if the receiver is busy.
	Progress chan<- CollectionProgress
}

// CollectionProgress uses one-based Files and physical page positions.
// Page zero precedes a file check. A duplicate has no new page work.
type CollectionProgress struct{ File, Page int }

// CollectionFile records one selection or directory entry. Input and Document
// are one-based. Document is zero if no verified group is available.
type CollectionFile struct {
	Input          int
	Path           string
	Document       int
	Status, Reason string
}

// CollectionDocument contains one result per distinct byte digest. It omits
// full page text. Use the original path and a Match to reopen a passage.
type CollectionDocument struct {
	Digest      [32]byte
	Run         RunSummary
	Matches     []Locator
	NoTextPages []int
	Failures    []PageFailure
	Issues      []PageIssue
}

// CollectionResult retains the input-to-document mapping even on partial
// coverage. Complete refers to filtered text only. Check NoTextPages too.
type CollectionResult struct {
	Query      string
	Complete   bool
	Files      []CollectionFile
	Documents  []CollectionDocument
	retryRoots []string
}

// RetryPaths returns a fresh selection for SearchCollection with the same
// options. After cancellation all original selections need a new search.
// Results from distinct runs are never combined. Call on the in-memory result.
func (r CollectionResult) RetryPaths() []string {
	if r.retryRoots != nil {
		return append([]string(nil), r.retryRoots...)
	}
	var paths []string
	for _, f := range r.Files {
		if f.Status == "failed" || f.Status == "partial" || f.Status == "cancelled" || f.Status == "skipped" && f.Reason == errReparse.Error() {
			paths = append(paths, f.Path)
		}
	}
	return paths
}

// SearchCollection searches sequentially in selection order and lexical
// depth-first folder order. Identical bytes share a single extraction.
// ErrPartial retains usable files. Cancellation discards all matches.
func SearchCollection(ctx context.Context, query string, paths []string, opts CollectionOptions) (CollectionResult, error) {
	return runCollection(ctx, query, paths, opts, nil)
}

func runCollection(ctx context.Context, query string, paths []string, opts CollectionOptions, rank *rankScan) (CollectionResult, error) {
	if ctx == nil {
		return CollectionResult{}, errors.New("nil context")
	}
	if len(paths) == 0 || len(paths) > maxSelections {
		return CollectionResult{}, fmt.Errorf("select 1 to %d paths", maxSelections)
	}
	if err := validateSearchQuery(query); err != nil {
		return CollectionResult{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	files, roots := collectInputs(ctx, paths, opts.Recursive)
	r := CollectionResult{Query: query, Files: files, Documents: []CollectionDocument{}}
	budget := collectionBudget{rank: rank, progress: opts.Progress, pages: 4096, matches: 8192, indices: 1 << 20, issues: 8192}
	remaining := int64(4 << 30)
	byDigest := map[[32]byte]int{}
	for i := range files {
		f := &files[i]
		if ctx.Err() != nil {
			break
		}
		if f.Status != "" {
			continue
		}
		budget.file = i + 1
		budget.notify(0)
		digest, err := collectionDigest(f.Path, &remaining)
		if err != nil {
			f.Status, f.Reason = "failed", err.Error()
			continue
		}
		if k, ok := byDigest[digest]; ok {
			alias := files[k]
			f.Document, f.Status, f.Reason = alias.Document, alias.Status, alias.Reason
			continue
		}
		if ctx.Err() != nil {
			break
		}
		if rank != nil {
			rank.current = rankDocument{}
		}
		doc, status, why := searchFile(ctx, f.Path, digest, query, &budget)
		if ctx.Err() != nil {
			break
		}
		f.Status, f.Reason = status, why
		if doc != nil {
			if rank != nil {
				rank.documents[digest] = rank.current
			}
			r.Documents = append(r.Documents, *doc)
			f.Document = len(r.Documents)
			byDigest[digest] = i
		}
	}
	// Each alias must still resolve to its own bytes, even if a later file
	// changed an earlier source. Remove groups left without a verified path.
	for i := range files {
		f := &files[i]
		if ctx.Err() != nil {
			break
		}
		if f.Document == 0 {
			continue
		}
		digest, err := collectionDigest(f.Path, nil)
		if err != nil || digest != r.Documents[f.Document-1].Digest {
			f.Status, f.Reason, f.Document = "failed", "source changed or unavailable during collection search", 0
		}
	}
	r.compact()
	// Only verified groups may contribute to passage statistics.
	if rank != nil && ctx.Err() == nil {
		rank.score(ctx, &r)
	}
	if err := ctx.Err(); err != nil {
		r.Documents = []CollectionDocument{}
		r.retryRoots = roots
		for i := range files {
			f := &files[i]
			if f.Status == "empty" || f.Status == "skipped" || f.Status == "failed" && f.Document == 0 {
				continue
			}
			f.Document, f.Status, f.Reason = 0, "cancelled", err.Error()
		}
		return r, err
	}
	if n := len(r.RetryPaths()); n > 0 {
		return r, fmt.Errorf("%w: %d collection entries need review", ErrPartial, n)
	}
	r.Complete = true
	return r, nil
}

func (r *CollectionResult) compact() {
	docs := make([]CollectionDocument, 0, len(r.Documents))
	ids := make(map[int]int)
	for i, f := range r.Files {
		if f.Document == 0 {
			continue
		}
		if ids[f.Document] == 0 {
			docs = append(docs, r.Documents[f.Document-1])
			ids[f.Document] = len(docs)
		}
		r.Files[i].Document = ids[f.Document]
	}
	r.Documents = docs
}

func collectionDigest(path string, remaining *int64) ([32]byte, error) {
	info, err := sourceInfo(path)
	if err != nil {
		return [32]byte{}, err
	}
	if info.IsDir() {
		return [32]byte{}, errors.New("expected a file")
	}
	size := info.Size()
	if size < 0 || size > maxDocumentBytes {
		return [32]byte{}, fmt.Errorf("%w: document exceeds 256 MiB limit", ErrResourceLimit)
	}
	if remaining != nil {
		if size > *remaining {
			return [32]byte{}, fmt.Errorf("%w: collection byte budget", ErrResourceLimit)
		}
		*remaining -= size
	}
	return hashSource(path)
}

type collectionBudget struct {
	rank                            *rankScan
	pages, matches, indices, issues int
	progress                        chan<- CollectionProgress
	file                            int
}

func (b *collectionBudget) notify(page int) {
	if b == nil || b.progress == nil {
		return
	}
	select {
	case b.progress <- CollectionProgress{File: b.file, Page: page}:
	default:
	}
}

func searchFile(ctx context.Context, path string, digest [32]byte, query string, b *collectionBudget) (*CollectionDocument, string, string) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	d, err := openContext(ctx, path, &digest)
	if err != nil {
		// A path or source verification failure says nothing about another
		// copy. Only propagate byte-specific PDF failures to later aliases.
		if !errors.Is(err, ErrDamaged) && !errors.Is(err, ErrUnsupported) && !errors.Is(err, ErrPasswordRequired) {
			return nil, "failed", err.Error()
		}
		return &CollectionDocument{Digest: digest}, "failed", err.Error()
	}
	defer d.Close()
	pages := d.PageCount()
	if pages > 1024 || pages > b.pages {
		return &CollectionDocument{Digest: digest}, "failed", "collection page limit exceeded"
	}
	b.pages -= pages
	result, err := d.searchBounded(ctx, query, 0, 0, b)
	doc := &CollectionDocument{Digest: digest, Run: result.Run, Matches: result.Matches, NoTextPages: result.NoTextPages, Failures: result.Failures, Issues: result.Issues}
	switch {
	case errors.Is(err, ErrPartial):
		return doc, "partial", err.Error()
	case errors.Is(err, ErrAllPagesFailed):
		return doc, "failed", err.Error()
	case err != nil:
		// No validated search result exists, so a surviving copy must
		// perform its own search.
		return nil, "failed", err.Error()
	default:
		return doc, "complete", ""
	}
}
