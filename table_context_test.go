//go:build windows

package documents

import (
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
)

// Original synthetic arrangements. Coordinates are known before extraction.
func contextRows(rows [][]string, xs []int, top, step int) string {
	var b strings.Builder
	for i, row := range rows {
		for j, s := range row {
			if s != "" {
				fmt.Fprintf(&b, "BT /F1 10 Tf %d %d Td (%s) Tj ET\n", xs[j], top-i*step, s)
			}
		}
	}
	return b.String()
}

func TestContextWideMeasurements(t *testing.T) {
	// Every field exceeds four ems. A narrative test based on length alone
	// discards this complete body, although its second column is numeric.
	stream := "q .5 w 30 242 m 268 242 l 30 185 m 268 185 l S Q\n" + contextRows([][]string{
		{"Sampling site", "Concentration"}, {"Northern station", "-123.4567 mg"}, {"Southern station", "+234.5678 mg"},
	}, []int{36, 161}, 230, 16)
	out, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
	if err != nil || len(out.Tables) != 1 || out.Tables[0].Kind != "rule-pair" || len(out.Tables[0].Cells) != 6 {
		t.Fatalf("lost numeric body %v reason=%q bodies=%d", err, out.Reason, len(out.Tables))
	}
}

func TestContextAdjacentLabel(t *testing.T) {
	for _, rules := range []bool{false, true} {
		stream := measurementStream(230, rules) + "BT /F1 10 Tf 35 172 Td (NOTE) Tj ET\n"
		out, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
		if err != nil || len(out.Tables) != 1 {
			t.Fatalf("rules=%v %v missing region", rules, err)
		}
		b := out.Tables[0].Source.Region
		// The adjacent capital ink reaches above y179, while the last row
		// starts at y182. Neither may leak across the boundary.
		if b.Bottom < 179.5 || b.Bottom > 182 {
			t.Fatalf("rules=%v edge %.3f intersects adjacent label or cuts value", rules, b.Bottom)
		}
		if len(out.Tables[0].Cells) != 0 {
			t.Fatal("ambiguous neighbor should withhold text")
		}
	}
}

func TestContextIndependentColumns(t *testing.T) {
	rows := [][]string{{"Site", "Mass"}, {"North", "-1.5 mg"}, {"East", "3.4 mg"}, {"South", "9.6 mg"}}
	first := contextRows(rows, []int{28, 76}, 225, 16)
	second := contextRows(rows, []int{171, 218}, 225, 16)
	for _, right := range []string{second, contextRows([][]string{{"Several authors compared"}, {"these results in a series"}, {"of trials over two years"}, {"and reported the mean"}}, []int{155}, 225, 16)} {
		res, err := measurementDoc(t, first+right).SuggestTables(t.Context(), 3)
		want := 1
		if right == second {
			want = 2
		}
		if err != nil || len(res.Tables) != want {
			t.Fatalf("got %d bodies, want %d %v", len(res.Tables), want, err)
		}
		for _, tab := range res.Tables {
			if tab.Source.Region.Left < 140 && tab.Source.Region.Right > 140 {
				t.Fatal("crossed page gutter")
			}
			if len(tab.Cells) != 8 || tab.Cells[3].Text != "-1.5 mg" || tab.Cells[3].ColumnHeader != 2 {
				t.Fatalf("cell link %d %s", len(tab.Cells), tab.Reason)
			}
		}
	}
}
func TestContextHeaderAndGaps(t *testing.T) {
	for name, rows := range map[string][][]string{
		"offset heading": {{"Site", "Mass", "Flux"}, {"North", "12.7 mg", "15 W"}, {"South", "-3 mg", "17 W"}, {"East", "8 mg", "19 W"}},
		"missing middle": {{"Site", "Mass", "Flux"}, {"North", "12.7 mg", "15 W"}, {"South", "", "17 W"}, {"East", "8 mg", "19 W"}, {"West", "1 mg", "10 W"}},
	} {
		t.Run(name, func(t *testing.T) {
			stream := contextRows(rows, []int{32, 100, 200}, 220, 16)
			if name == "offset heading" {
				stream = strings.Replace(stream, "100 220 Td", "116 220 Td", 1)
			}
			out, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
			if err != nil || len(out.Tables) != 1 || out.Tables[0].Source.Region.Top < 227 || out.Tables[0].Source.Region.Bottom > float64(220-16*(len(rows)-1)) {
				t.Fatalf("lost heading/row: %d bodies %v", len(out.Tables), err)
			}
			if len(out.Tables[0].Cells) > 0 {
				t.Fatal("unreliable association")
			}
		})
	}
}

