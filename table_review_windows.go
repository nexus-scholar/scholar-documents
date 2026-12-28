//go:build windows

package documents

import (
	"context"
	"errors"
	"sort"
)

// TableSuggestions concerns a single physical page. An empty result is an
// abstention, never a claim that the page contains no tables.
type TableSuggestions struct {
	Tables []TableSuggestion
	Reason string
	Issues []PageIssue
}

// TableSuggestion always carries a visual review region. Kind describes
// the localization cue ("rule-pair" or "whitespace"), not a verified grid.
type TableSuggestion struct {
	Kind   string
	Source VisualLocator
	Cells  []TableCell
	Reason string
}

// TableCell is a tentative literal, with a tight region around its ink boxes.
// Row and Column start at one. RowHeader and ColumnHeader are one-based
// positions in this table's Cells slice, or zero on header cells.
type TableCell struct {
	Row, Column             int
	RowHeader, ColumnHeader int
	// UnitCell is a one-based link from a value to a separate unit in its row, or zero.
	UnitCell int
	Text     string
	Source   VisualLocator
}

func (b bodyBounds) region(crop Region) Region {
	return Region{crop.Left + b.x, crop.Top - b.v, crop.Left + b.u, crop.Top - b.y}
}

// SuggestTables opts into experimental page-local table review. Inspect
// the original before using any suggested value or header relationship.
// No cells are offered when the structure or the paint checks are ambiguous.
func (d *Document) SuggestTables(ctx context.Context, page int) (out TableSuggestions, err error) {
	if ctx == nil {
		return out, errors.New("nil context")
	}
	if err = acquireSearchLock(ctx); err != nil {
		return out, err
	}
	defer lock.Unlock()
	if err = ctx.Err(); err != nil {
		return out, err
	}
	p, err := d.page(page)
	if err != nil {
		return out, err
	}
	defer native.closePage(p)
	defer func() {
		if err == nil || errors.Is(err, ErrPartial) {
			if e := ctx.Err(); e != nil {
				err = e
			} else if e := d.checkSource(); e != nil {
				err = e
			}
		}
		if e := ctx.Err(); e != nil {
			err = e
		}
		if err != nil && !errors.Is(err, ErrPartial) {
			out = TableSuggestions{}
		}
	}()
	crop, rot, err := pageMetadata(p)
	if err != nil {
		return out, err
	}
	if rot != 0 {
		return TableSuggestions{Reason: "rotated page unsupported"}, nil
	}
	var size pageSize
	if native.pageSize(d.handle, int32(page-1), &size) == 0 || !(size.Width > 0 && size.Height > 0) {
		return out, errors.New("page dimensions unavailable")
	}
	if h := int(1600*size.Height/size.Width + .5); h < 2 || h > 10000 {
		return TableSuggestions{Reason: "page dimensions unsupported"}, nil
	}
	rules, why := tableRules(ctx, p, crop)
	if why != "" {
		return TableSuggestions{Reason: why}, nil
	}
	data, err := inspectPage(ctx, p, crop)
	if err != nil {
		return out, err
	}
	if len(data.unresolved) > 0 {
		return TableSuggestions{Issues: data.issues(page, d.digest), Reason: "incomplete text coverage"}, ErrPartial
	}
	if len(data.text) > 50000 {
		return TableSuggestions{Reason: "text limit"}, nil
	}
	gs, err := tableGlyphs(ctx, p, crop, data)
	if err != nil {
		return out, err
	}
	if len(gs) > 25000 {
		return TableSuggestions{Reason: "glyph limit"}, nil
	}
	pairs, why := pairedBodies(ctx, rules, gs, data)
	if why != "" {
		return TableSuggestions{Reason: why}, nil
	}
	pairs, plain := tableBodies(gs, crop, data, pairs, rules)
	if len(plain)+len(pairs) > 16 {
		return TableSuggestions{Reason: "region limit"}, nil
	}
	for i, b := range append(pairs, plain...) {
		if err := ctx.Err(); err != nil {
			return TableSuggestions{}, err
		}
		b, neighbor := excludeNeighborInk(b, gs, crop, data)
		loc := VisualLocator{Schema: visualLocatorSchema, Digest: d.digest, EngineDigest: engineDigest, Page: page, CropBox: crop, Rotation: rot, Region: b.region(crop)}
		if !validVisualRegion(loc.Region, crop) {
			return TableSuggestions{Reason: "unsupported region bounds"}, nil
		}
		t := TableSuggestion{Kind: "rule-pair", Source: loc}
		if i >= len(pairs) {
			t.Kind = "whitespace"
		}

		lines := tableLines(gs, b)
		if t.Kind == "whitespace" && len(lines) == 3 {
			ok, e := shortBodySupported(ctx, p, size, loc, b, lines, rules)
			if e != nil {
				return TableSuggestions{}, e
			}
			if !ok {
				continue
			}
		}
		if neighbor || t.Kind == "whitespace" && adjacentText(gs, b) {
			t.Reason = "nearby text may change the header or row interpretation"
		} else {

			if t.Kind == "rule-pair" {
				if n := leadingContext(lines, b, data); n > 0 {
					// Only narrow the cell inspection area. Keep the context in t.Source.
					loc.Region.Top = crop.Top - (lines[n-1].bottom+lines[n].top)/2
					lines = lines[n:]
				}
			}
			t.Cells, t.Reason, err = suggestMeasurements(ctx, p, size, loc, lines, data, rules)
		}
		if err != nil {
			return TableSuggestions{}, err
		}
		out.Tables = append(out.Tables, t)
	}
	if len(out.Tables) == 0 {
		out.Reason = "no supported aligned body"
	}
	sort.SliceStable(out.Tables, func(i, j int) bool { return out.Tables[i].Source.Region.Top > out.Tables[j].Source.Region.Top })
	return out, nil
}
