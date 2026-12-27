//go:build windows

package documents

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf16"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Region uses PDFium page coordinates in native user-space units, with the origin at the bottom left.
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
	Provenance        LocatorProvenance
}

// RunSummary records extraction details supplied by this process. The record
// is not authenticated and does not establish who selected the passage.
type RunSummary struct {
	RequestedFirst, RequestedLast, DocumentPages                         int
	ID, Coverage, Engine, EngineVersion, Model, ModelVersion             string
	EngineDigest                                                         [32]byte
	Profile, FilterRevision, TextLayer, TextTransform, GeometryTransform string
	Warnings                                                             []string
}

// LocatorProvenance carries the run description and the locator's visibility.
type LocatorProvenance struct {
	RequestedFirst, RequestedLast, DocumentPages                         int
	RunID, Coverage, Engine, EngineVersion, Model, ModelVersion          string
	EngineDigest                                                         [32]byte
	Profile, FilterRevision, TextLayer, TextTransform, GeometryTransform string
	Visibility, Authenticity                                             string
	Warnings                                                             []string
}

// SearchResult reports pages with no extracted text. An empty text layer does
// not distinguish a blank page from an image-only page.
type SearchResult struct {
	Matches     []Locator
	NoTextPages []int
	Warnings    []string
	Pages       []PageText
	Failures    []PageFailure
	Complete    bool
	Run         RunSummary
}

// PageFailure identifies a physical page that could not be processed.
type PageFailure struct {
	Page   int
	Reason string
}

// ErrPartial reports that at least one requested page could not be processed.
var ErrPartial = errors.New("partial page coverage")

// ErrAllPagesFailed reports that none of the requested pages could be processed.
var ErrAllPagesFailed = errors.New("all requested pages failed")

// ErrPasswordRequired identifies an encrypted PDF that needs a password.
var ErrPasswordRequired = errors.New("password required")

// ErrUnsupported identifies input that is not a supported PDF or security handler.
var ErrUnsupported = errors.New("unsupported input")

// ErrDamaged identifies a PDF whose format could not be parsed.
var ErrDamaged = errors.New("damaged PDF")

// ErrResourceLimit identifies input that exceeds a documented safety bound.
var ErrResourceLimit = errors.New("resource limit exceeded")

// ErrEngineUnavailable identifies a missing or incompatible PDFium library.
var ErrEngineUnavailable = errors.New("PDFium unavailable")
var errPageLoad = errors.New("page load failed")

// PageText preserves raw characters separately from visibility-filtered text.
type PageText struct {
	Page         int
	Info         PageInfo
	Raw, Visible string
}

