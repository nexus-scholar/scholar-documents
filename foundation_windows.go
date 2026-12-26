//go:build windows

package documents

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Region uses PDF page coordinates in points, with the origin at the bottom left.
type Region struct{ Left, Bottom, Right, Top float64 }
type Locator struct {
	Digest         [32]byte
	Page           int
	Region         Region
	Text           string
	Occurrence     int
	CropBox        Region
	Rotation       int
	EngineDigest   [32]byte
	FilterRevision string
}

// SearchResult reports pages with no extracted text. An empty text layer does
// not distinguish a blank page from an image-only page.
type SearchResult struct {
	Matches     []Locator
	NoTextPages []int
	Warnings    []string
	Pages       []PageText
}

// PageText preserves raw characters separately from visibility-filtered text.
type PageText struct {
	Page         int
	Raw, Visible string
}
type Document struct {
	path   string
	data   []byte
	digest [32]byte
	handle uintptr
	closed bool
	pin    runtime.Pinner
}

var lock sync.Mutex
var dll *syscall.DLL
var procs map[string]*syscall.Proc
var pageToDevice func(uintptr, int32, int32, int32, int32, int32, float64, float64, *int32, *int32) int32
var engineDigest [32]byte

const filterRevision = "selective-render-difference-800-1600-v2"

func call(name string, args ...uintptr) uintptr { r, _, _ := procs[name].Call(args...); return r }
func initialize() error {
	if dll != nil {
		return nil
	}
	path := os.Getenv("SCHOLAR_PDFIUM_DLL")
	if path == "" {
		return errors.New("PDFium unavailable: SCHOLAR_PDFIUM_DLL is unset")
	}
	engineBytes, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("PDFium unavailable: %w", err)
	}
	d, err := syscall.LoadDLL(path)
	if err != nil {
		return fmt.Errorf("PDFium unavailable: %w", err)
	}
	names := []string{"FPDF_InitLibrary", "FPDF_LoadMemDocument64", "FPDF_GetLastError", "FPDF_CloseDocument", "FPDF_GetPageCount", "FPDF_GetPageSizeByIndexF", "FPDFPage_GetCropBox", "FPDFPage_GetMediaBox", "FPDFPage_GetRotation", "FPDF_LoadPage", "FPDF_ClosePage", "FPDFText_LoadPage", "FPDFText_ClosePage", "FPDFText_CountChars", "FPDFText_GetUnicode", "FPDFText_GetTextObject", "FPDFText_GetCharBox", "FPDFTextObj_GetTextRenderMode", "FPDFPageObj_GetClipPath", "FPDFClipPath_CountPaths", "FPDFPageObj_SetIsActive", "FPDFBitmap_CreateEx", "FPDFBitmap_Destroy", "FPDF_RenderPageBitmap", "FPDF_PageToDevice"}
	p := make(map[string]*syscall.Proc)
	for _, n := range names {
		f, e := d.FindProc(n)
		if e != nil {
			d.Release()
			return fmt.Errorf("PDFium unavailable: %w", e)
		}
		p[n] = f
	}
	dll, procs = d, p
	engineDigest = sha256.Sum256(engineBytes)
	purego.RegisterLibFunc(&pageToDevice, uintptr(d.Handle), "FPDF_PageToDevice")
	call("FPDF_InitLibrary")
	return nil
}

func Open(path string) (*Document, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if info.Size() > 256<<20 {
		return nil, errors.New("document exceeds 256 MiB limit")
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) == 0 {
		return nil, errors.New("unsupported input: PDF header missing")
	}
	header := b[:min(len(b), 1024)]
	if !bytes.Contains(header, []byte("%PDF-")) {
		return nil, errors.New("unsupported input: PDF header missing")
	}
	lock.Lock()
	defer lock.Unlock()
	if err = initialize(); err != nil {
		return nil, err
	}
	doc := &Document{path: path, data: b, digest: sha256.Sum256(b)}
	doc.pin.Pin(&b[0])
	h := call("FPDF_LoadMemDocument64", uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0)
	if h == 0 {
		doc.pin.Unpin()
		code := call("FPDF_GetLastError")
		if code == 4 {
			return nil, errors.New("password required")
		}
		return nil, fmt.Errorf("damaged PDF (PDFium error %d)", code)
	}
	doc.handle = h
	if err := doc.checkSource(); err != nil {
		call("FPDF_CloseDocument", h)
		doc.pin.Unpin()
		return nil, err
	}
	return doc, nil
}
func (d *Document) Close() error {
	lock.Lock()
	defer lock.Unlock()
	if !d.closed {
		call("FPDF_CloseDocument", d.handle)
		d.pin.Unpin()
		d.closed = true
	}
	return nil
}
func (d *Document) PageCount() int {
	lock.Lock()
	defer lock.Unlock()
	if d.closed {
		return 0
	}
	return int(call("FPDF_GetPageCount", d.handle))
}

