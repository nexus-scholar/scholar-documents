//go:build windows

package documents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// The stream interleaves the columns, placing the right-hand repeated
// passage above the left-hand one. The page has a nonzero crop origin.
func orderStream(heading string) string {
	var s strings.Builder
	if heading != "" {
		fmt.Fprintf(&s, "BT /F1 11 Tf 38 250 Td (%s) Tj ET\n", heading)
	}
	left := []string{"First left column line.", "Rate was -1.25e-03 mg.", "A repeated observation."}
	right := []string{"A repeated observation.", "Results were consistent.", "Last right column line."}
	for i := range left {
		fmt.Fprintf(&s, "BT /F1 9 Tf 30 %d Td (%s) Tj ET\nBT /F1 9 Tf 165 %d Td (%s) Tj ET\n", 220-i*14, left[i], 220-i*14, right[i])
	}
	return s.String()
}

func orderFixture(t *testing.T, stream string) (*Document, string) {
	t.Helper()
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	path := filepath.Join(t.TempDir(), "order.pdf")
	pdf := fixturePDFWithStream(false, "20 20 280 280", stream)
	pdf = bytes.Replace(pdf, []byte("/Rotate 90"), []byte("/Rotate  0"), 1)
	if err := os.WriteFile(path, pdf, 0600); err != nil {
		t.Fatal(err)
	}
	doc, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { doc.Close() })
	return doc, path
}

func TestSuggestReadingOrder(t *testing.T) {
	const heading = "A spanning heading for a two-column study"
	for _, title := range []string{"", heading} {
		t.Run(title, func(t *testing.T) {
			d, path := orderFixture(t, orderStream(title))
			before, err := d.SearchPages("A repeated observation.", 3, 3)
			if err != nil || len(before.Matches) != 2 {
				t.Fatalf("baseline: %v, %+v", err, before)
			}
			t.Logf("PDFium source order: %q", before.Pages[0].Visible)
			got, err := d.SuggestReadingOrder(context.Background(), 3)
			if err != nil || !reflect.DeepEqual(got.Page, before.Pages[0]) || got.Reason != "" {
				t.Fatalf("reading order: %v, %+v", err, got)
			}
			want := []string{"First left column line.", "Rate was -1.25e-03 mg.", "A repeated observation.", "A repeated observation.", "Results were consistent.", "Last right column line."}
			if title != "" {
				want = append([]string{title}, want...)
			}
			if len(got.Lines) != len(want) {
				t.Fatalf("line count: got %d, want %d", len(got.Lines), len(want))
			}
			seen := map[int]bool{}
			raw := []rune(got.Page.Raw)
			for i, loc := range got.Lines {
				if loc.Text != want[i] || loc.Page != 3 || loc.Provenance.RunID == "" || loc.Provenance.RunID != got.Lines[0].Provenance.RunID || loc.Provenance.Authenticity != "unverified" || loc.Visibility != "not-verified" {
					t.Fatalf("line %d: %+v", i, loc)
				}
				text := []rune(loc.Text)
				for j, k := range loc.CharacterIndices {
					if seen[k] || raw[k] != text[j] {
						t.Fatalf("corrupt source map on line %d", i)
					}
					seen[k] = true
				}
			}
			for i, r := range raw {
				if r > ' ' && !seen[i] {
					t.Fatalf("dropped character %d", i)
				}
			}
			first, second := got.Lines[len(want)-4], got.Lines[len(want)-3]
			if first.Region.Left > 35 || first.Region.Bottom > 195 || second.Region.Left < 160 || second.Region.Bottom < 215 || !reflect.DeepEqual(first.CharacterIndices, before.Matches[1].CharacterIndices) || !reflect.DeepEqual(second.CharacterIndices, before.Matches[0].CharacterIndices) {
				t.Fatalf("wrong repeated locations: %+v, %+v", first, second)
			}
			d.Close()
			for _, loc := range got.Lines {
				if _, err = Reopen(path, loc); err != nil {
					t.Fatalf("reopen %q: %v", loc.Text, err)
				}
			}
		})
	}
}

