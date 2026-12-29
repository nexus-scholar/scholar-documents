//go:build windows

package documents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"testing"
)

// Original vector grid and invented measurements, generated entirely here.
func regionPaper() []byte {
	var b bytes.Buffer
	b.WriteString(citationLines("Trial results", "Table 1. Measured response by treatment (mg)"))
	for i := 0; i <= 8; i++ {
		fmt.Fprintf(&b, "50 %d m 550 %d l S\n", 680-i*30, 680-i*30)
		if i == 8 {
			break
		}
		for j, heading := range []string{"Treatment", "Mean (mg)", "Range", "Samples", "Group"} {
			if i > 0 {
				heading = fmt.Sprintf("%d.%d", i*4+j, i)
			}
			fmt.Fprintf(&b, "BT /F1 12 Tf %d %d Td (%s) Tj ET\n", 56+100*j, 660-i*30, heading)
		}
	}
	for i := 50; i <= 550; i += 100 {
		fmt.Fprintf(&b, "%d 440 m %d 680 l S\n", i, i)
	}
	b.WriteString("BT /F1 10 Tf 50 421 Td (Footnote: synthetic example. Check units before comparing.) Tj ET\n")
	chart := "50 330 m 50 590 l S 50 330 m 550 330 l S 0 0.5 0.8 rg\n"
	for i, height := range []int{120, 240, 160, 180, 110} {
		chart += fmt.Sprintf("%d 330 60 %d re f\n", 80+100*i, height)
	}
	chart += "0 0 0 rg BT /F1 11 Tf 50 305 Td (Figure 1. Synthetic response by group.) Tj ET\n"
	return citationPDF(b.String(), chart)
}