func TestContextNegatives(t *testing.T) {
	for name, rows := range map[string][][]string{
		"equations":         {{"x", "= 1", "2+3"}, {"y", "= 2", "3+4"}, {"z", "= 3", "4+5"}},
		"paragraph":         {{"Methods", "Samples"}, {"Group A", "12 participants"}, {"Group B", "15 participants"}, {"Group C", "10 participants"}},
		"numbered formulas": {{"a", "2+4", "= 6"}, {"b", "3+1", "= 4"}, {"c", "1+6", "= 7"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, rules := range []string{"", "q .5 w 30 242 m 268 242 l 30 155 m 268 155 l S Q\n"} {
				out, err := measurementDoc(t, rules+contextRows(rows, []int{35, 113, 216}, 225, 16)).SuggestTables(t.Context(), 3)
				if err != nil || len(out.Tables) != 0 {
					t.Fatalf("rules=%t false suggestion count=%d err=%v", rules != "", len(out.Tables), err)
				}
			}
		})
	}
}
func TestContextConflictingHeaders(t *testing.T) {
	for _, stream := range []string{
		strings.Replace(measurementStream(230, true), "(Flux)", "(Mass)", 1),
		strings.Replace(measurementStream(230, true), "(Mass)", "(Mass \\(kg\\))", 1),
		strings.Replace(measurementStream(230, true), "0.25 mg", "0.25 kg", 1),
		strings.Replace(measurementStream(230, true), "0.25 mg", "0.25.1 mg", 1),
	} {
		out, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
		if err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != 0 {
			t.Errorf("conflicting or invalid value: %v %d bodies", err, len(out.Tables))
		}
	}
}

func TestContextRulePairAcrossNarrative(t *testing.T) {
	for _, second := range []bool{false, true} {
		stream := measurementStream(240, false) + "q .5 w 30 253 m 265 253 l 30 235 m 265 235 l 30 46 m 265 46 l S Q\n"
		for y := 175; y >= 125; y -= 12 {
			stream += fmt.Sprintf("BT /F1 9 Tf 36 %d Td (The two runs used the same preparation protocol.) Tj ET\n", y)
		}
		want := 1
		if second {
			stream += measurementStream(100, true)
			want++
		}
		res, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
		if err != nil || len(res.Tables) != want {
			t.Fatalf("expected %d distinct bodies, got %d %v", want, len(res.Tables), err)
		}
		if b := res.Tables[0].Source.Region; b.Bottom < 183 || b.Bottom > 192 || b.Top < 247 {
			t.Fatalf("bad section edge %v", b)
		}
		if second && res.Tables[1].Source.Region.Top > 115 {
			t.Fatal("lower region swallowed prose")
		}
	}
}

func TestContextPreserveBodyWithWideNotes(t *testing.T) {
	// Long labels in a single line may sit between distinct data rows.
	stream := measurementStream(230, true) + "BT /F1 7 Tf 35 206 Td (Treatment response after the second assessment) Tj ET\n"
	res, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
	if err != nil || len(res.Tables) != 1 || res.Tables[0].Source.Region.Bottom > 182 || len(res.Tables[0].Cells) != 0 {
		t.Fatalf("note displaced the body: %d %v", len(res.Tables), err)
	}
}