func TestReadingOrderAbstains(t *testing.T) {
	plain := orderStream("")
	cases := map[string]string{
		"numeric table": "BT /F1 9 Tf 30 220 Td (Measurement name) Tj ET\nBT /F1 9 Tf 165 220 Td (Mean and SD) Tj ET\n" +
			"BT /F1 9 Tf 30 206 Td (Group A) Tj ET\nBT /F1 9 Tf 165 206 Td (1.23 mg) Tj ET\n" +
			"BT /F1 9 Tf 30 192 Td (Group B) Tj ET\nBT /F1 9 Tf 165 192 Td (2.34 mg) Tj ET\n",
		"inline numeric row": strings.ReplaceAll(plain, "A repeated observation.", "The repeated statement.") + "BT /F1 9 Tf 30 178 Td (1.245) Tj ET\nBT /F1 9 Tf 165 178 Td (2.34) Tj ET\n",
		"caption below body": plain + "BT /F1 11 Tf 38 165 Td (Figure 1. Caption spans both columns of text.) Tj ET\n",
		"overlapping":        plain + "BT /F1 9 Tf 30 218 Td (Another possible layer.) Tj ET\n",
		"isolated footer":    plain + "BT /F1 9 Tf 30 30 Td (A footer on this page.) Tj ET\n",
		"single column":      "BT /F1 9 Tf 30 220 Td (Only one line of text.) Tj ET\n",
		"hidden":             plain + "q 20 20 20 20 re W n BT /F1 9 Tf 100 100 Td (hidden marker) Tj ET Q\n",
	}
	for name, stream := range cases {
		t.Run(name, func(t *testing.T) {
			d, _ := orderFixture(t, stream)
			got, err := d.SuggestReadingOrder(context.Background(), 3)
			if err != nil || len(got.Lines) != 0 || got.Reason == "" || got.Page.Page != 3 || got.Page.Visible == "" {
				t.Fatalf("ambiguous layout accepted or text lost: %+v, %v", got, err)
			}
			if name == "hidden" && (!strings.Contains(got.Page.Raw, "hidden marker") || !strings.ContainsRune(got.Page.Visible, hiddenBoundary)) {
				t.Fatal("missing omitted text control")
			}
		})
	}
	d, _ := orderFixture(t, plain)
	for _, page := range []int{1, 2} {
		got, err := d.SuggestReadingOrder(context.Background(), page)
		if err != nil || len(got.Lines) != 0 || got.Reason == "" || got.Page.Page != page || got.Page.Visible != "" {
			t.Fatalf("image or blank page: %+v, %v", got, err)
		}
	}
}

func TestReadingOrderRejectsUnsupportedDirection(t *testing.T) {
	d, _ := orderFixture(t, orderStream(""))
	orig := native.getUnicode
	defer func() { native.getUnicode = orig }()
	for _, r := range []rune{'ع', 'א', '\u202e', '٣', '\uFFFC', '漢', '\uFFFD', '\x02', '\x00'} {
		native.getUnicode = func(h uintptr, idx int32) uint32 {
			if idx == 0 {
				return uint32(r)
			}
			return orig(h, idx)
		}
		got, err := d.SuggestReadingOrder(context.Background(), 3)
		if err != nil || len(got.Lines) != 0 || got.Reason == "" || !strings.ContainsRune(got.Page.Visible, r) {
			t.Fatalf("unsupported %U: %+v, %v", r, got, err)
		}
	}
}

