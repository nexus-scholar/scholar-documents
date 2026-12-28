//go:build windows

package documents

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

var (
	citationMarker = regexp.MustCompile(`\[[ \t]*[0-9][0-9 \t,;–—-]{0,62}\]`)
	citationEntry  = regexp.MustCompile(`^(?:\[([0-9]{1,4})\]|([0-9]{1,4})\.)[ \t]+(.+)$`)
	possibleLabel  = regexp.MustCompile(`^(?:\[([0-9]+)\]|([0-9]+)[.)](?:[ \t]|$))`)
	citationYear   = regexp.MustCompile(`\b(?:18|19|20)[0-9]{2}[a-z]?\b`)
	nonCitation    = regexp.MustCompile(`(?i)\b(?:eq(?:uation)?s?|fig(?:ure)?s?|tables?|steps?|index|arrays?|rows?|columns?|algorithms?|sections?|samples?)\.?$`)
)

func citationNumber(text string) int {
	if len(text) == 0 || len(text) > 4 || text[0] == '0' {
		return 0
	}
	n, err := strconv.Atoi(text)
	if err != nil {
		return 0
	}
	return n
}

func (s *citationScan) line(line string, loc func(int, int) (Locator, error)) error {
	heading := strings.TrimSuffix(line, ":")
	if strings.EqualFold(heading, "References") || strings.EqualFold(heading, "Bibliography") {
		s.headings++
		l, err := loc(0, utf8.RuneCountInString(line))
		if err != nil {
			return err
		}
		if l.Visibility == "uncertain" {
			s.unsafeList = true
		}
		return nil
	}
	if s.headings > 0 {
		m := citationEntry.FindStringSubmatch(line)
		if m == nil {
			// A detached year or page number can look like a broken
			// label. Veto any matching target without inventing a new entry.
			if label := possibleLabel.FindStringSubmatch(line); label != nil {
				if n, err := strconv.Atoi(label[1] + label[2]); err == nil && n > 0 && n <= 9999 {
					s.incompleteLabels[n] = true
				}
			}
			return nil
		}
		if strings.ContainsRune(line, hiddenBoundary) || citationMarker.MatchString(m[3]) {
			s.unsafeList = true
			return nil
		}
		n := citationNumber(m[1] + m[2])
		if n == 0 {
			s.unsafeList = true
			return nil
		}
		l, err := loc(0, utf8.RuneCountInString(line))
		if err != nil {
			return err
		}
		style := byte('.')
		if line[0] == '[' {
			style = '['
		}
		s.styles[style] = true
		s.References = append(s.References, CitationReference{Number: n, Source: l})
		return nil
	}
	at, pos := 0, 0
	for _, pair := range citationMarker.FindAllStringIndex(line, -1) {
		a, b := pair[0], pair[1]
		pos += utf8.RuneCountInString(line[at:a])
		at = a
		marker, err := loc(pos, pos+utf8.RuneCountInString(line[a:b]))
		if err != nil {
			return err
		}
		m := CitationMention{Number: citationNumber(line[a+1 : b-1]), Source: marker, Status: "unresolved"}
		switch {
		case m.Number == 0:
			m.Reason = "unsupported group, range or number"
		case !citationProse(line, a, b):
			m.Reason = "insufficient prose context or possible non-citation"
		case marker.Visibility == "uncertain":
			m.Reason = "uncertain marker visibility"
		}
		s.Mentions = append(s.Mentions, m)
	}
	return nil
}

func citationProse(line string, a, b int) bool {
	prev, _ := utf8.DecodeLastRuneInString(line[:a])
	next, _ := utf8.DecodeRuneInString(line[b:])
	if !unicode.IsSpace(prev) || unicode.IsLetter(next) || unicode.IsDigit(next) {
		return false
	}
	// Bounded context avoids rescanning a long line for every marker.
	prefix := strings.TrimSpace(line[max(0, a-160):a])
	suffix := strings.TrimSpace(line[b:min(len(line), b+32)])
	after, _ := utf8.DecodeRuneInString(suffix)
	before, _ := utf8.DecodeLastRuneInString(prefix)
	if strings.ContainsRune("[=]–—-+×*/", after) || strings.ContainsRune("[=–—-+×*/", before) {
		return false
	}
	return len(strings.Fields(prefix)) >= 2 && strings.IndexFunc(prefix, unicode.IsLetter) >= 0 &&
		!nonCitation.MatchString(prefix) && !strings.ContainsRune(prefix, '=') && !strings.ContainsRune(prefix, hiddenBoundary)
}

// Never infer a target just from position in the list. Require one
// explicit heading and a coherent sequence of printed numbers.
func (s *citationScan) resolve() {
	ids := map[int]int{}
	duplicate, sequence := false, true
	evidence := 0
	for j, r := range s.References {
		if ids[r.Number] != 0 {
			duplicate = true
		}
		ids[r.Number] = j + 1
		if r.Number != j+1 {
			sequence = false
		}
		if citationYear.MatchString(r.Source.Text) || strings.Count(r.Source.Text, ",") >= 2 {
			evidence++
		}
	}
	reason := ""
	ambiguous := false
	switch {
	case !s.Complete || len(s.NoTextPages) > 0:
		reason = "incomplete or missing text layer"
	case s.headings == 0:
		reason = "no supported bibliography heading"
	case s.headings > 1 || duplicate || len(s.styles) > 1:
		reason = "multiple headings, duplicate labels or mixed numbering"
		ambiguous = true
	case s.unsafeList || !sequence || evidence < 2:
		reason = "insufficient or inconsistent bibliography evidence"
	}
	if reason != "" {
		s.Warnings = append(s.Warnings, reason)
	}
	for j := range s.Mentions {
		m := &s.Mentions[j]
		ix := ids[m.Number]
		switch {
		case m.Reason != "":
			continue
		case reason != "":
			m.Reason = reason
			if ambiguous {
				m.Status = "ambiguous"
			}
		case s.incompleteLabels[m.Number]:
			m.Status = "ambiguous"
			m.Reason = "possible incomplete or duplicate label"
		case s.obscured[m.Number]:
			m.Reason = "reference number lacks supporting ink"
		case ix == 0:
			m.Reason = "no matching numbered entry"
		default:
			target := s.References[ix-1].Source
			body := citationEntry.FindStringSubmatch(target.Text)[3]
			if target.Visibility == "uncertain" || strings.IndexFunc(body, unicode.IsLetter) < 0 || len(strings.Fields(body)) < 3 ||
				!(citationYear.MatchString(body) || strings.ContainsAny(body, ",;.")) {
				m.Reason = "uncertain or unsupported reference opening"
				continue
			}
			m.Status = "suggested"
			m.Reference = ix
			m.Reason = "unique printed number in a candidate bibliography"
		}
	}
}
