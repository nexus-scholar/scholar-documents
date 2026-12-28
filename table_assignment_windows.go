//go:build windows

package documents

import (
	"strconv"
	"strings"
)

// Return the exact key including its separator. An assignment is a
// literal, never an expression to evaluate or a replacement header.
func reading(s string) (key, unit string, ok bool) {
	if i := strings.IndexAny(s, "=:"); i >= 0 {
		if i == 0 || i > 16 {
			return "", "", false
		}
		for _, r := range s[:i] {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
				return "", "", false
			}
		}
		key, s = s[:i+1], s[i+1:]
	}
	unit, ok = measurementUnit(s)
	// A bare single variable is indistinguishable from a derivation step.
	return key, unit, ok && (len(key) != 2 || unit != "")
}

func sampleLabel(s string) bool {
	if tableLabel(s) {
		return true
	}
	k, unit, ok := reading(s)
	return ok && k != "" && unit != ""
}

// Step numbers aligned next to equations do not constitute a measurement.
// Treat an uninterrupted integer sequence as ambiguous even without a title.
func counterColumn(lines []tableLine, col int, data inspectedPage) bool {
	switch strings.ToLower(lines[0].fields[col].literal(data)) {
	case "index", "id", "step", "number", "no", "counter":
		return true
	}
	var prev, step int64
	for i, row := range lines[1:] {
		n, err := strconv.ParseInt(row.fields[col].literal(data), 10, 32)
		if err != nil {
			return false
		}
		if i == 1 {
			step = n - prev
		}
		if i > 0 && (step != 1 && step != -1 || n-prev != step) {
			return false
		}
		prev = n
	}
	return true
}

// Resolve the assignment exception only on a complete, headed matrix.
// Keep a separate numeric observation in every row. A sequence of
// substitutions with no independent measurement is not sufficient.
func assignmentMatrix(lines []tableLine, data inspectedPage) bool {
	if len(lines) < 4 || len(lines) > 31 || !headerLine(lines[0], data) || !consistentColumns(lines) {
		return false
	}
	keys := make([]string, len(lines[0].fields))
	var labelUnit string
	for i, row := range lines[1:] {
		assigned := false
		for j, f := range row.fields {
			s := f.literal(data)
			key := ""
			if j != 0 || !tableLabel(s) {
				k, u, ok := reading(s)
				if !ok {
					return false
				}
				key = k
				if j == 0 {
					if k == "" || u == "" || i > 0 && u != labelUnit {
						return false
					}
					labelUnit = u
				}

				assigned = assigned || k != ""
			}
			if i > 0 && keys[j] != key {
				return false
			}
			keys[j] = key
		}
		if !assigned {
			return false
		}
	}
	for j, key := range keys {
		if j > 0 && key == "" && !counterColumn(lines, j, data) {
			return true
		}
	}
	return false
}

func supportedAssignments(lines []tableLine, data inspectedPage) bool {
	for _, row := range lines {
		for _, f := range row.fields {
			for _, g := range f.glyphs {
				if r := data.text[g.index]; r == '=' || r == ':' {
					return assignmentMatrix(lines, data)
				}
			}
		}
	}
	return true
}

// A tightly spaced block of broad, alphabetic context lines can
// precede a single header. Keep those lines in the review region,
// never assign them to a column or silently discard a numeric line.
func leadingContext(lines []tableLine, b bodyBounds, data inspectedPage) int {
	for i, line := range lines {
		if len(line.fields) != 1 {
			if i >= 2 && len(lines)-i >= 4 && headerLine(line, data) && line.top > lines[i-1].bottom && line.y-lines[i-1].y < 26 {
				return i
			}
			return 0
		}
		f := line.fields[0]
		if f.right-f.left < .7*(b.u-b.x) || len(f.glyphs) < 20 || i > 0 && line.y-lines[i-1].y >= 26 {
			return 0
		}
		for _, g := range f.glyphs {
			r := data.text[g.index]
			if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z') {
				return 0
			}
		}
	}
	return 0
}