func TestReadingOrderDiscardsStaleResults(t *testing.T) {
	for _, name := range []string{"cancel", "source changed"} {
		t.Run(name, func(t *testing.T) {
			d, path := orderFixture(t, orderStream(""))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			orig := native.charBox
			defer func() { native.charBox = orig }()
			native.charBox = func(h uintptr, i int32, a, b, c, e *float64) int32 {
				if i == 0 {
					if name == "cancel" {
						cancel()
					} else if err := os.WriteFile(path, fixturePDF(), 0600); err != nil {
						t.Error(err)
					}
				}
				return orig(h, i, a, b, c, e)
			}
			got, err := d.SuggestReadingOrder(ctx, 3)
			if err == nil || (name == "cancel" && !errors.Is(err, context.Canceled)) || !reflect.DeepEqual(got, ReadingOrder{}) {
				t.Fatalf("stale page returned: %+v, %v", got, err)
			}
		})
	}
}

// Inject Unicode mappings while keeping the same synthetic native geometry.
// This checks character indexing across multibyte symbols, not font rendering.
func TestReadingOrderPreservesMappedSymbols(t *testing.T) {
	d, path := orderFixture(t, orderStream(""))
	orig := native.getUnicode
	defer func() { native.getUnicode = orig }()
	native.getUnicode = func(h uintptr, idx int32) uint32 {
		r := orig(h, idx)
		switch r {
		case '-':
			return '−'
		case 'm':
			return 'μ'
		}
		return r
	}
	got, err := d.SuggestReadingOrder(context.Background(), 3)
	if err != nil || len(got.Lines) != 6 || got.Lines[1].Text != "Rate was −1.25e−03 μg." {
		t.Fatalf("mapped symbols: %+v, %v", got, err)
	}
	d.Close()
	if _, err := Reopen(path, got.Lines[1]); err != nil {
		t.Fatalf("reopen symbols: %v", err)
	}
}

