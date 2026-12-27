//go:build windows

package documents

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Region uses PDF page coordinates in points, with the origin at the bottom left.
type Region struct{ Left, Bottom, Right, Top float64 }
type Locator struct {
	Digest            [32]byte
	Page              int
	Region            Region
	Text              string
	HistoricalOrdinal int    // Unverified display metadata; CharacterIndices identify the selection.
	CropBox           Region // Effective visible bounds, intersecting inherited media and crop boxes.
	Rotation          int
	EngineDigest      [32]byte
	FilterRevision    string
	Visibility        string
	CharacterIndices  []int
	ContextBefore     string
	ContextAfter      string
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
var pageToDevice func(uintptr, int32, int32, int32, int32, int32, float64, float64, *int32, *int32) int32
var engineDigest [32]byte

// searchInvocations tracks passage-search entry for the direct-reopen invariant.
var searchInvocations atomic.Uint64

type pageSize struct{ Width, Height float32 }
type pageBounds struct{ Left, Top, Right, Bottom float32 }

var native struct {
	init            func()
	loadDocument    func(unsafe.Pointer, uintptr, *byte) uintptr
	lastError       func() uint32
	closeDocument   func(uintptr)
	pageCount       func(uintptr) int32
	pageSize        func(uintptr, int32, *pageSize) int32
	bounds          func(uintptr, *pageBounds) int32
	rotation        func(uintptr) int32
	loadPage        func(uintptr, int32) uintptr
	closePage       func(uintptr)
	loadText        func(uintptr) uintptr
	closeText       func(uintptr)
	countChars      func(uintptr) int32
	getUnicode      func(uintptr, int32) uint32
	textObject      func(uintptr, int32) uintptr
	charBox         func(uintptr, int32, *float64, *float64, *float64, *float64) int32
	renderMode      func(uintptr) int32
	clipPath        func(uintptr) uintptr
	clipPaths       func(uintptr) int32
	clipSegments    func(uintptr, int32) int32
	clipSegment     func(uintptr, int32, int32) uintptr
	segmentType     func(uintptr) int32
	segmentClosed   func(uintptr) int32
	segmentPoint    func(uintptr, *float32, *float32) int32
	pageObjectCount func(uintptr) int32
	pageObject      func(uintptr, int32) uintptr
	setActive       func(uintptr, int32) int32
	createBitmap    func(int32, int32, int32, unsafe.Pointer, int32) uintptr
	destroyBitmap   func(uintptr)
	renderBitmap    func(uintptr, uintptr, int32, int32, int32, int32, int32, int32)
}

const filterRevision = "selective-render-difference-rect-clip-v6"
const hiddenBoundary = '\uFFFC'
const maxDocumentBytes = 256 << 20

func readBounded(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxDocumentBytes {
		return nil, errors.New("document exceeds 256 MiB limit")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxDocumentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxDocumentBytes {
		return nil, errors.New("document exceeds 256 MiB limit")
	}
	return b, nil
}
func hashSource(path string) ([32]byte, error) {
	var digest [32]byte
	f, err := os.Open(path)
	if err != nil {
		return digest, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return digest, err
	}
	if info.Size() > maxDocumentBytes {
		return digest, errors.New("document exceeds 256 MiB limit")
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxDocumentBytes+1))
	if err != nil {
		return digest, err
	}
	if n > maxDocumentBytes {
		return digest, errors.New("document exceeds 256 MiB limit")
	}
	copy(digest[:], h.Sum(nil))
	return digest, nil
}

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
	names := []string{"FPDF_InitLibrary", "FPDF_LoadMemDocument64", "FPDF_GetLastError", "FPDF_CloseDocument", "FPDF_GetPageCount", "FPDF_GetPageSizeByIndexF", "FPDF_GetPageBoundingBox", "FPDFPage_GetRotation", "FPDF_LoadPage", "FPDF_ClosePage", "FPDFText_LoadPage", "FPDFText_ClosePage", "FPDFText_CountChars", "FPDFText_GetUnicode", "FPDFText_GetTextObject", "FPDFText_GetCharBox", "FPDFTextObj_GetTextRenderMode", "FPDFPageObj_GetClipPath", "FPDFClipPath_CountPaths", "FPDFClipPath_CountPathSegments", "FPDFClipPath_GetPathSegment", "FPDFPathSegment_GetType", "FPDFPathSegment_GetClose", "FPDFPathSegment_GetPoint", "FPDFPage_CountObjects", "FPDFPage_GetObject", "FPDFPageObj_SetIsActive", "FPDFBitmap_CreateEx", "FPDFBitmap_Destroy", "FPDF_RenderPageBitmap", "FPDF_PageToDevice"}
	for _, n := range names {
		_, e := d.FindProc(n)
		if e != nil {
			d.Release()
			return fmt.Errorf("PDFium unavailable: %w", e)
		}
	}
	dll = d
	engineDigest = sha256.Sum256(engineBytes)
	purego.RegisterLibFunc(&pageToDevice, uintptr(d.Handle), "FPDF_PageToDevice")
	bindings := map[string]any{"FPDF_InitLibrary": &native.init, "FPDF_LoadMemDocument64": &native.loadDocument, "FPDF_GetLastError": &native.lastError, "FPDF_CloseDocument": &native.closeDocument, "FPDF_GetPageCount": &native.pageCount, "FPDF_GetPageSizeByIndexF": &native.pageSize, "FPDF_GetPageBoundingBox": &native.bounds, "FPDFPage_GetRotation": &native.rotation, "FPDF_LoadPage": &native.loadPage, "FPDF_ClosePage": &native.closePage, "FPDFText_LoadPage": &native.loadText, "FPDFText_ClosePage": &native.closeText, "FPDFText_CountChars": &native.countChars, "FPDFText_GetUnicode": &native.getUnicode, "FPDFText_GetTextObject": &native.textObject, "FPDFText_GetCharBox": &native.charBox, "FPDFTextObj_GetTextRenderMode": &native.renderMode, "FPDFPageObj_GetClipPath": &native.clipPath, "FPDFClipPath_CountPaths": &native.clipPaths, "FPDFClipPath_CountPathSegments": &native.clipSegments, "FPDFClipPath_GetPathSegment": &native.clipSegment, "FPDFPathSegment_GetType": &native.segmentType, "FPDFPathSegment_GetClose": &native.segmentClosed, "FPDFPathSegment_GetPoint": &native.segmentPoint, "FPDFPage_CountObjects": &native.pageObjectCount, "FPDFPage_GetObject": &native.pageObject, "FPDFPageObj_SetIsActive": &native.setActive, "FPDFBitmap_CreateEx": &native.createBitmap, "FPDFBitmap_Destroy": &native.destroyBitmap, "FPDF_RenderPageBitmap": &native.renderBitmap}
	for name, fn := range bindings {
		purego.RegisterLibFunc(fn, uintptr(d.Handle), name)
	}
	native.init()
	return nil
}