func TestContextPartialRuleAndIdentifiers(t *testing.T) {
	rows := [][]string{{"Sample", "Mass \\(mg\\)", "Flux"}, {"Plot 12", "-0.234 mg", "3.6e-8 W"}, {"Plot 14", "12.1 mg", "+0.150 W"}}
	stream := contextRows(rows, []int{32, 112, 202}, 220, 16)
	for _, tc := range []struct {
		rule      string
		supported bool
	}{{"", false}, {"q .5 w 30 215 m 112 215 l 114 215 m 260 215 l S Q\n", true}, {"q .5 w 30 215 m 92 215 l S Q\n", false}} {
		rule := tc.rule
		out, err := measurementDoc(t, rule+stream).SuggestTables(t.Context(), 3)
		if err != nil {
			t.Fatal(err)
		}
		if !tc.supported {
			if len(out.Tables) != 0 {
				t.Fatal("two short rows lack rule support")
			}
			continue
		}
		if len(out.Tables) != 1 || len(out.Tables[0].Cells) != 9 {
			t.Fatalf("two rows across segmented rule %d", len(out.Tables))
		}
		c := out.Tables[0].Cells
		if c[4].Text != "-0.234 mg" || c[c[4].RowHeader-1].Text != "Plot 12" || c[c[4].ColumnHeader-1].Text != "Mass (mg)" {
			t.Fatal("wrong unit or header")
		}
	}
}

func TestContextNoSplitNumber(t *testing.T) {
	for _, bad := range []string{"3E", "3.12E-", "2.1.3", "1O.4", "3 participants", "4+5", "2,3.1", "18 mg*", "--5", "5e2e3", "3 mg/kg/s"} {
		if _, ok := measurementUnit(bad); ok {
			t.Errorf("ambiguous %q", bad)
		}
	}
	for _, good := range []string{"-3.2 mg", "−3.2 μg", "+1,5E-2 W", "0.0001", "3.5%", "23 °C", "0.001 kg/m", "0.45 kg/m2", "13 cm2"} {
		if _, ok := measurementUnit(good); !ok {
			t.Errorf("unsupported %q", good)
		}
	}
}

func TestContextHeaderUnitAbstention(t *testing.T) {
	base := measurementStream(230, true)
	for _, title := range []string{"Mass kg", "Mass / kg", "Mass \\(kg\\)"} {
		s := strings.Replace(base, "(Mass)", "("+title+")", 1)
		out, err := measurementDoc(t, s).SuggestTables(t.Context(), 3)
		if err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != 0 {
			t.Errorf("conflicting heading %q not withheld", title)
		}
	}
}

