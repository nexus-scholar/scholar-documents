//go:build windows

package documents

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"unsafe"
)

// BenchmarkSearchSource holds PDF content constant across ranges. A generated
// unreferenced stream increases the cost of source checks without adding
// raster work. Windows counts process reads, including cached file reads, not
// physical disk traffic. Run in isolation with -run '^$' and -benchmem.
func BenchmarkSearchSource(b *testing.B) {
	if os.Getenv("SCHOLAR_PDFIUM_DLL") == "" {
		b.Skip("native PDFium DLL unavailable")
	}
	const pages = 16
	const query = "control 42.75 mg"
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"",
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
		reviewStream("BT /F1 12 Tf 20 50 Td (" + query + ") Tj ET\n"),
		reviewStream(strings.Repeat("x", 8<<20) + "\n"),
	}
	var kids strings.Builder
	for range pages {
		fmt.Fprintf(&kids, "%d 0 R ", len(objects)+1)
		objects = append(objects, "<< /Type /Page /Parent 2 0 R /MediaBox [0 0 300 300] /Resources << /Font << /F1 3 0 R >> >> /Contents 4 0 R >>")
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>", kids.String(), pages)
	path := filepath.Join(b.TempDir(), "synthetic.pdf")
	data := reviewPDF(objects)
	if err := os.WriteFile(path, data, 0600); err != nil {
		b.Fatal(err)
	}
	doc, err := Open(path)
	if err != nil {
		b.Fatal(err)
	}
	defer doc.Close()
	measure := func(b *testing.B, fn func()) {
		proc := syscall.NewLazyDLL("kernel32.dll").NewProc("GetProcessIoCounters")
		handle, err := syscall.GetCurrentProcess()
		if err != nil {
			b.Fatal(err)
		}
		reads := func() (uint64, uint64) {
			var counters struct{ ReadOps, WriteOps, OtherOps, ReadBytes, WriteBytes, OtherBytes uint64 }
			if ok, _, err := proc.Call(uintptr(handle), uintptr(unsafe.Pointer(&counters))); ok == 0 {
				b.Fatal(err)
			}
			return counters.ReadOps, counters.ReadBytes
		}
		startOps, startBytes := reads()
		b.ReportAllocs()
		b.ResetTimer()
		for i := 0; i < b.N; i++ {
			fn()
		}
		b.StopTimer()
		ops, n := reads()
		b.ReportMetric(float64(ops-startOps)/float64(b.N), "reads/op")
		b.ReportMetric(float64(n-startBytes)/float64(b.N), "read-B/op")
		b.ReportMetric(float64(len(data)), "source-B")
	}
	b.Run("Open", func(b *testing.B) {
		measure(b, func() {
			d, err := Open(path)
			if err != nil {
				b.Fatal(err)
			}
			d.Close()
		})
	})
	first, err := doc.SearchPages(query, 1, 1)
	if err != nil || len(first.Matches) != 1 {
		b.Fatal("missing benchmark selection", err)
	}
	b.Run("Reopen", func(b *testing.B) {
		measure(b, func() {
			if _, err := Reopen(path, first.Matches[0]); err != nil {
				b.Fatal(err)
			}
		})
	})
	for _, last := range []int{1, pages} {
		b.Run(fmt.Sprintf("SearchPages-%d", last), func(b *testing.B) {
			measure(b, func() {
				r, err := doc.SearchPages(query, 1, last)
				if err != nil || !r.Complete || len(r.Matches) != last || len(r.Pages) != last {
					b.Fatalf("pages=%d hits=%d err=%v", len(r.Pages), len(r.Matches), err)
				}
			})
		})
	}
}