// PageInfo describes one physical page. PDFLabel is document-provided metadata,
// which can differ from a page number visibly printed in the document.
type PageInfo struct {
	Page                            int
	WidthPageUnits, HeightPageUnits float32
	Bounds                          Region
	Rotation                        int
	PDFLabel                        string
	LabelAvailable                  bool
	LabelIssue                      string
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
var loadDocumentProc *syscall.Proc
var pageToDevice func(uintptr, int32, int32, int32, int32, int32, float64, float64, *int32, *int32) int32
var engineDigest [32]byte

// searchInvocations tracks passage-search entry for the direct-reopen invariant.
var searchInvocations atomic.Uint64

type pageSize struct{ Width, Height float32 }
type pageBounds struct{ Left, Top, Right, Bottom float32 }

var native struct {
	init            func()
	closeDocument   func(uintptr)
	pageCount       func(uintptr) int32
	pageSize        func(uintptr, int32, *pageSize) int32
	pageLabel       func(uintptr, int32, *uint16, uint32) uint32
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
const extractionProfile = "pdfium-visible-text-v1"
const visibilityWarning = "Visibility uses two raster scales; overlapping, invisible and OCR layers require source review."

func newRunID(source io.Reader) (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(source, b[:]); err != nil {
		return "", fmt.Errorf("run identifier unavailable: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}
func knownEngineVersion(digest [32]byte) string {
	if hex.EncodeToString(digest[:]) == "8ce04d95762c702e1ca4ad22dc32cb3fbc196db80d77dfc9b5682059cb127eaa" {
		return "161.0.8216.0"
	}
	return "unknown"
}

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
		return nil, fmt.Errorf("%w: document exceeds 256 MiB limit", ErrResourceLimit)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxDocumentBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxDocumentBytes {
		return nil, fmt.Errorf("%w: document exceeds 256 MiB limit", ErrResourceLimit)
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
		return digest, fmt.Errorf("%w: document exceeds 256 MiB limit", ErrResourceLimit)
	}
	h := sha256.New()
	n, err := io.Copy(h, io.LimitReader(f, maxDocumentBytes+1))
	if err != nil {
		return digest, err
	}
	if n > maxDocumentBytes {
		return digest, fmt.Errorf("%w: document exceeds 256 MiB limit", ErrResourceLimit)
	}
	copy(digest[:], h.Sum(nil))
	return digest, nil
}

// compareSource preserves the per-page byte check against the pinned input
// snapshot without recomputing its digest. It uses one bounded descriptor and
// does not rely on timestamps or file identity.
func compareSource(path string, snapshot []byte) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() > maxDocumentBytes {
		return errors.New("document exceeds 256 MiB limit")
	}
	if info.Size() != int64(len(snapshot)) {
		return errors.New("source changed")
	}
	var buf [64 * 1024]byte
	for offset := 0; offset < len(snapshot); {
		size := min(len(buf), len(snapshot)-offset)
		n, e := io.ReadFull(f, buf[:size])
		if e != nil {
			if errors.Is(e, io.EOF) || errors.Is(e, io.ErrUnexpectedEOF) {
				return errors.New("source changed")
			}
			return e
		}
		if !bytes.Equal(buf[:n], snapshot[offset:offset+n]) {
			return errors.New("source changed")
		}
		offset += n
	}
	var extra [1]byte
	n, err := f.Read(extra[:])
	if n > 0 {
		return errors.New("source changed")
	}
	if err == nil {
		return errors.New("source verification incomplete")
	}
	if !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

func initialize() error {
	if dll != nil {
		return nil
	}
	path := os.Getenv("SCHOLAR_PDFIUM_DLL")
	if path == "" {
		exe, err := os.Executable()
		if err != nil {
			return fmt.Errorf("%w: %v", ErrEngineUnavailable, err)
		}
		path = filepath.Join(filepath.Dir(exe), "pdfium.dll")
	}
	if !filepath.IsAbs(path) {
		return fmt.Errorf("%w: library path must be absolute", ErrEngineUnavailable)
	}
	engineBytes, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrEngineUnavailable, err)
	}
	d, err := syscall.LoadDLL(path)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrEngineUnavailable, err)
	}
	names := []string{"FPDF_InitLibrary", "FPDF_LoadMemDocument64", "FPDF_GetLastError", "FPDF_CloseDocument", "FPDF_GetPageCount", "FPDF_GetPageSizeByIndexF", "FPDF_GetPageLabel", "FPDF_GetPageBoundingBox", "FPDFPage_GetRotation", "FPDF_LoadPage", "FPDF_ClosePage", "FPDFText_LoadPage", "FPDFText_ClosePage", "FPDFText_CountChars", "FPDFText_GetUnicode", "FPDFText_GetTextObject", "FPDFText_GetCharBox", "FPDFTextObj_GetTextRenderMode", "FPDFPageObj_GetClipPath", "FPDFClipPath_CountPaths", "FPDFClipPath_CountPathSegments", "FPDFClipPath_GetPathSegment", "FPDFPathSegment_GetType", "FPDFPathSegment_GetClose", "FPDFPathSegment_GetPoint", "FPDFPage_CountObjects", "FPDFPage_GetObject", "FPDFPageObj_SetIsActive", "FPDFBitmap_CreateEx", "FPDFBitmap_Destroy", "FPDF_RenderPageBitmap", "FPDF_PageToDevice"}
	for _, n := range names {
		_, e := d.FindProc(n)
		if e != nil {
			d.Release()
			return fmt.Errorf("%w: %v", ErrEngineUnavailable, e)
		}
	}
	dll = d
	engineDigest = sha256.Sum256(engineBytes)
	loadDocumentProc, err = d.FindProc("FPDF_LoadMemDocument64")
	if err != nil {
		d.Release()
		dll = nil
		return fmt.Errorf("%w: %v", ErrEngineUnavailable, err)
	}
	purego.RegisterLibFunc(&pageToDevice, uintptr(d.Handle), "FPDF_PageToDevice")
	bindings := map[string]any{"FPDF_InitLibrary": &native.init, "FPDF_CloseDocument": &native.closeDocument, "FPDF_GetPageCount": &native.pageCount, "FPDF_GetPageSizeByIndexF": &native.pageSize, "FPDF_GetPageLabel": &native.pageLabel, "FPDF_GetPageBoundingBox": &native.bounds, "FPDFPage_GetRotation": &native.rotation, "FPDF_LoadPage": &native.loadPage, "FPDF_ClosePage": &native.closePage, "FPDFText_LoadPage": &native.loadText, "FPDFText_ClosePage": &native.closeText, "FPDFText_CountChars": &native.countChars, "FPDFText_GetUnicode": &native.getUnicode, "FPDFText_GetTextObject": &native.textObject, "FPDFText_GetCharBox": &native.charBox, "FPDFTextObj_GetTextRenderMode": &native.renderMode, "FPDFPageObj_GetClipPath": &native.clipPath, "FPDFClipPath_CountPaths": &native.clipPaths, "FPDFClipPath_CountPathSegments": &native.clipSegments, "FPDFClipPath_GetPathSegment": &native.clipSegment, "FPDFPathSegment_GetType": &native.segmentType, "FPDFPathSegment_GetClose": &native.segmentClosed, "FPDFPathSegment_GetPoint": &native.segmentPoint, "FPDFPage_CountObjects": &native.pageObjectCount, "FPDFPage_GetObject": &native.pageObject, "FPDFPageObj_SetIsActive": &native.setActive, "FPDFBitmap_CreateEx": &native.createBitmap, "FPDFBitmap_Destroy": &native.destroyBitmap, "FPDF_RenderPageBitmap": &native.renderBitmap}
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
		return nil, fmt.Errorf("%w: PDF header missing", ErrUnsupported)
	}
	header := b[:min(len(b), 1024)]
	if !bytes.Contains(header, []byte("%PDF-")) {
		return nil, fmt.Errorf("%w: PDF header missing", ErrUnsupported)
	}
	lock.Lock()
	defer lock.Unlock()
	if err = initialize(); err != nil {
		return nil, err
	}
	doc := &Document{path: path, data: b, digest: sha256.Sum256(b)}
	doc.pin.Pin(&b[0])
	// On Windows PDFium stores this error in the thread's OS last-error slot.
	// Proc.Call returns the value captured immediately after the native call.
	h, _, callErr := loadDocumentProc.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), 0)
	runtime.KeepAlive(b)
	if h == 0 {
		doc.pin.Unpin()
		var code syscall.Errno
		if !errors.As(callErr, &code) {
			return nil, fmt.Errorf("PDFium load failed: %w", callErr)
		}
		switch code {
		case 4:
			return nil, ErrPasswordRequired
		case 3:
			return nil, fmt.Errorf("%w (PDFium error %d)", ErrDamaged, code)
		case 5:
			return nil, fmt.Errorf("%w: PDF security handler (PDFium error %d)", ErrUnsupported, code)
		default:
			return nil, fmt.Errorf("PDFium load failed (error %d)", code)
		}
	}
	if native.pageCount(h) <= 0 {
		native.closeDocument(h)
		doc.pin.Unpin()
		return nil, fmt.Errorf("%w: no usable page tree", ErrDamaged)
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
		return 0, errPageLoad
	}
	return p, nil
}

