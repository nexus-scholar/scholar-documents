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
