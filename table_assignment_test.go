//go:build windows

package documents

import (
	"fmt"
	"strings"
	"testing"
)

// The table and expected literals share authored coordinates.
func assayTable(rows [][]string, ruled bool) string {
	s := contextRows(rows, []int{32, 103, 195}[:len(rows[0])], 228, 18)
	if ruled {
		s = "q .5 w 24 244 m 275 244 l 24 154 m 275 154 l S Q\n" + s
	}
	return s
}

func TestAssayLiterals(t *testing.T) {
	for name, rows := range map[string][][]string{
		"equals":      {{"Sample", "Dose", "Response"}, {"Plot 1", "dose=-1.2 mg", "+1.0E-3 W"}, {"Plot 2", "dose=+0.5 mg", "-0,5 W"}, {"Plot 3", "dose=0.8 mg", "2 W"}},
		"condition":   {{"Setting", "Mass", "Bias"}, {"T=20 C", "-1 mg", "+0.2"}, {"T=25 C", "2 mg", "-0.4"}, {"T=30 C", "6 mg", "0.8"}},
		"count":       {{"Station", "Count"}, {"North", "10 cycles"}, {"South", "11 cycles"}, {"East", "20 cycles"}},
		"uncertainty": {{"Site", "Result"}, {"North", "-1.2 +/- 0.1 mg"}, {"South", "+2.5 +/- 0.4 mg"}, {"East", "1.2 +/- 0.5 mg"}},
		"unit":        {{"Sample", "Value", "Unit"}, {"Plot 1", "-1.2E-3", "kg/m2"}, {"Plot 2", "0,025", "mg"}, {"Plot 3", "-1.0", "kPa"}},
	} {
		for _, ruled := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/rules=%t", name, ruled), func(t *testing.T) {
				d := measurementDoc(t, assayTable(rows, ruled))
				out, err := d.SuggestTables(t.Context(), 3)
				if err != nil || len(out.Tables) != 1 {
					t.Fatalf("missing body %v %s", err, out.Reason)
				}
				tab := out.Tables[0]
				if ruled && tab.Kind != "rule-pair" {
					t.Error("lost rule boundaries")
				}
				n := len(rows[0])
				if len(tab.Cells) != len(rows)*n {
					t.Fatalf("cells %d: %s", len(tab.Cells), tab.Reason)
				}
				for i, row := range rows {
					for j, v := range row {
						c := tab.Cells[i*n+j]
						if v != c.Text || c.Row != i+1 || c.Column != j+1 || c.Source.Digest != d.digest || c.Source.Page != 3 || !validVisualRegion(c.Source.Region, tab.Source.Region) {
							t.Fatalf("literal or location changed at %d/%d", i, j)
						}
						if i > 0 && j > 0 && (c.RowHeader != i*n+1 || c.ColumnHeader != j+1) {
							t.Fatalf("bad header %d/%d", i, j)
						}
						if name == "unit" && i > 0 && j == 1 && c.UnitCell != i*n+3 {
							t.Error("wrong unit")
						}
					}
				}
			})
		}
	}
}

func TestAssayRejectsEquationsAndProse(t *testing.T) {
	for name, rows := range map[string][][]string{
		"steps":         {{"f0\\(x\\)", "= 1x + 2", "\\(1\\)"}, {"f1\\(x\\)", "= 2x + 3", "\\(2\\)"}, {"f2\\(x\\)", "= 3x + 4", "\\(3\\)"}},
		"indexed steps": {{"Stage", "Equation", "Index"}, {"Line 1", "xy=2", "1"}, {"Line 2", "xy=4", "2"}, {"Line 3", "xy=6", "3"}},
		"counter":       {{"Stage", "Equation", "Order"}, {"Line 1", "xy=2", "7"}, {"Line 2", "xy=4", "8"}, {"Line 3", "xy=6", "9"}},
		"named steps":   {{"Stage", "Equation", "Index"}, {"Line 1", "x=2", "1"}, {"Line 2", "x=4", "2"}, {"Line 3", "x=6", "3"}},
		"algebra":       {{"Input", "Result"}, {"x=2", "= 2 + 5"}, {"x=3", "= 3 + 5"}, {"x=4", "= 4 + 5"}},
		"prose":         {{"Treatment", "Notes"}, {"Group A", "12 participants"}, {"Group B", "14 participants"}, {"Group C", "21 participants"}},
		"unheaded":      {{"slope=1", "3", "4"}, {"slope=2", "4", "5"}, {"slope=3", "5", "6"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, ruled := range []bool{false, true} {
				out, err := measurementDoc(t, assayTable(rows, ruled)).SuggestTables(t.Context(), 3)
				if err != nil || len(out.Tables) != 0 {
					t.Errorf("ruled=%t false offers=%d, %v", ruled, len(out.Tables), err)
				}
			}
		})
	}
}