func TestReadingOrderAllowsPageMargins(t *testing.T) {
	for _, tc := range []struct{ name, stream, first, last string }{
		{"page number", orderStream("") + "BT /F1 8 Tf 146 25 Td (13) Tj ET\n", "First left column line.", "13"},
		{"margin footer", orderStream("") + "BT /F1 8 Tf 40 25 Td (Journal of example research and discoveries 2026) Tj ET\n", "First left column line.", "Journal of example research and discoveries 2026"},
		{"offset gutter", strings.ReplaceAll(strings.ReplaceAll(orderStream(""), "30 ", "23 "), "165 ", "145 "), "First left column line.", "Last right column line."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, path := orderFixture(t, tc.stream)
			got, err := d.SuggestReadingOrder(context.Background(), 3)
			if err != nil || len(got.Lines) < 6 || got.Lines[0].Text != tc.first || got.Lines[len(got.Lines)-1].Text != tc.last {
				t.Fatalf("margin: %s, %v", got.Reason, err)
			}
			d.Close()
			if _, err := Reopen(path, got.Lines[len(got.Lines)-1]); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReadingOrderAllowsInkOverhang(t *testing.T) {
	d, path := orderFixture(t, orderStream(""))
	orig := native.charBox
	defer func() { native.charBox = orig }()
	var right float64
	native.charBox = func(h uintptr, i int32, a, b, c, e *float64) int32 {
		ok := orig(h, i, a, b, c, e)
		if i == 0 {
			right = *b
		}
		// Simulate a narrow glyph whose ink ends just before its predecessor.
		if i == 1 {
			*a = right - 1.0
			*b = right - 0.1
		}
		return ok
	}
	got, err := d.SuggestReadingOrder(context.Background(), 3)
	if err != nil || len(got.Lines) != 6 || got.Lines[0].Text != "First left column line." {
		t.Fatalf("ink overhang: %s, %v", got.Reason, err)
	}
	d.Close()
	if _, err := Reopen(path, got.Lines[0]); err != nil {
		t.Fatal(err)
	}
}

func TestReadingOrderSharedGlyphBox(t *testing.T) {
	d, path := orderFixture(t, orderStream(""))
	charBox, textObject := native.charBox, native.textObject
	defer func() { native.charBox = charBox; native.textObject = textObject }()
	// Simulate a character expansion by mapping the second Unicode index
	// to the exact ink box of the first, within the same native object.
	native.charBox = func(h uintptr, i int32, a, b, c, e *float64) int32 {
		if i == 1 {
			i = 0
		}
		return charBox(h, i, a, b, c, e)
	}
	got, err := d.SuggestReadingOrder(context.Background(), 3)
	if err != nil || len(got.Lines) != 6 || got.Lines[0].Text != "First left column line." {
		t.Fatalf("shared glyph: %s, %v", got.Reason, err)
	}
	if _, err := Reopen(path, got.Lines[0]); err != nil {
		t.Fatal(err)
	}
	// An overlaid second text object at the same position is ambiguous.
	native.textObject = func(h uintptr, i int32) uintptr {
		if i == 1 {
			i = 25
		}
		return textObject(h, i)
	}
	got, err = d.SuggestReadingOrder(context.Background(), 3)
	if err != nil || len(got.Lines) != 0 || got.Reason == "" {
		t.Fatalf("overlaid objects: %s, %v", got.Reason, err)
	}
}

func TestReadingOrderReportsProcessedPageIssues(t *testing.T) {
	d, _ := orderFixture(t, orderStream("")+"q 99 75 49 20 re W n BT /F1 14 Tf 100 80 Td (hidden marker 999) Tj ET Q\n")
	search, err := d.SearchPages("hidden", 3, 3)
	if !errors.Is(err, ErrPartial) || len(search.Issues) == 0 || len(search.Pages) != 1 || len(search.Matches) != 1 {
		t.Fatalf("invalid clip control: %v", err)
	}
	order, err := d.SuggestReadingOrder(context.Background(), 3)
	if !errors.Is(err, ErrPartial) || len(order.Lines) != 0 || order.Reason == "" || !reflect.DeepEqual(search.Pages[0], order.Page) || !reflect.DeepEqual(search.Issues, order.Issues) {
		t.Fatalf("partial page: %v, %q, %d lines", err, order.Reason, len(order.Lines))
	}
}

// Keep split margin labels in the page's left-to-right order without
// treating their short text as body columns.
func TestReadingOrderSplitMargins(t *testing.T) {
	stream := orderStream("") + "BT /F1 8 Tf 180 260 Td (Right margin) Tj ET\nBT /F1 8 Tf 30 260 Td (Left margin) Tj ET\nBT /F1 8 Tf 220 32 Td (11) Tj ET\nBT /F1 8 Tf 30 32 Td (Volume) Tj ET\n"
	d, path := orderFixture(t, stream)
	got, err := d.SuggestReadingOrder(context.Background(), 3)
	if err != nil || len(got.Lines) != 10 || got.Lines[0].Text != "Left margin" || got.Lines[1].Text != "Right margin" || got.Lines[8].Text != "Volume" || got.Lines[9].Text != "11" {
		t.Fatalf("margin lines=%d reason=%q err=%v", len(got.Lines), got.Reason, err)
	}
	if _, err := Reopen(path, got.Lines[9]); err != nil {
		t.Fatal(err)
	}
}

func TestReadingOrderWrappedMarker(t *testing.T) {
	stream := strings.Replace(orderStream(""), "A repeated observation.", "A repeated observa-", 1)
	d, path := orderFixture(t, stream)
	got, err := d.SuggestReadingOrder(context.Background(), 3)
	if err != nil || len(got.Lines) != 6 || got.Lines[3].Text != "A repeated observa\x02" || got.Lines[1].Text != "Rate was -1.25e-03 mg." || !slices.Contains(got.Lines[3].Provenance.Warnings, wrapWarning) {
		t.Fatalf("wrapped lines=%d reason=%q err=%v", len(got.Lines), got.Reason, err)
	}
	if _, err := Reopen(path, got.Lines[3]); err != nil {
		t.Fatal(err)
	}
}

func TestReadingOrderRejectsInlineMarker(t *testing.T) {
	d, _ := orderFixture(t, orderStream(""))
	original := native.getUnicode
	defer func() { native.getUnicode = original }()
	native.getUnicode = func(h uintptr, i int32) uint32 {
		if i == 3 {
			return 2
		}
		return original(h, i)
	}
	got, err := d.SuggestReadingOrder(context.Background(), 3)
	if err != nil || len(got.Lines) != 0 || got.Reason != "ambiguous line wrap" {
		t.Fatalf("inline marker: %q, %v", got.Reason, err)
	}
}

// A line suggestion is useful only if the default Reopen render can return it.
func TestReadingOrderTallPage(t *testing.T) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	stream := orderStream("")
	pdf := reviewPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 3600] /CropBox [20 20 280 3500] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		reviewStream(stream),
	})
	d := openClipFixture(t, pdf)
	got, err := d.SuggestReadingOrder(context.Background(), 1)
	if len(got.Lines) > 0 {
		_, replay := Reopen(d.path, got.Lines[0])
		t.Fatalf("suggested %d lines on tall page, reopen: %v", len(got.Lines), replay)
	}
	if err != nil || !strings.Contains(got.Reason, "dimensions exceed limit") || got.Page.Page != 1 || !strings.Contains(got.Page.Visible, "First left column line.") {
		t.Fatalf("lost page or diagnostic: %q %v", got.Reason, err)
	}
}