func (d *Document) page(n int) (uintptr, error) {
	if d.closed {
		return 0, errors.New("document closed")
	}
	if err := d.checkSource(); err != nil {
		return 0, err
	}
	if n < 1 || n > int(call("FPDF_GetPageCount", d.handle)) {
		return 0, errors.New("invalid physical page")
	}
	p := call("FPDF_LoadPage", d.handle, uintptr(n-1))
	if p == 0 {
		return 0, errors.New("page load failed")
	}
	return p, nil
}

func (d *Document) checkSource() error {
	b, err := os.ReadFile(d.path)
	if err != nil {
		return fmt.Errorf("source unavailable: %w", err)
	}
	if sha256.Sum256(b) != d.digest {
		return errors.New("source changed")
	}
	return nil
}

// bitmap renders into caller-selected device dimensions.
func bitmap(p uintptr, width, height int) ([]byte, error) {
	buf := bytes.Repeat([]byte{255}, width*height*4)
	bm := call("FPDFBitmap_CreateEx", uintptr(width), uintptr(height), 4, uintptr(unsafe.Pointer(&buf[0])), uintptr(width*4))
	if bm == 0 {
		return nil, errors.New("bitmap creation failed")
	}
	call("FPDF_RenderPageBitmap", bm, p, 0, 0, uintptr(width), uintptr(height), 0, 0)
	call("FPDFBitmap_Destroy", bm)
	return buf, nil
}
func (d *Document) Render(n int) (image.Image, error) { return d.render(n, nil) }

// RenderHighlight draws the locator on the source page without repeating a search.
func (d *Document) RenderHighlight(loc Locator) (image.Image, error) {
	if loc.Digest != d.digest {
		return nil, errors.New("source changed")
	}
	if loc.EngineDigest != engineDigest || loc.FilterRevision != filterRevision {
		return nil, errors.New("locator engine or filter changed")
	}
	return d.render(loc.Page, &loc.Region)
}

func (d *Document) render(n int, region *Region) (image.Image, error) {
	lock.Lock()
	defer lock.Unlock()
	p, e := d.page(n)
	if e != nil {
		return nil, e
	}
	defer call("FPDF_ClosePage", p)
	var size struct{ Width, Height float32 }
	if call("FPDF_GetPageSizeByIndexF", d.handle, uintptr(n-1), uintptr(unsafe.Pointer(&size))) == 0 || size.Width <= 0 || size.Height <= 0 {
		return nil, errors.New("page dimensions unavailable")
	}
	w, h := 800, int(800*size.Height/size.Width+0.5)
	if h < 1 || h > 10000 {
		return nil, errors.New("page dimensions exceed limit")
	}
	buf, e := bitmap(p, w, h)
	if e != nil {
		return nil, e
	}
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < len(buf); i += 4 {
		im.Pix[i] = buf[i+2]
		im.Pix[i+1] = buf[i+1]
		im.Pix[i+2] = buf[i]
		im.Pix[i+3] = 255
	}
	if region != nil {
		var x1, y1, x2, y2 int32
		if pageToDevice(p, 0, 0, int32(w), int32(h), 0, region.Left, region.Bottom, &x1, &y1) == 0 || pageToDevice(p, 0, 0, int32(w), int32(h), 0, region.Right, region.Top, &x2, &y2) == 0 {
			return nil, errors.New("highlight transform failed")
		}
		r := image.Rect(int(x1), int(y1), int(x2), int(y2)).Canon().Intersect(im.Bounds())
		if r.Empty() {
			return nil, errors.New("highlight outside page")
		}
		red := color.RGBA{255, 0, 0, 255}
		for x := r.Min.X; x < r.Max.X; x++ {
			im.Set(x, r.Min.Y, red)
			im.Set(x, r.Max.Y-1, red)
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			im.Set(r.Min.X, y, red)
			im.Set(r.Max.X-1, y, red)
		}
	}
	if err := d.checkSource(); err != nil {
		return nil, err
	}
	return im, nil
}

type character struct {
	r      rune
	box    Region
	object uintptr
}

