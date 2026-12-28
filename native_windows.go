//go:build windows

package documents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/ebitengine/purego"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"
)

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
	// Older builds can still perform existing noninteractive operations.
	if _, e := d.FindProc("FPDF_DeviceToPage"); e == nil {
		purego.RegisterLibFunc(&deviceToPage, uintptr(d.Handle), "FPDF_DeviceToPage")
	}
	bindings := map[string]any{"FPDF_InitLibrary": &native.init, "FPDF_CloseDocument": &native.closeDocument, "FPDF_GetPageCount": &native.pageCount, "FPDF_GetPageSizeByIndexF": &native.pageSize, "FPDF_GetPageLabel": &native.pageLabel, "FPDF_GetPageBoundingBox": &native.bounds, "FPDFPage_GetRotation": &native.rotation, "FPDF_LoadPage": &native.loadPage, "FPDF_ClosePage": &native.closePage, "FPDFText_LoadPage": &native.loadText, "FPDFText_ClosePage": &native.closeText, "FPDFText_CountChars": &native.countChars, "FPDFText_GetUnicode": &native.getUnicode, "FPDFText_GetTextObject": &native.textObject, "FPDFText_GetCharBox": &native.charBox, "FPDFTextObj_GetTextRenderMode": &native.renderMode, "FPDFPageObj_GetClipPath": &native.clipPath, "FPDFClipPath_CountPaths": &native.clipPaths, "FPDFClipPath_CountPathSegments": &native.clipSegments, "FPDFClipPath_GetPathSegment": &native.clipSegment, "FPDFPathSegment_GetType": &native.segmentType, "FPDFPathSegment_GetClose": &native.segmentClosed, "FPDFPathSegment_GetPoint": &native.segmentPoint, "FPDFPage_CountObjects": &native.pageObjectCount, "FPDFPage_GetObject": &native.pageObject, "FPDFPageObj_SetIsActive": &native.setActive, "FPDFBitmap_CreateEx": &native.createBitmap, "FPDFBitmap_Destroy": &native.destroyBitmap, "FPDF_RenderPageBitmap": &native.renderBitmap}
	for name, fn := range bindings {
		purego.RegisterLibFunc(fn, uintptr(d.Handle), name)
	}
	native.init()
	return nil
}

// Open reads a bounded snapshot of a local PDF. Keep its path accessible
// for the lifetime of the document. Close the returned handle after use.
func Open(path string) (*Document, error) {
	return openContext(context.Background(), path, nil)
}

func openContext(ctx context.Context, path string, expected *[32]byte) (*Document, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b, err := readBounded(path)
	if err != nil {
		return nil, err
	}
	// Attribute even a format error only to the bytes actually read.
	digest := sha256.Sum256(b)
	if expected != nil && digest != *expected {
		return nil, ErrSourceChanged
	}
	if len(b) == 0 {
		return nil, fmt.Errorf("%w: PDF header missing", ErrUnsupported)
	}
	header := b[:min(len(b), 1024)]
	if !bytes.Contains(header, []byte("%PDF-")) {
		return nil, fmt.Errorf("%w: PDF header missing", ErrUnsupported)
	}
	if err = acquireSearchLock(ctx); err != nil {
		return nil, err
	}
	defer lock.Unlock()
	if err = initialize(); err != nil {
		return nil, err
	}
	doc := &Document{path: path, data: b, digest: digest}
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

// Close releases the native handle. Repeated calls are safe.
func (d *Document) Close() error {
	lock.Lock()
	defer lock.Unlock()
	if !d.closed {
		native.closeDocument(d.handle)
		d.pin.Unpin()
		d.closed = true
		d.frame = nil
	}
	return nil
}

// PageCount returns the snapshot page count, or zero after Close.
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
