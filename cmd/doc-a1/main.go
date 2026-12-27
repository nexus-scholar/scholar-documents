//go:build windows

// Command doc-a1 is a small local demonstration of the A1 locator lifecycle.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"io"
	"os"
	"path/filepath"

	documents "github.com/nexus-scholar/scholar-documents"
)

func writeCoverage(w io.Writer, result documents.SearchResult) {
	for _, failure := range result.Failures {
		fmt.Fprintf(w, "Page %d: %s\n", failure.Page, failure.Reason)
	}
}

// writeNew refuses all existing paths, including the source and hard links.
func writeNew(path string, data []byte) error {
	return writeNewWithLink(path, data, os.Link)
}

// writeNewWithLink keeps the final name absent until all output bytes are synced.
func writeNewWithLink(path string, data []byte, link func(string, string) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".doc-a1-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	return link(tmp, path)
}

func run(args []string) error {
	if len(args) != 5 {
		return errors.New("usage: doc-a1 select <pdf> <literal phrase> <locator.json> | doc-a1 reopen <pdf> <locator.json> <highlight.png>")
	}
	switch args[1] {
	case "select":
		doc, err := documents.Open(args[2])
		if err != nil {
			return err
		}
		defer doc.Close()
		result, err := doc.Search(args[3])
		writeCoverage(os.Stderr, result)
		if err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "No-text pages: %v. Warnings: %v\n", result.NoTextPages, result.Warnings)
		if len(result.Matches) < 2 {
			return fmt.Errorf("second occurrence unavailable; found %d", len(result.Matches))
		}
		b, err := json.MarshalIndent(result.Matches[1], "", "  ")
		if err != nil {
			return err
		}
		return writeNew(args[4], b)
	case "reopen":
		b, err := os.ReadFile(args[3])
		if err != nil {
			return err
		}
		var loc documents.Locator
		if err = json.Unmarshal(b, &loc); err != nil {
			return err
		}
		doc, err := documents.Open(args[2])
		if err != nil {
			return err
		}
		defer doc.Close()
		fmt.Fprintf(os.Stderr, "Locator visibility: %s. Inspect the source page.\n", loc.Visibility)
		im, err := doc.RenderHighlight(loc)
		if err != nil {
			return err
		}
		var output bytes.Buffer
		if err = png.Encode(&output, im); err != nil {
			return err
		}
		return writeNew(args[4], output.Bytes())
	default:
		return errors.New("unknown command")
	}
}
func main() {
	if err := run(os.Args); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