func pageMetadata(p uintptr) (Region, int, error) {
	var l, b, r, t float32
	if call("FPDFPage_GetCropBox", p, uintptr(unsafe.Pointer(&l)), uintptr(unsafe.Pointer(&b)), uintptr(unsafe.Pointer(&r)), uintptr(unsafe.Pointer(&t))) == 0 {
		if call("FPDFPage_GetMediaBox", p, uintptr(unsafe.Pointer(&l)), uintptr(unsafe.Pointer(&b)), uintptr(unsafe.Pointer(&r)), uintptr(unsafe.Pointer(&t))) == 0 {
			return Region{}, 0, errors.New("page bounds unavailable")
		}
	}
	rot := int(call("FPDFPage_GetRotation", p))
	if rot < 0 || rot > 3 {
		return Region{}, 0, errors.New("page rotation unavailable")
	}
	return Region{float64(l), float64(b), float64(r), float64(t)}, rot * 90, nil
}

// hiddenObjects follows the DOC-01.3 approach: compare candidate groups,
// subdivide differing groups, then verify all removals together at two scales.
func hiddenObjects(p uintptr, candidates []uintptr) (map[uintptr]bool, error) {
	hidden := map[uintptr]bool{}
	if len(candidates) == 0 {
		return hidden, nil
	}
	ref, err := bitmap(p, 800, 800)
	if err != nil {
		return nil, err
	}
	set := func(group []uintptr, on uintptr) error {
		for i, obj := range group {
			if call("FPDFPageObj_SetIsActive", obj, on) == 0 {
				if on == 0 {
					for _, prev := range group[:i] {
						call("FPDFPageObj_SetIsActive", prev, 1)
					}
				}
				return errors.New("visibility check unsupported")
			}
		}
		return nil
	}
	var probe func([]uintptr) error
	probe = func(group []uintptr) error {
		if len(group) == 0 {
			return nil
		}
		if err := set(group, 0); err != nil {
			return err
		}
		after, err := bitmap(p, 800, 800)
		restore := set(group, 1)
		if err != nil {
			return err
		}
		if restore != nil {
			return restore
		}
		if bytes.Equal(ref, after) {
			for _, obj := range group {
				hidden[obj] = true
			}
			return nil
		}
		if len(group) > 1 {
			if err = probe(group[:len(group)/2]); err != nil {
				return err
			}
			return probe(group[len(group)/2:])
		}
		return nil
	}
	if err = probe(candidates); err != nil {
		return nil, err
	}
	var group []uintptr
	for _, obj := range candidates {
		if hidden[obj] {
			group = append(group, obj)
		}
	}
	for _, size := range []int{800, 1600} {
		before, e := bitmap(p, size, size)
		if e != nil {
			return nil, e
		}
		if e = set(group, 0); e != nil {
			return nil, e
		}
		after, e := bitmap(p, size, size)
		restore := set(group, 1)
		if e != nil {
			return nil, e
		}
		if restore != nil {
			return nil, restore
		}
		if !bytes.Equal(before, after) {
			return nil, errors.New("uncertain overlapping text")
		}
	}
	return hidden, nil
}

