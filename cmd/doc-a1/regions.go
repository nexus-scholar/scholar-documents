//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"

	documents "github.com/nexus-scholar/scholar-documents"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
	"golang.org/x/sys/windows"
)

func regionsCommand(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("regions", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	hit := flags.String("hit", "", "saved native passage")
	var page int
	flags.Func("page", "one-based decimal physical page", func(value string) error {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 {
			return errors.New("expected a positive decimal page")
		}
		page = n
		return nil
	})
	var opts documents.RegionOptions
	flags.StringVar(&opts.Runtime, "runtime", "", "absolute ONNX Runtime DLL path")
	flags.StringVar(&opts.Model, "model", "", "absolute PP-DocLayout-S path")
	if err := flags.Parse(args); err != nil {
		return err
	}
	var assisted bool
	flags.Visit(func(f *flag.Flag) {
		if f.Name == "runtime" || f.Name == "model" {
			assisted = true
		}
	})
	if assisted && (opts.Runtime == "" || opts.Model == "") {
		return errors.New("provide both -runtime and -model or omit both for manual review")
	}
	if flags.NArg() != 2 || (page == 0) == (*hit == "") {
		return errors.New("usage: doc-a1 regions (-hit locator.json | -page N) [-runtime DLL -model ONNX] <pdf> <new-folder>")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	doc, err := documents.Open(flags.Arg(0))
	if err != nil {
		return err
	}
	defer doc.Close()
	var highlight image.Image
	if *hit != "" {
		b, err := readLocator(*hit)
		if err != nil {
			return err
		}
		var loc documents.Locator
		if err = json.Unmarshal(b, &loc); err != nil {
			return err
		}
		if highlight, err = doc.RenderHighlight(loc); err != nil {
			return err
		}
		page = loc.Page
	}
	report, err := doc.ReviewRegions(ctx, page, page, opts)
	if err != nil {
		if len(report.Pages) == 1 {
			return fmt.Errorf("%w: page %d %s (%s). For manual review omit -runtime and -model", err, page, report.Pages[0].Status, report.Pages[0].Reason)
		}
		return err
	}
	row := report.Pages[0]
	im, frame, err := doc.RenderPageAtWidth(row.Page, row.Size.X)
	if err != nil {
		return err
	}
	checkSource := func() error {
		_, err := doc.Project(frame, *row.Canvas)
		return err
	}
	if err = publishReview(ctx, flags.Arg(1), report, im, highlight, checkSource); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(report)
}

// Publish the whole review in one non-replacing directory move. Only the
// private staging directory belongs to this invocation.
func publishReview(ctx context.Context, dest string, report documents.RegionReport, im, highlight image.Image, checkSource func() error) error {
	dest = filepath.Clean(dest)
	tmp, err := os.MkdirTemp(filepath.Dir(dest), ".region-review-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(tmp, "review.json"), data, 0600); err != nil {
		return err
	}
	writePNG := func(name string, src image.Image) error {
		var buf bytes.Buffer
		if err := png.Encode(&buf, src); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(tmp, name), buf.Bytes(), 0600)
	}
	if err = writePNG("page.png", im); err != nil {
		return err
	}
	if highlight != nil {
		if err = writePNG("hit.png", highlight); err != nil {
			return err
		}
	}
	if report.Profile != nil {
		if err = writePNG("proposals.png", overlay(im, report.Pages[0].Proposals)); err != nil {
			return err
		}
	}
	from, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(dest)
	if err != nil {
		return err
	}
	if err = checkSource(); err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return windows.MoveFile(from, to)
}

func overlay(im image.Image, items []documents.RegionProposal) image.Image {
	dst := image.NewRGBA(im.Bounds())
	draw.Draw(dst, dst.Bounds(), im, image.Point{}, draw.Src)
	for i, p := range items {
		ink := image.NewUniform(color.RGBA{6, 79, 143, 255})
		if p.Kind == "figure" {
			ink = image.NewUniform(color.RGBA{131, 49, 122, 255})
		}
		b := p.Pixels
		for _, r := range []image.Rectangle{
			image.Rect(b.Min.X, b.Min.Y, b.Max.X, b.Min.Y+2), image.Rect(b.Min.X, b.Max.Y-2, b.Max.X, b.Max.Y),
			image.Rect(b.Min.X, b.Min.Y, b.Min.X+2, b.Max.Y), image.Rect(b.Max.X-2, b.Min.Y, b.Max.X, b.Max.Y),
		} {
			draw.Draw(dst, r, ink, image.Point{}, draw.Src)
		}
		text := fmt.Sprintf("%d  %s proposal  %.2f", i+1, p.Kind, p.Confidence)
		w := font.MeasureString(basicfont.Face7x13, text).Ceil() + 10
		x, y := min(b.Min.X, dst.Bounds().Dx()-w), max(0, b.Min.Y-18)
		draw.Draw(dst, image.Rect(x, y, x+w, y+18), ink, image.Point{}, draw.Src)
		label := font.Drawer{Dst: dst, Src: image.White, Face: basicfont.Face7x13, Dot: fixed.P(x+5, y+13)}
		label.DrawString(text)
	}
	return dst
}

func saveRegion(args []string) error {
	if len(args) != 4 {
		return errors.New("usage: doc-a1 save-region <pdf> <review.json> <proposal-index|x0,y0,x1,y1> <new.json>")
	}
	data, err := readLocator(args[1])
	if err != nil {
		return err
	}
	var report documents.RegionReport
	if err = json.Unmarshal(data, &report); err != nil {
		return err
	}
	if !report.Complete || len(report.Pages) != 1 || report.First != report.Last {
		return errors.New("expected a complete single-page review")
	}
	page := report.Pages[0]
	if page.Canvas == nil || page.Page != report.First || page.Canvas.Page != page.Page || page.Canvas.Digest != report.Digest ||
		page.Canvas.EngineDigest != report.EngineDigest || page.Canvas.Region != page.Canvas.CropBox ||
		page.Size.X != 800 || !(page.Status == "proposed" && report.Profile != nil || page.Status == "disabled" && report.Profile == nil && len(page.Proposals) == 0) {
		return errors.New("inconsistent review page")
	}
	doc, err := documents.Open(args[0])
	if err != nil {
		return err
	}
	defer doc.Close()
	im, frame, err := doc.RenderPageAtWidth(page.Page, page.Size.X)
	if err != nil {
		return err
	}
	bounds, err := doc.Project(frame, *page.Canvas)
	if err != nil {
		return err
	}
	if bounds != im.Bounds() || page.Size != bounds.Size() {
		return errors.New("review geometry changed")
	}
	var loc documents.VisualLocator
	if strings.Contains(args[2], ",") {
		parts := strings.Split(args[2], ",")
		if len(parts) != 4 {
			return errors.New("expected x0,y0,x1,y1")
		}
		var coords [4]int
		for i, v := range parts {
			coords[i], err = strconv.Atoi(v)
			if err != nil {
				return err
			}
		}
		loc, err = doc.MarkPixels(frame, image.Rectangle{Min: image.Pt(coords[0], coords[1]), Max: image.Pt(coords[2], coords[3])})
		if err != nil {
			return err
		}
	} else {
		idx, err := strconv.Atoi(args[2])
		if err != nil || idx < 1 || idx > len(page.Proposals) {
			return errors.New("proposal unavailable")
		}
		item := page.Proposals[idx-1]
		pixels, err := doc.Project(frame, item.Source)
		if err != nil {
			return err
		}
		if pixels != item.Pixels {
			return errors.New("proposal geometry changed")
		}
		loc = item.Source
	}
	out, err := json.MarshalIndent(loc, "", "  ")
	if err != nil {
		return err
	}
	return writeNew(args[3], out)
}
