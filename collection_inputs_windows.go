//go:build windows

package documents

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
)

// The entry budget includes skipped names. Never search a filesystem-order
// prefix of an oversized folder and present it as a deterministic selection.
const (
	maxSelections = maxEntries
	maxEntries    = 4096
	maxDepth      = 32
)

type inventory struct {
	ctx       context.Context
	recursive bool
	remaining int
	files     []CollectionFile
}

func (v *inventory) add(i int, path, status, why string) {
	v.files = append(v.files, CollectionFile{Input: i, Path: path, Status: status, Reason: why})
}

func sourceInfo(path string) (os.FileInfo, error) {
	// os.Lstat checks only the final component. Walk absolute, cleaned
	// local paths from the volume outward so even an explicitly selected
	// descendant of a junction is rejected before inspecting its target.
	for i := len(filepath.VolumeName(path)) + 1; i < len(path); i++ {
		if os.IsPathSeparator(path[i]) {
			if _, err := componentInfo(path[:i]); err != nil {
				return nil, err
			}
		}
	}
	return componentInfo(path)
}

func componentInfo(path string) (os.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	attrs, ok := info.Sys().(*syscall.Win32FileAttributeData)
	if info.Mode()&os.ModeSymlink != 0 || ok && attrs.FileAttributes&syscall.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return nil, errReparse
	}
	if !info.IsDir() && !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file or folder")
	}
	return info, nil
}

var errReparse = errors.New("reparse point not followed")

func (v *inventory) visit(i int, path string, depth int) {
	if v.ctx.Err() != nil {
		return
	}
	info, err := sourceInfo(path)
	if errors.Is(err, errReparse) {
		v.add(i, path, "skipped", err.Error())
		return
	}
	if err != nil {
		v.add(i, path, "failed", err.Error())
		return
	}
	if !info.IsDir() {
		if depth > 0 && !strings.EqualFold(filepath.Ext(path), ".pdf") {
			v.add(i, path, "skipped", "non-PDF extension")
		} else {
			v.add(i, path, "", "")
		}
		return
	}
	if depth > 0 && !v.recursive {
		v.add(i, path, "skipped", "recursion disabled")
		return
	}
	if depth > maxDepth {
		v.add(i, path, "failed", "directory depth limit")
		return
	}
	d, err := os.Open(path)
	if err != nil {
		v.add(i, path, "failed", err.Error())
		return
	}
	names, err := d.Readdirnames(v.remaining + 1)
	d.Close()
	if err != nil && !errors.Is(err, io.EOF) {
		v.add(i, path, "failed", err.Error())
		return
	}
	if len(names) > v.remaining {
		v.remaining = 0
		v.add(i, path, "failed", fmt.Sprintf("collection exceeds %d selections and directory entries", maxEntries))
		return
	}
	if len(names) == 0 {
		v.add(i, path, "empty", "empty folder")
		return
	}
	v.remaining -= len(names)
	sort.Strings(names)
	for _, name := range names {
		if v.ctx.Err() != nil {
			return
		}
		v.visit(i, filepath.Join(path, name), depth+1)
	}
}

func collectInputs(ctx context.Context, paths []string, recursive bool) ([]CollectionFile, []string) {
	v := inventory{ctx: ctx, recursive: recursive, remaining: maxEntries - len(paths)}
	roots := make([]string, len(paths))
	for i, p := range paths {
		abs, err := filepath.Abs(p)
		roots[i] = p
		if p == "" || err != nil || strings.HasPrefix(filepath.VolumeName(abs), "\\\\") {
			v.add(i+1, p, "failed", "a local file or folder path is required")
			continue
		}
		roots[i] = abs
		start := len(v.files)
		v.visit(i+1, abs, 0)
		if ctx.Err() != nil {
			// A half-enumerated folder cannot describe unvisited descendants.
			v.files = v.files[:start]
			v.add(i+1, abs, "cancelled", ctx.Err().Error())
		}
	}
	return v.files, roots
}