func Open(path string) (*Document, error) {
	b, err := readBounded(path)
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
	h := native.loadDocument(unsafe.Pointer(&b[0]), uintptr(len(b)), nil)
	if h == 0 {
		doc.pin.Unpin()
		code := native.lastError()
		if code == 4 {
			return nil, errors.New("password required")
		}
		return nil, fmt.Errorf("damaged PDF (PDFium error %d)", code)
	}
	doc.handle = h
	if err := doc.checkSource(); err != nil {
		native.closeDocument(h)
		doc.pin.Unpin()
		return nil, err
	}
	return doc, nil
}
func (d *Document) Close() error {
	lock.Lock()
	defer lock.Unlock()
	if !d.closed {
		native.closeDocument(d.handle)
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
	return int(native.pageCount(d.handle))
}

func (d *Document) page(n int) (uintptr, error) {
	if d.closed {
		return 0, errors.New("document closed")
	}
	if err := d.checkSource(); err != nil {
		return 0, err
	}
	if n < 1 || n > int(native.pageCount(d.handle)) {
		return 0, errors.New("invalid physical page")
	}
	p := native.loadPage(d.handle, int32(n-1))
	if p == 0 {
		return 0, errors.New("page load failed")
	}
	return p, nil
}

func (d *Document) checkSource() error {
	digest, err := hashSource(d.path)
	if err != nil {
		return fmt.Errorf("source unavailable: %w", err)
	}
	if digest != d.digest {
		return errors.New("source changed")
	}
	return nil
}

// bitmap renders into caller-selected device dimensions.
func bitmap(p uintptr, width, height int) ([]byte, error) {
	buf := bytes.Repeat([]byte{255}, width*height*4)
	var pin runtime.Pinner
	pin.Pin(&buf[0])
	defer pin.Unpin()
	bm := native.createBitmap(int32(width), int32(height), 4, unsafe.Pointer(&buf[0]), int32(width*4))
	if bm == 0 {
		return nil, errors.New("bitmap creation failed")
	}
	native.renderBitmap(bm, p, 0, 0, int32(width), int32(height), 0, 0)
	native.destroyBitmap(bm)
	runtime.KeepAlive(buf)
	return buf, nil
}
func (d *Document) Render(n int) (image.Image, error) { return d.render(n, nil, 800) }

// RenderHighlight verifies the locator against the source before drawing it.
func (d *Document) RenderHighlight(loc Locator) (image.Image, error) {
	return d.RenderHighlightAtWidth(loc, 800)
}

// RenderHighlightAtWidth renders the same verified source region at a chosen width.
func (d *Document) RenderHighlightAtWidth(loc Locator, width int) (image.Image, error) {
	if loc.Digest != d.digest {
		return nil, errors.New("source changed")
	}
	if loc.EngineDigest != engineDigest || loc.FilterRevision != filterRevision {
		return nil, errors.New("locator engine or filter changed")
	}
	if err := d.validateLocator(loc); err != nil {
		return nil, err
	}
	return d.render(loc.Page, &loc.Region, width)
}

func (d *Document) render(n int, region *Region, width int) (image.Image, error) {
	lock.Lock()
	defer lock.Unlock()
	p, e := d.page(n)
	if e != nil {
		return nil, e
	}
	defer native.closePage(p)
	var size pageSize
	if native.pageSize(d.handle, int32(n-1), &size) == 0 || size.Width <= 0 || size.Height <= 0 {
		return nil, errors.New("page dimensions unavailable")
	}
	if width < 1 || width > 2400 {
		return nil, errors.New("render width exceeds limit")
	}
	w, h := width, int(float32(width)*size.Height/size.Width+0.5)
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
	r         rune
	box       Region
	object    uintptr
	uncertain bool
}

func pageMetadata(p uintptr) (Region, int, error) {
	var box pageBounds
	if native.bounds(p, &box) == 0 {
		return Region{}, 0, errors.New("page bounds unavailable")
	}
	rot := int(native.rotation(p))
	if rot < 0 || rot > 3 {
		return Region{}, 0, errors.New("page rotation unavailable")
	}
	return Region{float64(box.Left), float64(box.Bottom), float64(box.Right), float64(box.Top)}, rot * 90, nil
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
			if native.setActive(obj, int32(on)) == 0 {
				if on == 0 {
					for _, prev := range group[:i] {
						native.setActive(prev, 1)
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

type inspectedPage struct {
	chars   []character
	objects map[uintptr]bool
	text    []rune
	indexes []int
	raw     string
	omitted int
}

// rectangularClip accepts only a single, closed axis-aligned rectangle. Any
// malformed, curved, compound or unavailable path stays unresolved. PDFium's
// path points for top-level page objects use page coordinates in the tested
// native build; nested form objects are deliberately excluded by the caller.
func rectangularClip(obj uintptr) (Region, bool) {
	clip := native.clipPath(obj)
	if clip == 0 || native.clipPaths(clip) != 1 || native.clipSegments(clip, 0) != 5 {
		return Region{}, false
	}
	type point struct{ x, y float64 }
	var points [5]point
	for i := 0; i < 5; i++ {
		seg := native.clipSegment(clip, 0, int32(i))
		if seg == 0 {
			return Region{}, false
		}
		kind := native.segmentType(seg)
		if (i == 0 && kind != 2) || (i > 0 && kind != 0) || (i < 4 && native.segmentClosed(seg) != 0) || (i == 4 && native.segmentClosed(seg) == 0) {
			return Region{}, false
		}
		var x, y float32
		if native.segmentPoint(seg, &x, &y) == 0 || math.IsNaN(float64(x)) || math.IsNaN(float64(y)) || math.IsInf(float64(x), 0) || math.IsInf(float64(y), 0) {
			return Region{}, false
		}
		points[i] = point{float64(x), float64(y)}
	}
	if points[0] != points[4] {
		return Region{}, false
	}
	r := Region{points[0].x, points[0].y, points[0].x, points[0].y}
	for i := 0; i < 4; i++ {
		a, b := points[i], points[i+1]
		if (a.x == b.x) == (a.y == b.y) {
			return Region{}, false
		}
		r.Left = min(r.Left, a.x)
		r.Right = max(r.Right, a.x)
		r.Bottom = min(r.Bottom, a.y)
		r.Top = max(r.Top, a.y)
	}
	if r.Right <= r.Left || r.Top <= r.Bottom {
		return Region{}, false
	}
	for i := 0; i < 4; i++ {
		p := points[i]
		if (p.x != r.Left && p.x != r.Right) || (p.y != r.Bottom && p.y != r.Top) {
			return Region{}, false
		}
	}
	return r, true
}

// inspectPage rechecks the current text layer and object visibility. It never
// searches for a passage; callers can address its filtered characters by index.
func inspectPage(p uintptr, crop Region) (inspectedPage, error) {
	var out inspectedPage
	t := native.loadText(p)
	if t == 0 {
		return out, errors.New("page text unavailable")
	}
	defer native.closeText(t)
	n := int(native.countChars(t))
	if n < 0 || n > 1000000 {
		return out, errors.New("page text exceeds limit")
	}
	out.chars = make([]character, 0, n)
	out.objects = map[uintptr]bool{}
	topLevel := map[uintptr]bool{}
	objectCount := native.pageObjectCount(p)
	if objectCount >= 0 && objectCount <= 1000000 {
		for i := int32(0); i < objectCount; i++ {
			obj := native.pageObject(p, i)
			if obj != 0 {
				topLevel[obj] = true
			}
		}
	}
	clips := map[uintptr]Region{}
	for i := 0; i < n; i++ {
		c := character{r: rune(native.getUnicode(t, int32(i))), object: native.textObject(t, int32(i))}
		c.uncertain = c.r > 32 && (c.object == 0 || !topLevel[c.object])
		boxOK := native.charBox(t, int32(i), &c.box.Left, &c.box.Right, &c.box.Bottom, &c.box.Top)
		if boxOK == 0 && c.object != 0 && c.r > 32 {
			return out, errors.New("character geometry unavailable")
		}
		out.chars = append(out.chars, c)
		if c.object != 0 {
			if _, ok := out.objects[c.object]; !ok {
				clip := native.clipPath(c.object)
				mode := native.renderMode(c.object)
				out.objects[c.object] = mode == 3 || mode == 7 || (clip != 0 && native.clipPaths(clip) > 0)
				if topLevel[c.object] {
					if rect, ok := rectangularClip(c.object); ok {
						clips[c.object] = rect
					}
				}
			}
			if c.r > 32 && c.box.Right > c.box.Left && c.box.Top > c.box.Bottom && (c.box.Left >= crop.Right || c.box.Right <= crop.Left || c.box.Bottom >= crop.Top || c.box.Top <= crop.Bottom) {
				out.objects[c.object] = true
			}
		}
	}
	var candidates []uintptr
	seen := map[uintptr]bool{}
	for _, c := range out.chars {
		if c.object != 0 && out.objects[c.object] && !seen[c.object] {
			candidates = append(candidates, c.object)
			seen[c.object] = true
		}
	}
	if len(candidates) > 500 {
		return out, errors.New("page exceeds visibility-check object limit")
	}
	hidden, err := hiddenObjects(p, candidates)
	if err != nil {
		return out, err
	}
	var raw strings.Builder
	boundary := false
	for i, c := range out.chars {
		raw.WriteRune(c.r)
		outside := false
		if clip, ok := clips[c.object]; ok && c.r > 32 && c.box.Right > c.box.Left && c.box.Top > c.box.Bottom {
			const margin = 0.5
			outside = c.box.Right < clip.Left-margin || c.box.Left > clip.Right+margin || c.box.Top < clip.Bottom-margin || c.box.Bottom > clip.Top+margin
		}
		if hidden[c.object] || outside {
			out.omitted++
			if !boundary {
				out.text = append(out.text, hiddenBoundary)
				out.indexes = append(out.indexes, i)
				boundary = true
			}
			continue
		}
		boundary = false
		out.text = append(out.text, c.r)
		out.indexes = append(out.indexes, i)
	}
	out.raw = raw.String()
	return out, nil
}

func selectionGeometry(page inspectedPage, indexes []int) (Region, string, error) {
	var r Region
	first := true
	visibility := "not-verified"
	for _, k := range indexes {
		if k < 0 || k >= len(page.chars) {
			return Region{}, "", errors.New("invalid character index")
		}
		c := page.chars[k]
		if c.uncertain || page.objects[c.object] {
			visibility = "uncertain"
		}
		b := c.box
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
	if first {
		return Region{}, "", errors.New("selection geometry unavailable")
	}
	return r, visibility, nil
}

func (d *Document) Search(query string) (SearchResult, error) { return d.search(query, 0) }

// search limits validation to a single physical page when pageOnly is nonzero.
func (d *Document) search(query string, pageOnly int) (SearchResult, error) {
	searchInvocations.Add(1)
	var result SearchResult
	result.Warnings = append(result.Warnings, "Visibility uses two raster scales; overlapping, invisible and OCR layers require source review.")
	if query == "" {
		return result, errors.New("empty query")
	}
	if strings.ContainsRune(query, hiddenBoundary) {
		return result, errors.New("query contains reserved hidden-content boundary")
	}
	if len([]rune(query)) > 10000 {
		return result, errors.New("query exceeds character limit")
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
	first, last := 1, int(native.pageCount(d.handle))
	if pageOnly != 0 {
		if pageOnly < 1 || pageOnly > last {
			return result, errors.New("invalid physical page")
		}
		first, last = pageOnly, pageOnly
	}
	for page := first; page <= last; page++ {
		p, e := d.page(page)
		if e != nil {
			return result, e
		}
		crop, rotation, e := pageMetadata(p)
		if e != nil {
			native.closePage(p)
			return result, e
		}
		data, e := inspectPage(p, crop)
		if e != nil {
			native.closePage(p)
			return result, e
		}
		if len(data.chars) == 0 {
			result.NoTextPages = append(result.NoTextPages, page)
		}
		if data.omitted > 0 {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Page %d: %d characters omitted from filtered text; raw text may include hidden or OCR layers.", page, data.omitted))
		}
		text, indexes := data.text, data.indexes
		result.Pages = append(result.Pages, PageText{Page: page, Raw: data.raw, Visible: string(text)})
		q := []rune(query)
		occ := 0
		for i := 0; i+len(q) <= len(text); i++ {
			if string(text[i:i+len(q)]) != query {
				continue
			}
			occ++
			chosen := append([]int(nil), indexes[i:i+len(q)]...)
			r, visibility, err := selectionGeometry(data, chosen)
			if err != nil {
				native.closePage(p)
				return result, err
			}
			out = append(out, Locator{Digest: d.digest, Page: page, Region: r, Text: query, HistoricalOrdinal: occ, CropBox: crop, Rotation: rotation, EngineDigest: engineDigest, FilterRevision: filterRevision, Visibility: visibility, CharacterIndices: chosen, ContextBefore: string(text[max(0, i-16):i]), ContextAfter: string(text[i+len(q) : min(len(text), i+len(q)+16)])})
		}
		native.closePage(p)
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
		out[i].HistoricalOrdinal = occ
	}
	result.Matches = out
	return result, nil
}

// validateLocator rechecks recorded page character indices without searching
// for the passage. It verifies correspondence, not selection provenance.
func (d *Document) validateLocator(loc Locator) error {
	if loc.Text == "" || loc.Page < 1 || len(loc.CharacterIndices) == 0 || len(loc.CharacterIndices) != len([]rune(loc.Text)) || len(loc.CharacterIndices) > 10000 {
		return errors.New("invalid saved locator")
	}
	lock.Lock()
	defer lock.Unlock()
	p, err := d.page(loc.Page)
	if err != nil {
		return err
	}
	defer native.closePage(p)
	crop, rotation, err := pageMetadata(p)
	if err != nil {
		return err
	}
	if crop != loc.CropBox || rotation != loc.Rotation {
		return errors.New("locator page geometry changed")
	}
	data, err := inspectPage(p, crop)
	if err != nil {
		return err
	}
	first := loc.CharacterIndices[0]
	pos := sort.SearchInts(data.indexes, first)
	if pos >= len(data.indexes) || len(loc.CharacterIndices) > len(data.indexes)-pos {
		return errors.New("saved character range unavailable")
	}
	for i, index := range loc.CharacterIndices {
		if data.indexes[pos+i] != index {
			return errors.New("saved character range changed")
		}
	}
	end := pos + len(loc.CharacterIndices)
	if string(data.text[pos:end]) != loc.Text || string(data.text[max(0, pos-16):pos]) != loc.ContextBefore || string(data.text[end:min(len(data.text), end+16)]) != loc.ContextAfter {
		return errors.New("saved text or context changed")
	}
	r, visibility, err := selectionGeometry(data, loc.CharacterIndices)
	if err != nil {
		return err
	}
	if r != loc.Region || visibility != loc.Visibility {
		return errors.New("saved geometry or visibility changed")
	}
	return d.checkSource()
}
func Reopen(path string, loc Locator) (Locator, error) {
	digest, e := hashSource(path)
	if e != nil {
		return Locator{}, e
	}
	if digest != loc.Digest {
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
		native.closePage(p)
		if metaErr == nil && (crop != loc.CropBox || rotation != loc.Rotation) {
			metaErr = errors.New("locator page geometry changed")
		}
	}
	lock.Unlock()
	if metaErr != nil {
		return Locator{}, metaErr
	}
	if loc.Page < 1 || loc.Page > d.PageCount() || loc.Text == "" || loc.Region.Right <= loc.Region.Left || loc.Region.Top <= loc.Region.Bottom {
		return Locator{}, errors.New("invalid saved locator")
	}
	if e = d.validateLocator(loc); e != nil {
		return Locator{}, e
	}
	if _, e = d.render(loc.Page, &loc.Region, 800); e != nil {
		return Locator{}, e
	}
	return loc, nil
}
