//go:build windows

package documents

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Two identical image-only pages. A black image occupies x=[10%,40%],
// y=[20%,45%] from the bottom of an inherited, offset 300 x 400 crop.
func frameFixture(rotation int) []byte {
	page := fmt.Sprintf("<< /Type /Page /Parent 2 0 R /Rotate %d /Resources << /XObject << /Scan 5 0 R >> >> /Contents 6 0 R >>", rotation)
	return reviewPDF([]string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 /MediaBox [-50 -20 410 510] /CropBox [20 30 320 430] >>", page, page,
		"<< /Type /XObject /Subtype /Image /Width 1 /Height 1 /ColorSpace /DeviceGray /BitsPerComponent 8 /Length 1 >>\nstream\n\x00\nendstream",
		reviewStream("q 90 0 0 100 50 110 cm /Scan Do Q\n"),
	})
}

func frameInk(im image.Image) image.Rectangle {
	var box image.Rectangle
	for y := 0; y < im.Bounds().Dy(); y++ {
		for x := 0; x < im.Bounds().Dx(); x++ {
			r, _, _, _ := im.At(x, y).RGBA()
			if r < 32768 {
				box = box.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return box
}

func frameNear(a, b image.Rectangle) bool {
	return a.In(b.Inset(-1)) && b.In(a.Inset(-1)) && !a.Empty() && !b.Empty()
}

func TestPageFramePaintAndReturn(t *testing.T) {
	for _, tc := range []struct {
		rotation int
		edges    [4]float64
	}{
		{0, [4]float64{.1, .55, .4, .8}}, {90, [4]float64{.2, .1, .45, .4}},
		{180, [4]float64{.6, .2, .9, .45}}, {270, [4]float64{.55, .6, .8, .9}},
	} {
		t.Run(fmt.Sprint(tc.rotation), func(t *testing.T) {
			data := frameFixture(tc.rotation)
			d := openClipFixture(t, data)
			im, f, err := d.RenderPageAtWidth(2, 733)
			if err != nil {
				t.Fatal(err)
			}
			h := 977
			if tc.rotation%180 != 0 {
				h = 550
			}
			info := f.Info()
			if im.Bounds() != image.Rect(0, 0, 733, h) || info.Bounds != (Region{20, 30, 320, 430}) || info.Rotation != tc.rotation || info.Page != 2 || f.Digest() != sha256.Sum256(data) {
				t.Fatal(im.Bounds(), info)
			}
			x := func(k int) int { return int(math.Round(tc.edges[k] * 733)) }
			y := func(k int) int { return int(math.Round(tc.edges[k] * float64(h))) }
			expected := image.Rect(x(0), y(1), x(2), y(3))
			if ink := frameInk(im); !frameNear(ink, expected) {
				t.Fatal("paint", ink, expected)
			}
			loc, err := d.MarkPixels(f, expected)
			if err != nil {
				t.Fatal(err)
			}
			b := loc.Region
			if loc.Page != 2 || loc.Digest != f.Digest() || math.Abs(b.Left-50) > .5 || math.Abs(b.Bottom-110) > .5 || math.Abs(b.Right-140) > .5 || math.Abs(b.Top-210) > .5 {
				t.Fatal(loc)
			}
			for _, rect := range []image.Rectangle{expected, im.Bounds(), image.Rect(0, 0, 1, 1), image.Rect(732, h-1, 733, h)} {
				mark, e := d.MarkPixels(f, rect)
				if e != nil {
					t.Fatal(rect, e)
				}
				if got, e := d.Project(f, mark); e != nil || got != rect {
					t.Fatal("round trip", rect, got, e)
				}
			}
			other, err := Open(d.path)
			if err != nil {
				t.Fatal(err)
			}
			defer other.Close()
			img, next, err := other.RenderPageAtWidth(loc.Page, 1103)
			if err != nil {
				t.Fatal(err)
			}
			projected, err := other.Project(next, loc)
			if err != nil || !frameNear(projected, frameInk(img)) {
				t.Fatal("return", projected, frameInk(img), err)
			}
			marked, err := other.RenderRegionAtWidth(loc, 1103)
			if err != nil {
				t.Fatal(err)
			}
			for _, pt := range []image.Point{projected.Min, projected.Max.Sub(image.Pt(1, 1))} {
				if marked.At(pt.X, pt.Y) != (color.RGBA{255, 0, 0, 255}) {
					t.Fatal("highlight", pt)
				}
			}
		})
	}
}

func TestPageFrameRejectsStaleOrForeign(t *testing.T) {
	data := frameFixture(90)
	d := openClipFixture(t, data)
	for _, bad := range [][2]int{{0, 800}, {3, 800}, {1, 0}, {1, 2401}} {
		if _, f, e := d.RenderPageAtWidth(bad[0], bad[1]); e == nil || f != nil {
			t.Fatal(bad)
		}
	}
	_, f, err := d.RenderPageAtWidth(1, 801)
	if err != nil {
		t.Fatal(err)
	}
	rect := image.Rect(1, 3, 101, 174)
	loc, err := d.MarkPixels(f, rect)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []image.Rectangle{{}, image.Rect(-1, 1, 30, 40), image.Rect(0, 0, 802, 80), image.Rect(1, 2, 3, 602), {Min: image.Pt(6, 7), Max: image.Pt(5, 4)}} {
		if _, e := d.MarkPixels(f, bad); e == nil {
			t.Fatal("bad rectangle", bad)
		}
	}
	// A newly opened replacement can have the same page geometry and ink.
	replacement := openClipFixture(t, append(data, ' '))
	_, changed, err := replacement.RenderPageAtWidth(1, 801)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := replacement.Project(changed, loc); !errors.Is(e, ErrSourceChanged) || !got.Empty() {
		t.Fatal("projecting onto different bytes", got, e)
	}
	wrongEngine := loc
	wrongEngine.EngineDigest[0] ^= 1
	if _, e := d.Project(f, wrongEngine); e == nil || errors.Is(e, ErrSourceChanged) {
		t.Fatal("engine mismatch classified as changed bytes", e)
	}
	copyFrame := *f
	other := openClipFixture(t, data)
	_, foreign, err := other.RenderPageAtWidth(1, 801)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []*PageFrame{nil, {}, &copyFrame, foreign} {
		if _, e := d.MarkPixels(bad, rect); e == nil {
			t.Fatal("invalid frame")
		}
		if _, e := d.Project(bad, loc); e == nil {
			t.Fatal("invalid projection")
		}
	}
	for _, mutate := range []func(*VisualLocator){
		func(l *VisualLocator) { l.Digest[0] ^= 1 },
		func(l *VisualLocator) { l.EngineDigest[0] ^= 1 },
		func(l *VisualLocator) { l.Schema = "" },
		func(l *VisualLocator) { l.CropBox.Left++ },
		func(l *VisualLocator) { l.Rotation = 180 },
		func(l *VisualLocator) { l.Page = 2 },
		func(l *VisualLocator) { l.Region.Top = math.NaN() },
		func(l *VisualLocator) { l.Region.Left = -10 },
	} {
		bad := loc
		mutate(&bad)
		if _, e := d.Project(f, bad); e == nil {
			t.Fatal("mismatched locator", bad)
		}
	}
	_, next, err := d.RenderPageAtWidth(2, 801)
	if err != nil {
		t.Fatal(err)
	}
	if _, e := d.Project(next, loc); e == nil || errors.Is(e, ErrSourceChanged) {
		t.Fatal("identical second page substituted")
	}
	if _, e := d.MarkPixels(f, rect); e == nil {
		t.Fatal("stale frame")
	}
	if _, e := d.Project(f, loc); e == nil {
		t.Fatal("stale projection")
	}
	if err := os.WriteFile(d.path, append(data, ' '), 0600); err != nil {
		t.Fatal(err)
	}
	if _, e := d.MarkPixels(next, rect); !errors.Is(e, ErrSourceChanged) {
		t.Fatal("replaced file")
	}
	loc.Page = 2
	if _, e := d.Project(next, loc); !errors.Is(e, ErrSourceChanged) {
		t.Fatal("changed source")
	}
	if _, frame, e := d.RenderPageAtWidth(2, 801); !errors.Is(e, ErrSourceChanged) || frame != nil {
		t.Fatal("rendered replaced PDF")
	}
	other.Close()
	if _, e := other.MarkPixels(foreign, rect); e == nil {
		t.Fatal("closed document")
	}
}

func TestPageFrameFreshReturn(t *testing.T) {
	if dir := os.Getenv("DOC_FRAME_CHILD"); dir != "" {
		b, err := os.ReadFile(filepath.Join(dir, "mark.json"))
		if err != nil {
			t.Fatal(err)
		}
		var loc VisualLocator
		if err = json.Unmarshal(b, &loc); err != nil {
			t.Fatal(err)
		}
		d, err := Open(filepath.Join(dir, "moved.pdf"))
		if err != nil {
			t.Fatal(err)
		}
		defer d.Close()
		im, f, err := d.RenderPageAtWidth(loc.Page, 997)
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.Project(f, loc)
		if err != nil || loc.Page != 2 || !frameNear(got, frameInk(im)) {
			t.Fatal("wrong return", got, err)
		}
		return
	}
	d := openClipFixture(t, frameFixture(270))
	im, f, e := d.RenderPageAtWidth(2, 997)
	if e != nil {
		t.Fatal(e)
	}
	loc, e := d.MarkPixels(f, frameInk(im))
	if e != nil {
		t.Fatal(e)
	}
	b, e := json.Marshal(loc)
	if e != nil {
		t.Fatal(e)
	}
	d.Close()
	dir := t.TempDir()
	if e = os.WriteFile(filepath.Join(dir, "mark.json"), b, 0600); e != nil {
		t.Fatal(e)
	}
	if e = os.Rename(d.path, filepath.Join(dir, "moved.pdf")); e != nil {
		t.Fatal(e)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestPageFrameFreshReturn$")
	cmd.Env = append(os.Environ(), "DOC_FRAME_CHILD="+dir)
	if out, e := cmd.CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, out)
	}
}

func TestPageFrameResolutionAndLimits(t *testing.T) {
	d := openClipFixture(t, frameFixture(0))
	_, f, err := d.RenderPageAtWidth(1, 1200)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := d.MarkPixels(f, image.Rect(0, 0, 1, 1))
	if err != nil {
		t.Fatal(err)
	}
	_, small, err := d.RenderPageAtWidth(1, 80)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = d.Project(small, loc); err == nil {
		t.Fatal("silently enlarged a collapsed mark")
	}
	if _, err = d.MarkPixels(f, image.Rect(2, 3, 6, 8)); err == nil {
		t.Fatal("frame reused after resize")
	}
	_, retry, err := d.RenderPageAtWidth(1, 1200)
	if err != nil {
		t.Fatal(err)
	}
	if got, e := d.Project(retry, loc); e != nil || got != image.Rect(0, 0, 1, 1) {
		t.Fatal("lost mark", got, e)
	}
	tall := openClipFixture(t, reviewPDF([]string{"<< /Type /Catalog /Pages 2 0 R >>", "<< /Type /Pages /Kids [3 0 R] /Count 1 >>", "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 100 1500] >>"}))
	if im, frame, e := tall.RenderPageAtWidth(1, 800); e == nil || im != nil || frame != nil {
		t.Fatal("height cap ignored")
	}
	if _, _, e := tall.RenderPageAtWidth(1, 100); e != nil {
		t.Fatal("lower width recovery", e)
	}
}

func TestPageFrameInverseFailure(t *testing.T) {
	d := openClipFixture(t, frameFixture(0))
	original := deviceToPage
	defer func() { deviceToPage = original }()
	deviceToPage = nil
	if _, f, e := d.RenderPageAtWidth(1, 800); e == nil || f != nil {
		t.Fatal("missing transform")
	}
	if _, e := d.Render(1); e != nil {
		t.Fatal("ordinary rendering needs no inverse", e)
	}
	deviceToPage = original
	_, f, e := d.RenderPageAtWidth(1, 800)
	if e != nil {
		t.Fatal(e)
	}
	deviceToPage = func(uintptr, int32, int32, int32, int32, int32, int32, int32, *float64, *float64) int32 { return 0 }
	if _, e := d.MarkPixels(f, image.Rect(0, 0, 20, 30)); e == nil {
		t.Fatal("failed transform")
	}
	deviceToPage = func(p uintptr, a, b, w, h, r, x, y int32, u, v *float64) int32 {
		if x == 20 {
			if err := os.WriteFile(d.path, []byte("changed during mapping"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		return original(p, a, b, w, h, r, x, y, u, v)
	}
	if _, e := d.MarkPixels(f, image.Rect(0, 0, 20, 30)); e == nil {
		t.Fatal("accepted source change during mapping")
	}
}
