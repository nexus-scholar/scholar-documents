//go:build windows

package documents

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// SearchPages searches an inclusive one-based physical-page range.
func (d *Document) SearchPages(query string, first, last int) (SearchResult, error) {
	if first < 1 || last < first {
		return SearchResult{}, errors.New("invalid physical page range")
	}
	return d.search(context.Background(), query, first, last)
}

func (d *Document) Search(query string) (SearchResult, error) {
	return d.SearchContext(context.Background(), query)
}

// SearchContext discards all results when cancelled. A native call already in
// progress and an individual source check finish before cancellation returns.
func (d *Document) SearchContext(ctx context.Context, query string) (SearchResult, error) {
	if ctx == nil {
		return SearchResult{}, errors.New("nil context")
	}
	return d.search(ctx, query, 0, 0)
}

func acquireSearchLock(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ctx.Done() == nil {
		lock.Lock()
		return nil
	}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if lock.TryLock() {
			if err := ctx.Err(); err != nil {
				lock.Unlock()
				return err
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (d *Document) search(ctx context.Context, query string, from, to int) (SearchResult, error) {
	return d.searchBounded(ctx, query, from, to, nil)
}

func validateSearchQuery(query string) error {
	if query == "" {
		return errors.New("empty query")
	}
	if strings.ContainsRune(query, hiddenBoundary) {
		return errors.New("query contains reserved hidden-content boundary")
	}
	if len(query) > 40000 || utf8.RuneCountInString(query) > 10000 {
		return errors.New("query exceeds character limit")
	}
	return nil
}

func (d *Document) searchBounded(ctx context.Context, query string, from, to int, budget *collectionBudget) (SearchResult, error) {
	searchInvocations.Add(1)
	var result SearchResult
	result.Warnings = append(result.Warnings, visibilityWarning)
	if err := validateSearchQuery(query); err != nil {
		return result, err
	}
	if err := acquireSearchLock(ctx); err != nil {
		return SearchResult{}, err
	}
	defer lock.Unlock()
	if d.closed {
		return result, errors.New("document closed")
	}
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	if err := d.checkSource(); err != nil {
		if cancelled := ctx.Err(); cancelled != nil {
			return SearchResult{}, cancelled
		}
		return result, err
	}
	var out []Locator
	first, last := 1, int(native.pageCount(d.handle))
	if from != 0 {
		if from < 1 || to < from || to > last {
			return SearchResult{}, errors.New("invalid physical page range")
		}
		first, last = from, to
	}
	runID, err := newRunID(rand.Reader)
	if err != nil {
		return SearchResult{}, err
	}
	result.Run = RunSummary{RequestedFirst: first, RequestedLast: last, DocumentPages: int(native.pageCount(d.handle)), ID: runID, Engine: "PDFium", EngineVersion: knownEngineVersion(engineDigest), Model: "none", EngineDigest: engineDigest, Profile: extractionProfile, FilterRevision: filterRevision, TextLayer: "filtered", TextTransform: "exact Unicode; no normalization", GeometryTransform: "PDFium page units; bottom-left origin; effective bounds and rotation recorded"}
	pageWarnings := map[int][]string{}
	for page := first; page <= last; page++ {
		if err := ctx.Err(); err != nil {
			return SearchResult{}, err
		}
		budget.notify(page)
		p, e := d.page(page)
		if e != nil {
			if err := ctx.Err(); err != nil {
				return SearchResult{}, err
			}
			if errors.Is(e, errPageLoad) {
				result.Failures = append(result.Failures, PageFailure{page, e.Error()})
				continue
			}
			return SearchResult{}, e
		}
		if err := ctx.Err(); err != nil {
			native.closePage(p)
			return SearchResult{}, err
		}
		info, e := d.pageInfoFromPage(p, page)
		if e != nil {
			native.closePage(p)
			result.Failures = append(result.Failures, PageFailure{page, e.Error()})
			continue
		}
		crop, rotation := info.Bounds, info.Rotation
		if info.LabelIssue != "" && info.LabelIssue != "unavailable" {
			warning := fmt.Sprintf("Page %d: PDF page label %s.", page, info.LabelIssue)
			result.Warnings = append(result.Warnings, warning)
			pageWarnings[page] = append(pageWarnings[page], warning)
		}
		data, e := inspectPage(ctx, p, crop)
		if e != nil {
			native.closePage(p)
			if err := ctx.Err(); err != nil {
				return SearchResult{}, err
			}
			result.Failures = append(result.Failures, PageFailure{page, e.Error()})
			continue
		}
		if len(data.chars) == 0 {
			result.NoTextPages = append(result.NoTextPages, page)
		}
		if data.omitted > 0 {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Page %d: %d characters omitted from filtered text; raw text may include hidden or OCR layers.", page, data.omitted))
		}
		text, indexes := data.text, data.indexes
		pageStart := len(out)
		var pageErr error
		if budget != nil && budget.rank != nil {
			out, pageErr = budget.rank.readPage(ctx, p, info, d.digest, data, budget, out)
			if errors.Is(pageErr, ErrResourceLimit) || ctx.Err() != nil {
				native.closePage(p)
				if ctx.Err() != nil {
					return SearchResult{}, ctx.Err()
				}
				return SearchResult{}, pageErr
			}
		} else {
			q := []rune(query)
			occ := 0
			for i := 0; i+len(q) <= len(text); i++ {
				if i%256 == 0 {
					if err := ctx.Err(); err != nil {
						native.closePage(p)
						return SearchResult{}, err
					}
				}
				if string(text[i:i+len(q)]) != query {
					continue
				}
				if budget != nil {
					if budget.matches == 0 || budget.indices < len(q) {
						native.closePage(p)
						return SearchResult{}, fmt.Errorf("%w: collection match budget", ErrResourceLimit)
					}
					budget.matches--
					budget.indices -= len(q)
				}
				occ++
				chosen := append([]int(nil), indexes[i:i+len(q)]...)
				r, visibility, err := selectionGeometry(data, chosen)
				if err != nil {
					pageErr = err
					break
				}
				before, after := data.selectionContext(i, i+len(q))
				out = append(out, Locator{Digest: d.digest, Page: page, Region: r, Text: query, HistoricalOrdinal: occ, CropBox: crop, Rotation: rotation, EngineDigest: engineDigest, FilterRevision: filterRevision, Visibility: visibility, CharacterIndices: chosen, ContextBefore: before, ContextAfter: after})
			}
		}
		native.closePage(p)
		if pageErr != nil {
			out = out[:pageStart]
			result.Failures = append(result.Failures, PageFailure{page, pageErr.Error()})
			continue
		}
		if budget == nil {
			result.Pages = append(result.Pages, PageText{Page: page, Info: info, Raw: data.raw, Visible: string(text)})
		} else {
			result.Pages = append(result.Pages, PageText{Page: page})
			budget.issues -= len(data.unresolved)
			if budget.issues < 0 {
				return SearchResult{}, fmt.Errorf("%w: collection omission budget", ErrResourceLimit)
			}
		}
		if issues := data.issues(page, d.digest); len(issues) > 0 {
			result.Issues = append(result.Issues, issues...)
			warning := fmt.Sprintf("Page %d: %s.", page, clipOmission)
			result.Warnings = append(result.Warnings, warning)
			pageWarnings[page] = append(pageWarnings[page], warning)
		}
	}
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	if err := d.checkSource(); err != nil {
		if err := ctx.Err(); err != nil {
			return SearchResult{}, err
		}
		return SearchResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	// Ranked windows point into the original filtered occurrence order.
	if budget == nil || budget.rank == nil {
		// Establish deterministic page-coordinate order for repeated passages.
		// This is geometric ordering, not a claim about semantic reading order.
		sort.SliceStable(out, func(i, j int) bool {
			if out[i].Page != out[j].Page {
				return out[i].Page < out[j].Page
			}
			if out[i].Region.Bottom != out[j].Region.Bottom {
				return out[i].Region.Bottom > out[j].Region.Bottom
			}
			return out[i].Region.Left < out[j].Region.Left
		})
		page, occ := 0, 0
		for i := range out {
			if out[i].Page != page {
				page = out[i].Page
				occ = 0
			}
			occ++
			out[i].HistoricalOrdinal = occ
		}
	}
	result.Matches = out
	result.Complete = len(result.Failures) == 0 && len(result.Issues) == 0
	result.Run.Coverage = "complete"
	if !result.Complete {
		result.Run.Coverage = "partial"
		if len(result.Pages) == 0 {
			result.Run.Coverage = "failed"
		}
		result.Warnings = append(result.Warnings, incompleteWarning)
	}
	result.Run.Warnings = append([]string(nil), result.Warnings...)
	for i := range result.Matches {
		warnings := []string{visibilityWarning}
		warnings = append(warnings, pageWarnings[result.Matches[i].Page]...)
		if !result.Complete {
			warnings = append(warnings, incompleteWarning)
		}
		r := result.Run
		result.Matches[i].Provenance = LocatorProvenance{RequestedFirst: r.RequestedFirst, RequestedLast: r.RequestedLast, DocumentPages: r.DocumentPages, RunID: r.ID, Coverage: r.Coverage, Engine: r.Engine, EngineVersion: r.EngineVersion, Model: r.Model, ModelVersion: r.ModelVersion, EngineDigest: r.EngineDigest, Profile: r.Profile, FilterRevision: r.FilterRevision, TextLayer: r.TextLayer, TextTransform: r.TextTransform, GeometryTransform: r.GeometryTransform, Visibility: result.Matches[i].Visibility, Authenticity: "unverified", Warnings: warnings}
	}
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	if !result.Complete {
		if len(result.Pages) == 0 {
			return result, fmt.Errorf("%w: %d page(s) failed; page %d: %s", ErrAllPagesFailed, len(result.Failures), result.Failures[0].Page, result.Failures[0].Reason)
		}
		if len(result.Issues) > 0 {
			first := result.Issues[0]
			return result, fmt.Errorf("%w: %d page(s) failed, %d unresolved range(s); page %d: %s", ErrPartial, len(result.Failures), len(result.Issues), first.Page, first.Reason)
		}
		return result, fmt.Errorf("%w: %d page(s) failed; page %d: %s", ErrPartial, len(result.Failures), result.Failures[0].Page, result.Failures[0].Reason)
	}
	return result, nil
}
