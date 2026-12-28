//go:build windows

package documents

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

// nextKeyword returns offsets in the original filtered rune slice. Keep
// adjacent decimal digits, leading signs and signed exponents together.
// This is keyword analysis, not a unit parser or identifier matcher.
func nextKeyword(text []rune, i int) (int, int) {
	digit := func(j int) bool { return j < len(text) && unicode.IsDigit(text[j]) }
	sign := func(r rune) bool { return r == '+' || r == '-' || r == '−' }
	for i < len(text) {
		if unicode.IsLetter(text[i]) || unicode.IsNumber(text[i]) || sign(text[i]) && digit(i+1) {
			break
		}
		i++
	}
	if i == len(text) {
		return i, i
	}
	j := i + 1
	for ; j < len(text); j++ {
		r := text[j]
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r):
		case r == '.' && digit(j-1) && digit(j+1):
		case sign(r) && j >= i+2 && (text[j-1] == 'e' || text[j-1] == 'E') && digit(j-2) && digit(j+1):
		default:
			return i, j
		}
	}
	return i, j
}

// Commit a page's counts and windows only after all its matching spans have
// usable geometry. Retain only counts for nonmatching passages.
func (s *rankScan) readPage(ctx context.Context, p uintptr, info PageInfo, digest [32]byte, data inspectedPage, budget *collectionBudget, out []Locator) ([]Locator, error) {
	var page rankDocument
	text := data.text
	first, end, length, base := 0, 0, 0, len(out)
	flush := func() {
		if length == 0 {
			return
		}
		page.passages++
		page.tokens += length
		if base < len(out) {
			page.hits = append(page.hits, rankWindow{text: string(text[first:end]), length: length, first: base, end: len(out)})
		}
		length = 0
		base = len(out)
	}
	for start := 0; start < len(text); {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		stop := start
		for stop < len(text) && text[stop] != hiddenBoundary {
			stop++
		}
		for at := start; at < stop; {
			if err := ctx.Err(); err != nil {
				return out, err
			}
			a, b := nextKeyword(text[:stop], at)
			if a == b {
				break
			}
			if s.remaining == 0 || b-a > passageRunes {
				return out, fmt.Errorf("%w: ranked token limit", ErrResourceLimit)
			}
			s.remaining--
			if length == passageTokens || b-first > passageRunes {
				flush()
			}
			if length == 0 {
				first = a
			}
			length++
			end, at = b, b
			if !s.terms[strings.ToLower(string(text[a:b]))] {
				continue
			}
			if budget.matches == 0 || budget.indices < b-a {
				return out, fmt.Errorf("%w: collection match budget", ErrResourceLimit)
			}
			budget.matches--
			budget.indices -= b - a
			loc, err := filteredSpanLocator(p, info, data, digest, a, b)
			if err != nil {
				return out, err
			}
			out = append(out, loc)
		}
		flush()
		start = stop + 1
	}
	s.current.passages += page.passages
	s.current.tokens += page.tokens
	s.current.hits = append(s.current.hits, page.hits...)
	return out, nil
}
