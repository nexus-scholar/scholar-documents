//go:build windows

package documents

import (
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// Region uses PDFium page coordinates in native user-space units, with the origin at the bottom left.
type Region struct{ Left, Bottom, Right, Top float64 }

// Locator binds a filtered character range to a PDF version and physical page.
// Persist the whole record. Its ordinal and processing history are informational.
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

// SearchResult retains usable pages and matches on ErrPartial. Check both
// Failures and Issues before interpreting an empty result. NoTextPages does
// not distinguish a blank page from an image-only page.
type SearchResult struct {
	Matches     []Locator
	NoTextPages []int
	Warnings    []string
	Pages       []PageText
	Failures    []PageFailure
	Issues      []PageIssue
	Complete    bool
	Run         RunSummary
}

// PageFailure identifies a physical page that could not be processed.
type PageFailure struct {
	Page   int
	Reason string
}

// PageIssue identifies potentially visible text omitted on a processed page.
// Page is one-based. [Start, End) uses zero-based PDFium character indices
// in that page's raw layer, never byte offsets or filtered text positions.
type PageIssue struct {
	Digest, EngineDigest [32]byte
	FilterRevision       string
	Page, Start, End     int
	Reason               string
}

// ErrPartial means at least one page was processed but coverage is incomplete.
// A single processed page with an unresolved omission also returns ErrPartial.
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

// ErrSourceChanged indicates a detected byte mismatch. Restore the original
// version or search the new document again. Other read errors remain distinct.
var ErrSourceChanged = errors.New("source changed")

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

// Document owns pinned bytes and a native handle. Use Open and defer Close.
// Do not copy the value, construct a zero value or rely on finalization.
type Document struct {
	path   string
	data   []byte
	digest [32]byte
	handle uintptr
	closed bool
	pin    runtime.Pinner
	frame  *PageFrame
}

var lock sync.Mutex
var dll *syscall.DLL
var loadDocumentProc *syscall.Proc
var pageToDevice func(uintptr, int32, int32, int32, int32, int32, float64, float64, *int32, *int32) int32
var deviceToPage func(uintptr, int32, int32, int32, int32, int32, int32, int32, *float64, *float64) int32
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
const incompleteWarning = "Search coverage is incomplete. Missing matches do not establish absence."