func TestReadingOrderRuledProseTable(t *testing.T) {
	var body strings.Builder
	rows := [][2]string{
		{"Group one climate data", "Recorded at eastern sites"},
		{"Group two rainfall data", "Reported for inland sites"},
		{"Group three salinity data", "Detected in coastal sites"},
	}
	for i, row := range rows {
		fmt.Fprintf(&body, "BT /F1 9 Tf 30 %d Td (%s) Tj ET\nBT /F1 9 Tf 165 %d Td (%s) Tj ET\n", 220-14*i, row[0], 220-14*i, row[1])
	}
	grid := "q 0.5 w 25 185 250 46 re 150 185 m 150 231 l 25 199 m 275 199 l 25 213 m 275 213 l S Q\n"
	d, _ := orderFixture(t, grid+body.String())
	got, err := d.SuggestReadingOrder(context.Background(), 3)
	if err != nil || len(got.Lines) != 0 || !strings.Contains(got.Reason, "rule") || !strings.Contains(got.Page.Visible, rows[1][1]) {
		t.Fatalf("ruled prose table: %d lines reason=%q err=%v", len(got.Lines), got.Reason, err)
	}
}

func TestReadingOrderCollapsedFooter(t *testing.T) {
	d, path := orderFixture(t, orderStream("")+"BT /F1 8 Tf 1 0 0 0.01 146 25.3 Tm (13) Tj ET\n")
	got, err := d.SuggestReadingOrder(context.Background(), 3)
	if n := len(got.Lines); n != 0 {
		_, replay := Reopen(path, got.Lines[n-1])
		t.Fatalf("suggested %d lines with collapsed footer, reopen: %v", n, replay)
	}
	if err != nil || !strings.Contains(got.Reason, "highlight") || !strings.Contains(got.Page.Visible, "13") {
		t.Fatalf("lost footer or diagnostic: %q %v", got.Reason, err)
	}
}

func TestReadingOrderCancellationDuringRuleCheck(t *testing.T) {
	d, _ := orderFixture(t, orderStream(""))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	render := native.renderBitmap
	defer func() { native.renderBitmap = render }()
	native.renderBitmap = func(bitmap, page uintptr, x, y, w, h, rotate, flags int32) {
		render(bitmap, page, x, y, w, h, rotate, flags)
		cancel()
	}
	got, err := d.SuggestReadingOrder(ctx, 3)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, ReadingOrder{}) {
		t.Fatalf("cancelled raster check returned %d lines, error %v", len(got.Lines), err)
	}
}