func (d *Document) Search(query string) (SearchResult, error) {
	var result SearchResult
	result.Warnings = append(result.Warnings, "Visibility uses two raster scales; overlapping, invisible and OCR layers require source review.")
	if query == "" {
		return result, errors.New("empty query")
	}
	lock.Lock()
	defer lock.Unlock()
	if d.closed {
		return result, errors.New("document closed")
	}
	if err := d.checkSource(); err != nil {
		return result, err
	}
	var out []Locator
	for page := 1; page <= int(call("FPDF_GetPageCount", d.handle)); page++ {
		p, e := d.page(page)
		if e != nil {
			return result, e
		}
		crop, rotation, e := pageMetadata(p)
		if e != nil {
			call("FPDF_ClosePage", p)
			return result, e
		}
		t := call("FPDFText_LoadPage", p)
		if t == 0 {
			call("FPDF_ClosePage", p)
			return result, errors.New("page text unavailable")
		}
		n := int(call("FPDFText_CountChars", t))
		if n < 0 || n > 1000000 {
			call("FPDFText_ClosePage", t)
			call("FPDF_ClosePage", p)
			return result, errors.New("page text exceeds limit")
		}
		if n == 0 {
			result.NoTextPages = append(result.NoTextPages, page)
		}
		chars := make([]character, 0, n)
		objects := map[uintptr]bool{}
		for i := 0; i < n; i++ {
			c := character{r: rune(call("FPDFText_GetUnicode", t, uintptr(i))), object: call("FPDFText_GetTextObject", t, uintptr(i))}
			call("FPDFText_GetCharBox", t, uintptr(i), uintptr(unsafe.Pointer(&c.box.Left)), uintptr(unsafe.Pointer(&c.box.Right)), uintptr(unsafe.Pointer(&c.box.Bottom)), uintptr(unsafe.Pointer(&c.box.Top)))
			chars = append(chars, c)
			if c.object != 0 {
				if _, ok := objects[c.object]; !ok {
					clip := call("FPDFPageObj_GetClipPath", c.object)
					mode := call("FPDFTextObj_GetTextRenderMode", c.object)
					objects[c.object] = mode == 3 || mode == 7 || (clip != 0 && int32(call("FPDFClipPath_CountPaths", clip)) > 0)
				}
				if c.r > 32 && c.box.Right > c.box.Left && c.box.Top > c.box.Bottom && (c.box.Left >= crop.Right || c.box.Right <= crop.Left || c.box.Bottom >= crop.Top || c.box.Top <= crop.Bottom) {
					objects[c.object] = true
				}
			}
		}
		var candidates []uintptr
		seen := map[uintptr]bool{}
		for _, c := range chars {
			if c.object != 0 && objects[c.object] && !seen[c.object] {
				candidates = append(candidates, c.object)
				seen[c.object] = true
			}
		}
		if len(candidates) > 500 {
			call("FPDFText_ClosePage", t)
			call("FPDF_ClosePage", p)
			return result, errors.New("page exceeds visibility-check object limit")
		}
		hidden, e := hiddenObjects(p, candidates)
		if e != nil {
			call("FPDFText_ClosePage", t)
			call("FPDF_ClosePage", p)
			return result, e
		}
		var text []rune
		var indexes []int
		var raw strings.Builder
		for i, c := range chars {
			raw.WriteRune(c.r)
			if !hidden[c.object] {
				text = append(text, c.r)
				indexes = append(indexes, i)
			}
		}
		result.Pages = append(result.Pages, PageText{Page: page, Raw: raw.String(), Visible: string(text)})
		q := []rune(query)
		occ := 0
		for i := 0; i+len(q) <= len(text); i++ {
			if string(text[i:i+len(q)]) != query {
				continue
			}
			occ++
			var r Region
			first := true
			for _, k := range indexes[i : i+len(q)] {
				b := chars[k].box
				if b.Right <= b.Left || b.Top <= b.Bottom {
					continue
				}
				if first {
					r = b
					first = false
				} else {
					r.Left = min(r.Left, b.Left)
					r.Bottom = min(r.Bottom, b.Bottom)
					r.Right = max(r.Right, b.Right)
					r.Top = max(r.Top, b.Top)
				}
			}
			if !first {
				out = append(out, Locator{Digest: d.digest, Page: page, Region: r, Text: query, Occurrence: occ, CropBox: crop, Rotation: rotation, EngineDigest: engineDigest, FilterRevision: filterRevision})
			}
		}
		call("FPDFText_ClosePage", t)
		call("FPDF_ClosePage", p)
	}
	if err := d.checkSource(); err != nil {
		return result, err
	}
	// Establish deterministic page-coordinate order for repeated passages.
	// This is geometric ordering, not a claim about semantic reading order.
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Page != out[j].Page {
			return out[i].Page < out[j].Page
		}
		if out[i].Region.Bottom != out[j].Region.Bottom {
			return out[i].Region.Bottom > out[j].Region.Bottom
		}
		return out[i].Region.Left < out[j].Region.Left
	})
	page, occ := 0, 0
	for i := range out {
		if out[i].Page != page {
			page = out[i].Page
			occ = 0
		}
		occ++
		out[i].Occurrence = occ
	}
	result.Matches = out
	return result, nil
}
func Reopen(path string, loc Locator) (Locator, error) {
	b, e := os.ReadFile(path)
	if e != nil {
		return Locator{}, e
	}
	if sha256.Sum256(b) != loc.Digest {
		return Locator{}, errors.New("source changed")
	}
	d, e := Open(path)
	if e != nil {
		return Locator{}, e
	}
	defer d.Close()
	if d.digest != loc.Digest {
		return Locator{}, errors.New("source changed")
	}
	if loc.EngineDigest != engineDigest || loc.FilterRevision != filterRevision {
		return Locator{}, errors.New("locator engine or filter changed")
	}
	lock.Lock()
	p, metaErr := d.page(loc.Page)
	if metaErr == nil {
		var crop Region
		var rotation int
		crop, rotation, metaErr = pageMetadata(p)
		call("FPDF_ClosePage", p)
		if metaErr == nil && (crop != loc.CropBox || rotation != loc.Rotation) {
			metaErr = errors.New("locator page geometry changed")
		}
	}
	lock.Unlock()
	if metaErr != nil {
		return Locator{}, metaErr
	}
	if loc.Page < 1 || loc.Page > d.PageCount() || loc.Text == "" || loc.Occurrence < 1 || loc.Region.Right <= loc.Region.Left || loc.Region.Top <= loc.Region.Bottom {
		return Locator{}, errors.New("invalid saved locator")
	}
	if _, e = d.RenderHighlight(loc); e != nil {
		return Locator{}, e
	}
	return loc, nil
}