func TestReviewRegions(t *testing.T) {
	d := openClipFixture(t, regionPaper())
	if path := os.Getenv("DOC_REGION_PDF"); path != "" {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.Write(regionPaper())
		if e := f.Close(); err != nil || e != nil {
			t.Fatal(err, e)
		}
	}
	got, err := d.ReviewRegions(t.Context(), 1, 2, RegionOptions{})
	if err != nil || !got.Complete || len(got.Pages) != 2 || got.Pages[0].Status != "disabled" || got.Pages[1].Canvas.Page != 2 {
		t.Fatal(got, err)
	}
	got, err = d.ReviewRegions(t.Context(), 1, 2, RegionOptions{Model: "missing"})
	if !errors.Is(err, ErrPartial) || got.Complete || len(got.Pages) != 2 || got.Pages[1].Status != "unavailable" || got.Pages[0].Canvas.Digest != d.digest {
		t.Fatal(got, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got, err = d.ReviewRegions(ctx, 1, 1, RegionOptions{}); !errors.Is(err, context.Canceled) || len(got.Pages) != 0 {
		t.Fatal(got, err)
	}
}

func sixRegionPages() []byte {
	return numberedRegionPages(6)
}

func numberedRegionPages(n int) []byte {
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	kids := ""
	for i := 1; i <= n; i++ {
		kids += fmt.Sprintf("%d 0 R ", i+2)
		objects = append(objects, fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 %d 800] /Resources << >> >>", 600+i))
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids, n)
	return reviewPDF(objects)
}

func TestRegionCoverageAndRecovery(t *testing.T) {
	d := openClipFixture(t, sixRegionPages())
	original := native.loadPage
	defer func() { native.loadPage = original }()
	native.loadPage = func(h uintptr, i int32) uintptr {
		if i == 3 {
			return 0
		}
		return original(h, i)
	}
	got, err := d.ReviewRegions(t.Context(), 1, 6, RegionOptions{})
	if !errors.Is(err, ErrPartial) || got.Complete || len(got.Pages) != 6 || got.Pages[3].Status != "render-error" || got.Pages[3].Canvas != nil {
		t.Fatal(got, err)
	}
	data, err := json.Marshal(got)
	var restored RegionReport
	if err != nil || json.Unmarshal(data, &restored) != nil || len(restored.Pages) != 6 {
		t.Fatal("lost partial coverage", err)
	}
	for i, row := range restored.Pages {
		if row.Page != i+1 || i != 3 && (row.Canvas.Page != i+1 || row.Canvas.CropBox.Right != float64(601+i)) {
			t.Fatal(i, row)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	native.loadPage = func(h uintptr, i int32) uintptr {
		if i == 2 {
			cancel()
		}
		return original(h, i)
	}
	if got, err = d.ReviewRegions(ctx, 1, 6, RegionOptions{}); !errors.Is(err, context.Canceled) || len(got.Pages) != 0 {
		t.Fatal(got, err)
	}
	native.loadPage = func(h uintptr, i int32) uintptr {
		if i == 5 {
			if e := os.WriteFile(d.path, regionPaper(), 0600); e != nil {
				t.Fatal(e)
			}
		}
		return original(h, i)
	}
	if got, err = d.ReviewRegions(t.Context(), 1, 6, RegionOptions{}); !errors.Is(err, ErrSourceChanged) || len(got.Pages) != 0 {
		t.Fatal(got, err)
	}
}

func TestRegionInputs(t *testing.T) {
	im := image.NewRGBA(image.Rect(0, 0, 1, 2))
	for y := range 2 {
		im.SetRGBA(0, y, color.RGBA{255, 0, 127, 255})
	}
	rgb, scale := ppInputs(im)
	const plane = 480 * 480
	if len(rgb) != 3*plane || scale[0] != 240 || scale[1] != 480 || math.Abs(float64(rgb[0])-2.249) > .001 || math.Abs(float64(rgb[plane])+2.036) > .001 || math.Abs(float64(rgb[2*plane])-.409) > .001 {
		t.Fatal("unexpected RGB or scale", scale, rgb[0], rgb[plane], rgb[2*plane])
	}
}

func TestRegionLabelsAndRotation(t *testing.T) {
	d := openClipFixture(t, fixturePDF())
	got, err := d.ReviewRegions(t.Context(), 3, 3, RegionOptions{})
	if err != nil {
		t.Fatal(err)
	}
	_, frame, err := d.RenderPageAtWidth(3, 800)
	if err != nil {
		t.Fatal(err)
	}
	decode := func(rows ...[6]float32) ([]RegionProposal, error) {
		lock.Lock()
		defer lock.Unlock()
		p, e := d.framePage(frame)
		if e != nil {
			return nil, e
		}
		defer native.closePage(p)
		return frame.proposals(p, *got.Pages[0].Canvas, rows)
	}
	items, err := decode([6]float32{8, .5, -1, 80.9, 280.1, 900}, [6]float32{18, .8, 10, 20, 100, 200}, [6]float32{1, .49, 10, 20, 30, 40}, [6]float32{7, .99, 20, 20, 50, 50})
	if err != nil || len(items) != 2 || items[0].Kind != "table" || items[1].Kind != "figure" || items[0].Pixels != image.Rect(0, 80, 281, 800) {
		t.Fatal(items, err)
	}
	for _, bad := range [][6]float32{{1, 1, 40, 20, 30, 50}, {8, 1, 800, 0, 801, 10}, {8, 1.1, 1, 2, 3, 4}, {1, float32(math.NaN()), 1, 1, 2, 2}} {
		if items, e := decode([6]float32{8, .8, 1, 1, 2, 2}, bad); e == nil || len(items) != 0 {
			t.Fatal("accepted invalid output", bad)
		}
	}
	d.Close()
	reopened, err := Open(d.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	_, zoom, err := reopened.RenderPageAtWidth(3, 1600)
	if err != nil {
		t.Fatal(err)
	}
	box, err := reopened.Project(zoom, items[0].Source)
	if err != nil || box != image.Rect(0, 160, 562, 1600) {
		t.Fatal(box, err)
	}
}

func TestONNXRegions(t *testing.T) {
	opts := RegionOptions{Model: os.Getenv("DOC_TEST_MODEL"), Runtime: os.Getenv("DOC_TEST_ORT")}
	if opts.Model == "" && opts.Runtime == "" {
		t.Skip("set DOC_TEST_MODEL and DOC_TEST_ORT to pinned resources")
	}
	d := openClipFixture(t, regionPaper())
	got, err := d.ReviewRegions(t.Context(), 1, 2, opts)
	if err != nil || !got.Complete || len(got.Pages) != 2 || len(got.Pages[0].Proposals) == 0 || len(got.Pages[1].Proposals) == 0 {
		t.Fatal(got, err)
	}
	// This grid can be mislabelled as a figure. Only test localization
	// and source identity. Classification requires visual review.
	p := got.Pages[0].Proposals[0]
	for _, item := range got.Pages[0].Proposals {
		t.Log(item.Kind, item.Confidence, item.Pixels)
	}
	if (p.Kind != "figure" && p.Kind != "table") || p.Confidence < .5 || !image.Pt(400, 320).In(p.Pixels) || p.Source.Digest != d.digest || p.Source.Page != 1 {
		t.Fatal(p)
	}
	chart := got.Pages[1].Proposals[0]
	t.Log(chart.Kind, chart.Confidence, chart.Pixels)
	if chart.Kind != "figure" || chart.Source.Page != 2 || !image.Pt(400, 500).In(chart.Pixels) {
		t.Fatal(chart)
	}
	// Reuse the process, but never a previous session or its page results.
	if bad, e := d.ReviewRegions(t.Context(), 1, 1, RegionOptions{Runtime: opts.Runtime}); !errors.Is(e, ErrPartial) || len(bad.Pages[0].Proposals) != 0 {
		t.Fatal(bad, e)
	}
	six := openClipFixture(t, sixRegionPages())
	again, e := six.ReviewRegions(t.Context(), 1, 6, opts)
	if e != nil || !again.Complete || len(again.Pages) != 6 || again.RunID == got.RunID || again.Profile == nil || *again.Profile != *ppProfile() {
		t.Fatal(again, e)
	}
	for i, page := range again.Pages {
		if page.Status != "proposed" || page.Page != i+1 || page.Canvas.Page != i+1 || page.Canvas.CropBox.Right != float64(601+i) || len(page.Proposals) != 0 {
			t.Fatal(page)
		}
	}
}
