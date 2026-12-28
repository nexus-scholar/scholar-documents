//go:build windows

package documents

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
)

// RankedResult retains the collection file mapping, coverage and RetryPaths.
// Evidence is in Results, not Documents.Matches. Retry a whole selection to
// compare scores since corpus statistics depend on the surviving documents.
type RankedResult struct {
	CollectionResult
	Terms                  []string
	Analyzer, Segmentation string
	K1, B                  float64
	PassageCount           int
	MeanLength             float64
	Results                []RankedPassage
}

// RankedPassage.Text is filtered source context, not an assembled quotation.
// Document is one-based. Spans are separate exact occurrences in source order.
// MatchedTerms uses the distinct query order. Score makes no claim about truth.
type RankedPassage struct {
	Document, Page int
	Text           string
	Length         int
	Score          float64
	MatchedTerms   []string
	Spans          []Locator
}

const (
	rankK1        = 1.2
	rankB         = .75
	maxRankTerms  = 32
	maxRankTokens = 4 << 20
	passageTokens = 80
	passageRunes  = 2000
)

// RankCollection ranks nonoverlapping passages containing any query term.
// Like SearchCollection, it returns usable coverage on ErrPartial. Ranking
// never modifies literal search, and cancellation discards the entire ranking.
func RankCollection(ctx context.Context, query string, paths []string, opts CollectionOptions) (RankedResult, error) {
	if err := validateSearchQuery(query); err != nil {
		return RankedResult{}, err
	}
	scan := rankScan{terms: make(map[string]bool), documents: make(map[[32]byte]rankDocument), remaining: maxRankTokens}
	scan.result = RankedResult{Analyzer: "unicode-keywords-v1", Segmentation: "page-80-tokens-2000-runes-v1", K1: rankK1, B: rankB, Results: []RankedPassage{}}
	text := []rune(query)
	for i := 0; i < len(text); {
		a, b := nextKeyword(text, i)
		if a == b {
			break
		}
		if b-a > passageRunes {
			return RankedResult{}, fmt.Errorf("%w: keyword exceeds passage length", ErrResourceLimit)
		}
		term := strings.ToLower(string(text[a:b]))
		if !scan.terms[term] {
			scan.terms[term] = true
			scan.result.Terms = append(scan.result.Terms, term)
		}
		i = b
	}
	if len(scan.terms) == 0 {
		return RankedResult{}, errors.New("query contains no keywords")
	}
	if len(scan.terms) > maxRankTerms {
		return RankedResult{}, fmt.Errorf("%w: at most %d distinct keywords", ErrResourceLimit, maxRankTerms)
	}
	report, err := runCollection(ctx, query, paths, opts, &scan)
	if err != nil && !errors.Is(err, ErrPartial) {
		return RankedResult{CollectionResult: report}, err
	}
	scan.result.CollectionResult = report
	return scan.result, err
}

type rankScan struct {
	result    RankedResult
	terms     map[string]bool
	documents map[[32]byte]rankDocument
	current   rankDocument
	remaining int
}

type rankDocument struct {
	passages, tokens int
	hits             []rankWindow
}

type rankWindow struct {
	text               string
	length, first, end int
}

func bm25(n, df, tf, length int, mean float64) float64 {
	idf := math.Log1p((float64(n-df) + .5) / (float64(df) + .5))
	freq := float64(tf)
	return idf * freq * (rankK1 + 1) / (freq + rankK1*(1-rankB+rankB*float64(length)/mean))
}

func (s *rankScan) score(ctx context.Context, r *CollectionResult) {
	out := &s.result
	df := make(map[string]int)
	var tokens int
	var counts []map[string]int
	for i, doc := range r.Documents {
		// compact has already removed stale groups and remapped files.
		d := s.documents[doc.Digest]
		out.PassageCount += d.passages
		tokens += d.tokens
		for _, window := range d.hits {
			if ctx.Err() != nil {
				return
			}
			spans := doc.Matches[window.first:window.end:window.end]
			freq := map[string]int{}
			for _, l := range spans {
				term := strings.ToLower(l.Text)
				if freq[term] == 0 {
					df[term]++
				}
				freq[term]++
			}
			counts = append(counts, freq)
			out.Results = append(out.Results, RankedPassage{Document: i + 1, Page: spans[0].Page, Length: window.length, Text: window.text, Spans: spans})
		}
		r.Documents[i].Matches = nil
	}
	if out.PassageCount == 0 {
		return
	}
	out.MeanLength = float64(tokens) / float64(out.PassageCount)
	for i := range out.Results {
		if ctx.Err() != nil {
			return
		}
		hit := &out.Results[i]
		for _, term := range out.Terms {
			if tf := counts[i][term]; tf > 0 {
				hit.MatchedTerms = append(hit.MatchedTerms, term)
				hit.Score += bm25(out.PassageCount, df[term], tf, hit.Length, out.MeanLength)
			}
		}
	}
	// Stable ties retain compacted document, physical page and source order.
	sort.SliceStable(out.Results, func(i, j int) bool { return out.Results[i].Score > out.Results[j].Score })
}