func TestContextUnitColumn(t *testing.T) {
	for _, border := range []string{"", "q .5 w 30 240 m 270 240 l 30 150 m 270 150 l S Q\n"} {
		rows := [][]string{{"Parameter", "Value", "Unit"}, {"Mass", "-1.25", "mg"}, {"Pressure", "2.1e-3", "kPa"}, {"Temperature", "23.7", "K"}}
		base := border + contextRows(rows, []int{34, 124, 211}, 223, 17)
		out, err := measurementDoc(t, base).SuggestTables(t.Context(), 3)
		if err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != 12 {
			t.Fatalf("units: %v %d tables", err, len(out.Tables))
		}
		c := out.Tables[0].Cells
		for i, want := range []string{"mg", "kPa", "K"} {
			v := c[4+i*3]
			if v.UnitCell != 6+i*3 || c[v.UnitCell-1].Text != want || c[v.UnitCell-1].Row != v.Row || v.ColumnHeader != 2 || v.RowHeader != 4+i*3 {
				t.Fatal("unit association")
			}
		}
		for _, bad := range []string{strings.Replace(base, "(Unit)", "(Other)", 1), strings.Replace(base, "(-1.25)", "(-1.25 kg)", 1), base + "1 g 210 204 12 12 re f\n"} {
			out, err := measurementDoc(t, bad).SuggestTables(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			for _, b := range out.Tables {
				if len(b.Cells) != 0 {
					t.Fatal("unreliable unit link")
				}
			}
		}
	}
}

func TestContextCompetingRule(t *testing.T) {
	rows := [][]string{{"Site", "Mass"}, {"Alpha", "-2.0 mg"}, {"Beta", "3.7 mg"}, {"Gamma", "8.1 mg"}}
	stream := "q .5 w 23 245 m 277 245 l 23 122 m 277 122 l S Q\n"
	stream += contextRows(rows, []int{28, 76}, 225, 16) + contextRows(rows, []int{171, 218}, 225, 16)
	for _, scenario := range []struct{ y, want int }{{153, 0}, {146, 8}} {
		page := stream + contextRows([][]string{{"These measurements were made in triplicate."}, {"The labels refer to independent sampling sites."}}, []int{30}, scenario.y, 14)
		out, err := measurementDoc(t, page).SuggestTables(t.Context(), 3)
		if err != nil || len(out.Tables) != 2 {
			t.Fatalf("two tables enclosed by unrelated page rules: %v %d", err, len(out.Tables))
		}
		for _, tab := range out.Tables {
			if len(tab.Cells) != scenario.want || tab.Source.Region.Bottom < 164 {
				t.Fatalf("overreach or missing cells %v %d %s", tab.Source.Region, len(tab.Cells), tab.Reason)
			}
		}
	}
}

func TestContextYearHeadings(t *testing.T) {
	rows := [][]string{{"Sampling site", "2018", "2021", "2023"}, {"Plot A1", "-12.5", "16.3", "5.1"}, {"Plot B2", "3.9", "2.5", "-6.0"}}
	outer := "q .5 w 28 237 m 270 237 l 28 172 m 270 172 l S Q\n"
	body := contextRows(rows, []int{32, 118, 170, 220}, 220, 16)
	for _, tc := range []struct {
		divider string
		want    int
	}{{"", 0}, {"q .5 w 28 215 m 270 215 l S Q\n", 12}, {"q .5 w 28 215 m 136 215 l S Q\n", 0}} {
		out, err := measurementDoc(t, outer+tc.divider+body).SuggestTables(t.Context(), 3)
		if err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != tc.want {
			t.Fatalf("want %d cells, err %v", tc.want, err)
		}
		if tc.want > 0 {
			c := out.Tables[0].Cells
			if c[c[11].RowHeader-1].Text != "Plot B2" || c[c[11].ColumnHeader-1].Text != "2023" {
				t.Fatal("year mapping")
			}
		}
	}
}
func TestContextHeadingTokens(t *testing.T) {
	base := measurementStream(230, true)
	for _, tc := range []struct {
		title string
		want  int
	}{
		{"CO2", 12}, {"CO2 \\(mg\\)", 12}, {"CO2 \\(kg\\)", 0}, {"A-1", 12}, {"2.5", 0}, {"2022", 0},
	} {

		stream := strings.Replace(base, "(Mass)", "("+tc.title+")", 1)
		out, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
		if err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != tc.want {
			t.Errorf("heading %q want %d cells", tc.title, tc.want)
		}
	}
}
func TestContextSeparateHeaderWords(t *testing.T) {
	base := measurementStream(230, true)
	for _, tc := range []struct {
		last string
		want int
	}{{"mg", 12}, {"kg", 0}} {
		stream := strings.Replace(base, "(Mass) Tj ET", "(Mass) Tj ET BT /F1 10 Tf 137 230 Td (\\("+tc.last+"\\)) Tj ET", 1)
		out, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
		if err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != tc.want {
			t.Fatalf("split heading want %d cells, err %v", tc.want, err)
		}
		if tc.want > 0 && out.Tables[0].Cells[1].Text != "Mass (mg)" {
			t.Fatal("changed header literal")
		}
	}
}

func TestContextLocalBodyWithinPageRules(t *testing.T) {
	stream := "q .5 w 30 260 m 265 260 l 30 80 m 265 80 l S Q\n"
	stream += contextRows([][]string{{"Laboratory measurements"}, {"Repeated sampling protocol"}}, []int{35}, 245, 16)
	stream += measurementStream(204, false)
	stream += contextRows([][]string{{"Treatment was applied outdoors."}, {"All samples were stored overnight."}}, []int{35}, 128, 16)
	out, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
	if err != nil || len(out.Tables) != 1 {
		t.Fatalf("got %d regions %v", len(out.Tables), err)
	}
	b := out.Tables[0].Source.Region
	if b.Top > 225 || b.Bottom < 140 || b.Bottom > 156 || b.Top < 211 {
		t.Fatalf("page furniture included %v", b)
	}
}

func TestContextDoNotDiscardScientificRows(t *testing.T) {
	stream := measurementStream(220, false) + "q .5 w 30 240 m 265 240 l 30 89 m 265 89 l S Q\n"
	stream += contextRows([][]string{{"West", "0.03 mg", "-23 W"}, {"North", "0.18 mg", "-18 W"}}, []int{35, 110, 195}, 140, 27)
	out, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
	if err != nil || len(out.Tables) != 1 || out.Tables[0].Source.Region.Bottom > 113 {
		t.Fatalf("lost last scientific row %v", err)
	}
}

func TestContextUnitExponentHeading(t *testing.T) {
	stream := strings.ReplaceAll(measurementStream(230, true), " mg) Tj", ") Tj")
	stream = strings.Replace(stream, "(Mass)", "(Load \\(kg/m2\\))", 1)
	out, err := measurementDoc(t, stream).SuggestTables(t.Context(), 3)
	if err != nil || len(out.Tables) != 1 || len(out.Tables[0].Cells) != 12 {
		t.Fatalf("literal exponent heading: %v tables %d", err, len(out.Tables))
	}
	if c := out.Tables[0].Cells; c[1].Text != "Load (kg/m2)" || c[4].Text != "-12.5" || c[4].ColumnHeader != 2 {
		t.Error("unit propagated or exponent lost")
	}
}

func TestContextMeasurementMatrix(t *testing.T) {
	// Five sites, six independent measurements per site, known baselines.
	headings := []string{"Site", "Dose", "Mass", "Flow", "Rate", "Temp", "Bias"}
	values := []string{"-1.25", "0.2 mg", "2E-4", "4.5%", "20.2", "-0,5"}
	for _, rules := range []bool{false, true} {
		var body strings.Builder
		if rules {
			body.WriteString("q .5 w 25 250 m 275 250 l 25 226 m 275 226 l 25 123 m 275 123 l S Q\n")
		}
		for i := 0; i <= 5; i++ {
			for j, s := range headings {
				if i > 0 {
					if j == 0 {
						s = fmt.Sprintf("Site %d", i)
					} else {
						s = values[j-1]
					}
				}
				fmt.Fprintf(&body, "BT /F1 7 Tf %d %d Td (%s) Tj ET\n", 30+35*j, 235-20*i, s)
			}
		}
		doc := measurementDoc(t, body.String())
		result, err := doc.SuggestTables(t.Context(), 3)
		if err != nil || len(result.Tables) != 1 || len(result.Tables[0].Cells) != 42 {
			t.Fatalf("rules=%v missing matrix: %v %d bodies", rules, err, len(result.Tables))
		}
		cells := result.Tables[0].Cells
		if err := doc.Close(); err != nil {
			t.Fatal(err)
		}
		fresh, err := Open(doc.path)
		if err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= 5; i++ {
			for j, s := range values {
				c := cells[i*7+j+1]
				if c.Text != s || c.RowHeader != i*7+1 || c.ColumnHeader != j+2 || cells[c.RowHeader-1].Text != fmt.Sprintf("Site %d", i) || cells[c.ColumnHeader-1].Text != headings[j+1] {
					t.Fatalf("association %d/%d", i, j)
				}
				loc := c.Source
				x, y := float64(30+35*(j+1)), float64(235-20*i)
				b := loc.Region
				if loc.Page != 3 || loc.Digest != fresh.digest || math.Abs(b.Left-x) > 1 || b.Bottom < y-2 || b.Top > y+7 || b.Top < y+4 || b.Right > x+30 {
					t.Fatalf("field %d/%d escaped its known box: %v", i, j, b)
				}
				for _, width := range []int{800, 1600} {
					im, e := fresh.RenderRegionAtWidth(loc, width)
					if e != nil || im.Bounds().Dx() != width {
						t.Fatalf("reopen at %d: %v", width, e)
					}
				}
			}
		}
		if err := os.WriteFile(doc.path, fixturePDF(), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := fresh.RenderRegionAtWidth(cells[8].Source, 800); err == nil {
			t.Fatal("accepted a changed source")
		}
		fresh.Close()
	}
}
