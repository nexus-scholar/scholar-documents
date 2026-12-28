//go:build windows

package documents

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
)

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
	return readSnapshot(f, info.Size())
}

// Read directly into the slice retained by PDFium. Stat sizes the allocation
// only. A short read or additional byte invalidates the snapshot.
func readSnapshot(f *os.File, size int64) ([]byte, error) {
	if size < 0 || size > maxDocumentBytes {
		return nil, fmt.Errorf("%w: document exceeds 256 MiB limit", ErrResourceLimit)
	}
	b := make([]byte, size)
	if err := readSourceChunk(f, b); err != nil {
		return nil, err
	}
	if err := checkSourceEnd(f); err != nil {
		return nil, err
	}
	return b, nil
}

func readSourceChunk(f *os.File, b []byte) error {
	_, err := io.ReadFull(f, b)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return errors.New("source changed")
	}
	return err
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

// Reuse scratch space across checks. No file handle, identity or verification
// result is cached. Wipe used bytes before another document can borrow it.
const comparisonChunkSize = 512 << 10

var comparisonBuffers = sync.Pool{New: func() any { return new([comparisonChunkSize]byte) }}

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
	scratch := comparisonBuffers.Get().(*[comparisonChunkSize]byte)
	buf := scratch[:min(len(scratch), len(snapshot))]
	defer func() {
		clear(buf)
		comparisonBuffers.Put(scratch)
	}()
	for len(snapshot) > 0 {
		n := min(len(buf), len(snapshot))
		if err := readSourceChunk(f, buf[:n]); err != nil {
			return err
		}
		if !bytes.Equal(buf[:n], snapshot[:n]) {
			return errors.New("source changed")
		}
		snapshot = snapshot[n:]
	}
	return checkSourceEnd(f)
}

func checkSourceEnd(f *os.File) error {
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
