//go:build windows

package documents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"

	"github.com/ebitengine/purego"
)

// Top-level raster objects are candidates, not proof of a scientific
// figure. Require some visible effect at the default rendering scale.
func (out *PageNavigation) findFigures(ctx context.Context, p uintptr, h int) error {
	n := native.pageObjectCount(p)
	if n < 0 || n > 50000 {
		return fmt.Errorf("%w: page object limit", ErrResourceLimit)
	}
	var kind func(uintptr) int32
	var bounds func(uintptr, *float32, *float32, *float32, *float32) int32
	for name, fn := range map[string]any{"FPDFPageObj_GetType": &kind, "FPDFPageObj_GetBounds": &bounds} {
		if _, err := dll.FindProc(name); err != nil {
			return errors.New("image geometry unavailable")
		}
		purego.RegisterLibFunc(fn, uintptr(dll.Handle), name)
	}
	var candidates []uintptr
	var boxes []Region
	crop := out.Info.Bounds
	for i := int32(0); i < n; i++ {
		if i%128 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		obj := native.pageObject(p, i)
		if obj == 0 || kind(obj) != 3 {
			continue
		}
		var l, b, r, t float32
		if bounds(obj, &l, &b, &r, &t) == 0 {
			continue
		}
		rect := Region{float64(l), float64(b), float64(r), float64(t)}
		if !navigationBox(p, h, rect, crop) || rect.Right-rect.Left < .12*(crop.Right-crop.Left) || rect.Top-rect.Bottom < .05*(crop.Top-crop.Bottom) {
			continue
		}
		if len(candidates) == 12 {
			out.Warnings = append(out.Warnings, "Too many image candidates. Figure review withheld.")
			return nil
		}
		candidates = append(candidates, obj)
		boxes = append(boxes, rect)
	}
	if len(candidates) > 0 {
		if err := ctx.Err(); err != nil {
			return err
		}
		ref, err := bitmap(p, 800, h)
		if err != nil {
			return err
		}
		for i, obj := range candidates {
			if err := ctx.Err(); err != nil {
				return err
			}
			if native.setActive(obj, 0) == 0 {
				return errors.New("image visibility unavailable")
			}
			other, e := bitmap(p, 800, h)
			if native.setActive(obj, 1) == 0 {
				return errors.New("image restoration failed")
			}
			if e != nil {
				return e
			}
			if bytes.Equal(ref, other) {
				continue
			}
			loc := VisualLocator{
				Schema: visualLocatorSchema, Digest: out.Digest, EngineDigest: out.EngineDigest,
				Page: out.Page, CropBox: crop, Rotation: out.Info.Rotation, Region: boxes[i],
			}
			out.Figures = append(out.Figures, NavigationFigure{Source: loc})
		}
	}
	out.linkCaptions()
	return nil
}

var figureLabel = regexp.MustCompile("(?i)\\b(?:fig[.]?|figure) +[a-z]?[0-9]+")

// A label above an image can disqualify an association, but it never
// establishes one. Count competitors before deciding on direction so a
// single anchor between two figures cannot be assigned to either.
func (out *PageNavigation) linkCaptions() {
	matches := make([][]int, len(out.Figures))
	uses := make([]int, len(out.Lines))
	for i, fig := range out.Figures {
		b := fig.Source.Region
		for j, l := range out.Lines {
			if l.Kind != "caption" {
				continue
			}
			c := l.Source.Region
			gap := max(b.Bottom-c.Top, c.Bottom-b.Top)
			overlap := min(b.Right, c.Right) - max(b.Left, c.Left)
			if gap >= 0 && gap <= 36 && overlap >= .5*min(b.Right-b.Left, c.Right-c.Left) {
				matches[i] = append(matches[i], j)
				uses[j]++
			}
		}
	}
	for i, ids := range matches {
		fig := &out.Figures[i]
		switch {
		case len(ids) == 0:
			fig.Reason = "no nearby caption anchor below the image"
		case len(ids) > 1 || uses[ids[0]] != 1:
			fig.Reason = "ambiguous image or caption candidates"
		default:
			j := ids[0]
			b, c := fig.Source.Region, out.Lines[j].Source.Region
			if c.Bottom >= b.Top {
				fig.Reason = "only an above-image anchor is available"
				continue
			}
			if len(figureLabel.FindAllStringIndex(out.Lines[j].Source.Text, 2)) != 1 {
				fig.Reason = "ambiguous figure labels in a single anchor"
				continue
			}
			// Require a shared leading edge or center. Long labels extending
			// from a neighboring column can overlap a different image.
			h := c.Top - c.Bottom
			left := math.Abs(c.Left - b.Left)
			center := math.Abs(c.Left+c.Right-b.Left-b.Right) / 2
			if min(left, center) > h || b.Bottom-c.Top > 2*h {
				fig.Reason = "ambiguous caption alignment or distance"
				continue
			}
			fig.Reason = "tentative caption anchor below image"
			fig.Caption = j + 1
			for _, l := range out.Lines {
				a := l.Source.Region
				if a.Top > c.Top && a.Bottom < b.Bottom && a.Right > b.Left && a.Left < b.Right {
					fig.Caption = 0
					fig.Reason = "intervening text makes the association ambiguous"
					break
				}
			}
		}
	}
	for i, line := range out.Lines {
		if line.Kind == "caption" && uses[i] == 0 {
			out.Warnings = append(out.Warnings, "Some caption anchors have no supported image association.")
			break
		}
	}
}
