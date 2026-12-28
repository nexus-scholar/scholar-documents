//go:build windows

package documents

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
)

// PageNavigation is a page-local interpretation. Lines stay in filtered
// source order. Order contains distinct one-based positions in Lines for
// a suggested two-column passage only. Column zero means excluded.
type PageNavigation struct {
	Page                 int
	Info                 PageInfo
	Digest, EngineDigest [32]byte
	FilterRevision       string
	Lines                []NavigationLine
	Order                []int
	OrderReason          string
	Figures              []NavigationFigure
	Warnings             []string
	Issues               []PageIssue
}

// NavigationLine is a contiguous source fragment. Kind is text, section
// or caption. A caption is its anchor line only, never an inferred span.
type NavigationLine struct {
	Kind   string
	Column int
	Source Locator
}

// NavigationFigure marks an image candidate. Caption is a one-based
// line position, zero when no unique nearby caption can be suggested.
type NavigationFigure struct {
	Source  VisualLocator
	Caption int
	Reason  string
}

const navigationWarning = "Page navigation is a geometric suggestion. Check omitted lines, headings and figure links against the rendered page."

// NavigatePage suggests local navigation without altering search or source
// order. ErrPartial identifies unresolved visibility omissions. A nil error
// with an empty Order means abstention, explained by OrderReason.
func (d *Document) NavigatePage(ctx context.Context, page int) (out PageNavigation, err error) {
	if ctx == nil {
		return out, errors.New("nil context")
	}
	if err = acquireSearchLock(ctx); err != nil {
		return out, err
	}
	defer lock.Unlock()
	p, err := d.page(page)
	if err != nil {
		return out, err
	}
	defer native.closePage(p)
	defer func() {
		if err == nil || errors.Is(err, ErrPartial) {
			if e := ctx.Err(); e != nil {
				err = e
			} else if e = d.checkSource(); e != nil {
				err = e
			}
		}
		if e := ctx.Err(); e != nil {
			err = e
		}
		if err != nil && !errors.Is(err, ErrPartial) {
			out = PageNavigation{}
		}
	}()
	info, err := d.pageInfoFromPage(p, page)
	if err != nil {
		return out, err
	}
	out = PageNavigation{Page: page, Info: info, Digest: d.digest, EngineDigest: engineDigest, FilterRevision: filterRevision, Warnings: []string{visibilityWarning, navigationWarning}}
	if info.Rotation != 0 {
		out.OrderReason = "rotated page unsupported"
		return out, nil
	}
	height := int(800*info.HeightPageUnits/info.WidthPageUnits + .5)
	if height < 1 || height > 10000 {
		out.OrderReason = "page dimensions exceed default highlight limits"
		return out, nil
	}
	data, err := inspectPage(ctx, p, info.Bounds)
	if err != nil {
		return out, err
	}
	out.Issues = data.issues(page, d.digest)
	if len(out.Issues) > 0 {
		out.OrderReason = clipOmission
		return out, fmt.Errorf("%w: page %d: %s", ErrPartial, page, clipOmission)
	}
	if len(data.text) > 100000 {
		return out, fmt.Errorf("%w: navigation text limit", ErrResourceLimit)
	}
	id, err := newRunID(rand.Reader)
	if err != nil {
		return out, err
	}
	prov := LocatorProvenance{
		RequestedFirst: page, RequestedLast: page, DocumentPages: int(native.pageCount(d.handle)), RunID: id, Coverage: "complete",
		Engine: "PDFium", EngineVersion: knownEngineVersion(engineDigest), EngineDigest: engineDigest,
		Model: "none", Profile: extractionProfile, FilterRevision: filterRevision, TextLayer: "filtered",
		TextTransform:     "exact Unicode; no normalization",
		GeometryTransform: "PDFium page units; bottom-left origin; effective bounds and rotation recorded",
		Authenticity:      "unverified", Warnings: []string{visibilityWarning, navigationWarning},
	}
	if err = out.readLines(ctx, p, height, data, prov); err != nil {
		return out, err
	}
	if err = out.findFigures(ctx, p, height); err != nil {
		return out, err
	}
	if out.OrderReason == "" {
		order, split, why := out.columns()
		if len(order) > 0 {
			if err = ctx.Err(); err != nil {
				return out, err
			}
			pixels, e := bitmap(p, 800, height)
			if e != nil {
				return out, e
			}
			if out.crossingRules(pixels, 800, order) {
				why = "possible ruled table or graphic across the gutter"
				order = nil
			}
		}
		out.Order, out.OrderReason = order, why
		for i, n := range order {
			col := 1
			if i >= split {
				col = 2
			}
			out.Lines[n-1].Column = col
		}
		if len(order) > 0 && len(order) < len(out.Lines) {
			out.Warnings = append(out.Warnings, "Order covers only the indicated column lines. Review every line with Column zero separately.")
		}
	}
	return out, nil
}

// A locator must project to a nonempty in-page highlight at the default
// reopen width, including on unusually tall pages and tiny footers.
func navigationBox(p uintptr, height int, r, crop Region) bool {
	if !validVisualRegion(r, crop) {
		return false
	}
	var x, y, u, v int32
	return pageToDevice(p, 0, 0, 800, int32(height), 0, r.Left, r.Top, &x, &y) != 0 &&
		pageToDevice(p, 0, 0, 800, int32(height), 0, r.Right, r.Bottom, &u, &v) != 0 &&
		x >= 0 && x < u && u <= 800 && y >= 0 && y < v && v <= int32(height)
}