func (d *Document) checkSource() error {
	err := compareSource(d.path, d.data)
	if err != nil {
		return fmt.Errorf("source verification: %w", err)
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

const maxPDFLabelBytes = 8192

func (d *Document) pageInfoFromPage(p uintptr, n int) (PageInfo, error) {
	info := PageInfo{Page: n}
	var err error
	info.Bounds, info.Rotation, err = pageMetadata(p)
	if err != nil {
		return PageInfo{}, err
	}
	var size pageSize
	if native.pageSize(d.handle, int32(n-1), &size) == 0 || size.Width <= 0 || size.Height <= 0 || math.IsNaN(float64(size.Width)) || math.IsNaN(float64(size.Height)) || math.IsInf(float64(size.Width), 0) || math.IsInf(float64(size.Height), 0) {
		return PageInfo{}, errors.New("page dimensions unavailable")
	}
	info.WidthPageUnits, info.HeightPageUnits = size.Width, size.Height
	length := native.pageLabel(d.handle, int32(n-1), nil, 0)
	if length == 0 {
		info.LabelIssue = "unavailable"
		return info, nil
	}
	if length < 2 || length%2 != 0 || length > maxPDFLabelBytes {
		info.LabelIssue = "invalid or too long"
		return info, nil
	}
	units := make([]uint16, int(length)/2)
	written := native.pageLabel(d.handle, int32(n-1), &units[0], length)
	runtime.KeepAlive(units)
	if written != length || units[len(units)-1] != 0 {
		info.LabelIssue = "invalid"
		return info, nil
	}
	for i := 0; i < len(units)-1; i++ {
		v := units[i]
		if v == 0 {
			info.LabelIssue = "invalid"
			return info, nil
		}
		if v >= 0xD800 && v <= 0xDBFF {
			if i+1 >= len(units)-1 || units[i+1] < 0xDC00 || units[i+1] > 0xDFFF {
				info.LabelIssue = "invalid"
				return info, nil
			}
			i++
		} else if v >= 0xDC00 && v <= 0xDFFF {
			info.LabelIssue = "invalid"
			return info, nil
		}
	}
	info.PDFLabel = string(utf16.Decode(units[:len(units)-1]))
	info.LabelAvailable = true
	return info, nil
}

// PageInfo obtains metadata for a one-based physical page without searching it.
func (d *Document) PageInfo(n int) (PageInfo, error) {
	lock.Lock()
	defer lock.Unlock()
	p, err := d.page(n)
	if err != nil {
		return PageInfo{}, err
	}
	defer native.closePage(p)
	info, err := d.pageInfoFromPage(p, n)
	if err != nil {
		return PageInfo{}, err
	}
	if err = d.checkSource(); err != nil {
		return PageInfo{}, err
	}
	return info, nil
}

// hiddenObjects follows the DOC-01.3 approach: compare candidate groups,
// subdivide differing groups, then verify all removals together at two scales.
func hiddenObjects(ctx context.Context, p uintptr, candidates []uintptr) (map[uintptr]bool, error) {
	hidden := map[uintptr]bool{}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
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
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(group) == 0 {
			return nil
		}
		if err := set(group, 0); err != nil {
			return err
		}
		if err := ctx.Err(); err != nil {
			if restore := set(group, 1); restore != nil {
				return restore
			}
			return err
		}
		after, err := bitmap(p, 800, 800)
		restore := set(group, 1)
		if err == nil && restore == nil {
			if cancelled := ctx.Err(); cancelled != nil {
				return cancelled
			}
		}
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
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		before, e := bitmap(p, size, size)
		if e != nil {
			return nil, e
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if e = set(group, 0); e != nil {
			return nil, e
		}
		if err := ctx.Err(); err != nil {
			if restore := set(group, 1); restore != nil {
				return nil, restore
			}
			return nil, err
		}
		after, e := bitmap(p, size, size)
		restore := set(group, 1)
		if e == nil && restore == nil {
			if cancelled := ctx.Err(); cancelled != nil {
				return nil, cancelled
			}
		}
		if e != nil {
			return nil, e
		}
		if restore != nil {
			return nil, restore
		}
		if !bytes.Equal(before, after) {
			return nil, fmt.Errorf("uncertain overlapping text at %d-pixel visibility check", size)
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
func inspectPage(ctx context.Context, p uintptr, crop Region) (inspectedPage, error) {
	var out inspectedPage
	if err := ctx.Err(); err != nil {
		return out, err
	}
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
		if i%256 == 0 {
			if err := ctx.Err(); err != nil {
				return out, err
			}
		}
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
				// PDFium's character box does not include stroke width. Applying
				// box-based clipping to stroked text can discard visible paint.
				if topLevel[c.object] && mode == 0 {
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
		return out, fmt.Errorf("page exceeds visibility-check object limit: %d candidates, limit 500", len(candidates))
	}
	hidden, err := hiddenObjects(ctx, p, candidates)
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

// SearchPages searches an inclusive one-based physical-page range.
func (d *Document) SearchPages(query string, first, last int) (SearchResult, error) {
	if first < 1 || last < first {
		return SearchResult{}, errors.New("invalid physical page range")
	}
	return d.search(context.Background(), query, first, last)
}

func (d *Document) Search(query string) (SearchResult, error) {
	return d.SearchContext(context.Background(), query)
}

// SearchContext discards all results when cancelled. A native call already in
// progress and an individual source check finish before cancellation returns.
func (d *Document) SearchContext(ctx context.Context, query string) (SearchResult, error) {
	if ctx == nil {
		return SearchResult{}, errors.New("nil context")
	}
	return d.search(ctx, query, 0, 0)
}

func acquireSearchLock(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if ctx.Done() == nil {
		lock.Lock()
		return nil
	}
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if lock.TryLock() {
			if err := ctx.Err(); err != nil {
				lock.Unlock()
				return err
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (d *Document) search(ctx context.Context, query string, from, to int) (SearchResult, error) {
	searchInvocations.Add(1)
	var result SearchResult
	result.Warnings = append(result.Warnings, visibilityWarning)
	if query == "" {
		return result, errors.New("empty query")
	}
	if strings.ContainsRune(query, hiddenBoundary) {
		return result, errors.New("query contains reserved hidden-content boundary")
	}
	if len([]rune(query)) > 10000 {
		return result, errors.New("query exceeds character limit")
	}
	if err := acquireSearchLock(ctx); err != nil {
		return SearchResult{}, err
	}
	defer lock.Unlock()
	if d.closed {
		return result, errors.New("document closed")
	}
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	if err := d.checkSource(); err != nil {
		if cancelled := ctx.Err(); cancelled != nil {
			return SearchResult{}, cancelled
		}
		return result, err
	}
	var out []Locator
	first, last := 1, int(native.pageCount(d.handle))
	if from != 0 {
		if from < 1 || to < from || to > last {
			return SearchResult{}, errors.New("invalid physical page range")
		}
		first, last = from, to
	}
	runID, err := newRunID(rand.Reader)
	if err != nil {
		return SearchResult{}, err
	}
	result.Run = RunSummary{RequestedFirst: first, RequestedLast: last, DocumentPages: int(native.pageCount(d.handle)), ID: runID, Engine: "PDFium", EngineVersion: knownEngineVersion(engineDigest), Model: "none", EngineDigest: engineDigest, Profile: extractionProfile, FilterRevision: filterRevision, TextLayer: "filtered", TextTransform: "exact Unicode; no normalization", GeometryTransform: "PDFium page units; bottom-left origin; effective bounds and rotation recorded"}
	pageWarnings := map[int][]string{}
	for page := first; page <= last; page++ {
		if err := ctx.Err(); err != nil {
			return SearchResult{}, err
		}
		p, e := d.page(page)
		if e != nil {
			if err := ctx.Err(); err != nil {
				return SearchResult{}, err
			}
			if errors.Is(e, errPageLoad) {
				result.Failures = append(result.Failures, PageFailure{page, e.Error()})
				continue
			}
			return SearchResult{}, e
		}
		if err := ctx.Err(); err != nil {
			native.closePage(p)
			return SearchResult{}, err
		}
		info, e := d.pageInfoFromPage(p, page)
		if e != nil {
			native.closePage(p)
			result.Failures = append(result.Failures, PageFailure{page, e.Error()})
			continue
		}
		crop, rotation := info.Bounds, info.Rotation
		if info.LabelIssue != "" && info.LabelIssue != "unavailable" {
			warning := fmt.Sprintf("Page %d: PDF page label %s.", page, info.LabelIssue)
			result.Warnings = append(result.Warnings, warning)
			pageWarnings[page] = append(pageWarnings[page], warning)
		}
		data, e := inspectPage(ctx, p, crop)
		if e != nil {
			native.closePage(p)
			if err := ctx.Err(); err != nil {
				return SearchResult{}, err
			}
			result.Failures = append(result.Failures, PageFailure{page, e.Error()})
			continue
		}
		if len(data.chars) == 0 {
			result.NoTextPages = append(result.NoTextPages, page)
		}
		if data.omitted > 0 {
			result.Warnings = append(result.Warnings, fmt.Sprintf("Page %d: %d characters omitted from filtered text; raw text may include hidden or OCR layers.", page, data.omitted))
		}
		text, indexes := data.text, data.indexes
		q := []rune(query)
		occ := 0
		pageStart := len(out)
		var pageErr error
		for i := 0; i+len(q) <= len(text); i++ {
			if i%256 == 0 {
				if err := ctx.Err(); err != nil {
					native.closePage(p)
					return SearchResult{}, err
				}
			}
			if string(text[i:i+len(q)]) != query {
				continue
			}
			occ++
			chosen := append([]int(nil), indexes[i:i+len(q)]...)
			r, visibility, err := selectionGeometry(data, chosen)
			if err != nil {
				pageErr = err
				break
			}
			out = append(out, Locator{Digest: d.digest, Page: page, Region: r, Text: query, HistoricalOrdinal: occ, CropBox: crop, Rotation: rotation, EngineDigest: engineDigest, FilterRevision: filterRevision, Visibility: visibility, CharacterIndices: chosen, ContextBefore: string(text[max(0, i-16):i]), ContextAfter: string(text[i+len(q) : min(len(text), i+len(q)+16)])})
		}
		native.closePage(p)
		if pageErr != nil {
			out = out[:pageStart]
			result.Failures = append(result.Failures, PageFailure{page, pageErr.Error()})
			continue
		}
		result.Pages = append(result.Pages, PageText{Page: page, Info: info, Raw: data.raw, Visible: string(text)})
	}
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	if err := d.checkSource(); err != nil {
		if err := ctx.Err(); err != nil {
			return SearchResult{}, err
		}
		return SearchResult{}, err
	}
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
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
	result.Complete = len(result.Failures) == 0
	result.Run.Coverage = "complete"
	if !result.Complete {
		result.Run.Coverage = "partial"
		if len(result.Pages) == 0 {
			result.Run.Coverage = "failed"
		}
		result.Warnings = append(result.Warnings, "Search run did not cover every requested page.")
	}
	result.Run.Warnings = append([]string(nil), result.Warnings...)
	for i := range result.Matches {
		warnings := []string{visibilityWarning}
		warnings = append(warnings, pageWarnings[result.Matches[i].Page]...)
		if !result.Complete {
			warnings = append(warnings, "Search run did not cover every requested page.")
		}
		r := result.Run
		result.Matches[i].Provenance = LocatorProvenance{RequestedFirst: r.RequestedFirst, RequestedLast: r.RequestedLast, DocumentPages: r.DocumentPages, RunID: r.ID, Coverage: r.Coverage, Engine: r.Engine, EngineVersion: r.EngineVersion, Model: r.Model, ModelVersion: r.ModelVersion, EngineDigest: r.EngineDigest, Profile: r.Profile, FilterRevision: r.FilterRevision, TextLayer: r.TextLayer, TextTransform: r.TextTransform, GeometryTransform: r.GeometryTransform, Visibility: result.Matches[i].Visibility, Authenticity: "unverified", Warnings: warnings}
	}
	if err := ctx.Err(); err != nil {
		return SearchResult{}, err
	}
	if !result.Complete {
		if len(result.Pages) == 0 {
			return result, fmt.Errorf("%w: %d page(s) failed; page %d: %s", ErrAllPagesFailed, len(result.Failures), result.Failures[0].Page, result.Failures[0].Reason)
		}
		return result, fmt.Errorf("%w: %d page(s) failed; page %d: %s", ErrPartial, len(result.Failures), result.Failures[0].Page, result.Failures[0].Reason)
	}
	return result, nil
}

func validateProvenance(loc Locator) error {
	p := loc.Provenance
	if p.RequestedFirst == 0 && p.RequestedLast == 0 && p.DocumentPages == 0 && p.RunID == "" && p.Coverage == "" && p.Engine == "" && p.EngineVersion == "" && p.Model == "" && p.ModelVersion == "" && p.EngineDigest == ([32]byte{}) && p.Profile == "" && p.FilterRevision == "" && p.TextLayer == "" && p.TextTransform == "" && p.GeometryTransform == "" && p.Visibility == "" && p.Authenticity == "" && len(p.Warnings) == 0 {
		return nil
	}
	id, err := hex.DecodeString(p.RunID)
	if err != nil || len(id) != 16 {
		return errors.New("invalid locator provenance")
	}
	if p.RequestedFirst < 1 || p.RequestedFirst > loc.Page || p.RequestedLast < loc.Page || p.RequestedLast > p.DocumentPages {
		return errors.New("invalid extraction page range")
	}
	if (p.Coverage != "complete" && p.Coverage != "partial") || p.Engine != "PDFium" || p.EngineVersion != knownEngineVersion(loc.EngineDigest) || p.Model != "none" || p.ModelVersion != "" || p.EngineDigest != loc.EngineDigest || p.Profile != extractionProfile || p.FilterRevision != loc.FilterRevision || p.TextLayer != "filtered" || p.TextTransform != "exact Unicode; no normalization" || p.GeometryTransform != "PDFium page units; bottom-left origin; effective bounds and rotation recorded" || p.Visibility != loc.Visibility || p.Authenticity != "unverified" || len(p.Warnings) == 0 || p.Warnings[0] != visibilityWarning {
		return errors.New("inconsistent locator provenance")
	}
	return nil
}

// validateLocator rechecks recorded page character indices without searching
// for the passage. It verifies correspondence, not selection provenance.
func (d *Document) validateLocator(loc Locator) error {
	if loc.Text == "" || loc.Page < 1 || len(loc.CharacterIndices) == 0 || len(loc.CharacterIndices) != len([]rune(loc.Text)) || len(loc.CharacterIndices) > 10000 {
		return errors.New("invalid saved locator")
	}
	if err := validateProvenance(loc); err != nil {
		return err
	}
	lock.Lock()
	defer lock.Unlock()
	p, err := d.page(loc.Page)
	if err != nil {
		return err
	}
	defer native.closePage(p)
	if loc.Provenance.RunID != "" && loc.Provenance.DocumentPages != int(native.pageCount(d.handle)) {
		return errors.New("document page count mismatch")
	}
	crop, rotation, err := pageMetadata(p)
	if err != nil {
		return err
	}
	if crop != loc.CropBox || rotation != loc.Rotation {
		return errors.New("locator page geometry changed")
	}
	data, err := inspectPage(context.Background(), p, crop)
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