func TestAssayNoUnsafeTranscription(t *testing.T) {
	rows := [][]string{{"Sample", "Dose", "Rate"}, {"Bay A", "dose=-2 mg", "5.4"}, {"Bay B", "dose=-4 mg", "1.1"}, {"Bay C", "dose=3 mg", "2.2"}}
	base := assayTable(rows, true)
	for name, s := range map[string]string{
		"missing sign ink": base + "1 g 127 209 6 9 re f\n",
		"mixed key":        strings.Replace(base, "dose=3", "rate=3", 1),
		"unit":             strings.Replace(base, "dose=3 mg", "dose=3 kg", 1),
		"missing":          strings.Replace(base, "dose=3 mg", "dose=", 1),
		"algebra":          strings.Replace(base, "dose=3 mg", "dose=3+4", 1),
		"footnote":         strings.Replace(base, "5.4", "5.4*", 1),
	} {
		t.Run(name, func(t *testing.T) {
			out, err := measurementDoc(t, s).SuggestTables(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			for _, tab := range out.Tables {
				if len(tab.Cells) > 0 {
					t.Fatal("unsafe text")
				}
			}
		})
	}
}

func TestAssayContextLines(t *testing.T) {
	s := "q .5 w 24 256 m 276 256 l 24 106 m 276 106 l S Q\n"
	for i, text := range []string{"Recording stations across the southern valley", "Values obtained during the afternoon survey", "The same collection method was used in each plot"} {
		s += fmt.Sprintf("BT /F1 9 Tf 31 %d Td (%s) Tj ET\n", 242-i*16, text)
	}
	s += contextRows([][]string{{"Area", "Estimate"}, {"West", "-1.2 +/- 0.2"}, {"East", "2.4 +/- 0.1"}, {"South", "0.8 +/- 0.3"}}, []int{32, 140}, 187, 18)
	out, err := measurementDoc(t, s).SuggestTables(t.Context(), 3)
	if err != nil || len(out.Tables) != 1 || out.Tables[0].Source.Region.Top != 256 || out.Tables[0].Source.Region.Bottom != 106 || len(out.Tables[0].Cells) != 8 {
		t.Fatalf("lost context or literals: %d %v", len(out.Tables), err)
	}
	// A rule after the same three lines starts a separate body.
	out, err = measurementDoc(t, s+"q .5 w 24 201 m 276 201 l S Q\n").SuggestTables(t.Context(), 3)
	if err != nil || len(out.Tables) != 1 || out.Tables[0].Kind != "rule-pair" || out.Tables[0].Source.Region.Top != 201 || len(out.Tables[0].Cells) != 8 {
		t.Fatalf("paragraph crossed the top rule: %d %v", len(out.Tables), err)
	}
}

func TestAssayUnsupportedLiterals(t *testing.T) {
	for _, v := range []string{"n=2", "x=3+4", "foo==12", "A=-1E mg", "2 +/- -0.1", "2 +/- 0.1 +/- 3", "1 mg +/- 1 kg", "0.5 mg*", "5 participants"} {
		if _, _, ok := reading(v); ok {
			t.Errorf("accepted %q", v)
		}
	}
}

func TestAssayRowUnitAgreement(t *testing.T) {
	for _, ruled := range []bool{false, true} {
		for _, u := range []string{"mg", "kg", "other"} {
			rows := [][]string{{"Parameter", "Value", "Unit"}, {"Mass \\(" + u + "\\)", "-1.25", "mg"}, {"Pressure", "2.1e-3", "kPa"}, {"Temperature", "23.7", "K"}}
			out, err := measurementDoc(t, assayTable(rows, ruled)).SuggestTables(t.Context(), 3)
			if err != nil || len(out.Tables) != 1 {
				t.Fatalf("lost region (%s) %v", u, err)
			}
			cells := out.Tables[0].Cells
			if u == "mg" {
				if len(cells) != 12 || cells[4].RowHeader != 4 || cells[4].UnitCell != 6 || cells[3].Text != "Mass (mg)" || cells[5].Text != "mg" {
					t.Errorf("lost matching label %d", len(cells))
				}
			} else if len(cells) != 0 {
				t.Errorf("unsafe row unit %s, %d cells", u, len(cells))
			}
		}
	}
}

func TestAssayShortBodyNeedsVisibleRule(t *testing.T) {
	rows := [][]string{{"Sample", "Mass \\(mg\\)", "Flux"}, {"Plot 12", "-0.234 mg", "3.6e-8 W"}, {"Plot 14", "12.1 mg", "+0.150 W"}}
	stream := contextRows(rows, []int{32, 112, 202}, 228, 18)
	rule := ".5 w 24 223 m 275 223 l S Q\n"
	for name, s := range map[string]string{"visible": "q " + rule, "white": "q 1 G " + rule, "covered": "q " + rule + "q 1 g 23 222 253 2 re f Q\n", "absent": ""} {
		t.Run(name, func(t *testing.T) {
			out, err := measurementDoc(t, s+stream).SuggestTables(t.Context(), 3)
			if err != nil {
				t.Fatal(err)
			}
			if name == "visible" {
				if len(out.Tables) != 1 || len(out.Tables[0].Cells) != 9 {
					t.Fatal("visible separator lost")
				}
			} else if len(out.Tables) != 0 {
				t.Fatal("used unsupported separator")
			}
		})
	}
}
