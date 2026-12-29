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
	"strconv"

	documents "github.com/nexus-scholar/scholar-documents"
)

func writeCoverage(w io.Writer, result documents.SearchResult) {
	for _, failure := range result.Failures {
		fmt.Fprintf(w, "Page %d: %s\n", failure.Page, failure.Reason)
	}
	for _, issue := range result.Issues {
		fmt.Fprintf(w, "Page %d: %s (raw characters [%d, %d))\n", issue.Page, issue.Reason, issue.Start, issue.End)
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

// Bound locator input even if the file grows while it is being read.
func readLocator(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	const limit = 8 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit {
		return nil, errors.New("locator exceeds limit")
	}
	return data, nil
}

func run(args []string) error {
	if len(args) > 1 && args[1] == "regions" {
		return regionsCommand(args[2:], os.Stdout)
	}
	if len(args) > 1 && args[1] == "save-region" {
		return saveRegion(args[2:])
	}
	if len(args) > 1 && args[1] == "evidence" {
		return evidenceCommand(args[2:], os.Stdout)
	}
	if len(args) > 1 && args[1] == "reopen-ocr" {
		return reopenOCR(args[2:])
	}
	if len(args) > 1 && args[1] == "rank" {
		return rankCommand(args[2:], os.Stdout)
	}
	if len(args) > 1 && args[1] == "citations" {
		return citationCommand(args[2:], os.Stdout)
	}
	if len(args) > 1 && args[1] == "collection" {
		return collectionCommand(args[2:], os.Stdout)
	}
	width := 800
	if len(args) == 6 && args[1] == "reopen-region" {
		var err error
		width, err = strconv.Atoi(args[5])
		if err != nil {
			return err
		}
		args = args[:5]
	}
	if len(args) == 9 && args[1] == "mark" {
		page, err := strconv.Atoi(args[3])
		if err != nil {
			return err
		}
		var v [4]float64
		for i := range v {
			v[i], err = strconv.ParseFloat(args[4+i], 64)
			if err != nil {
				return err
			}
		}
		doc, err := documents.Open(args[2])
		if err != nil {
			return err
		}
		defer doc.Close()
		loc, err := doc.MarkRegion(page, documents.Region{Left: v[0], Bottom: v[1], Right: v[2], Top: v[3]})
		if err != nil {
			return err
		}
		b, err := json.MarshalIndent(loc, "", "  ")
		if err != nil {
			return err
		}
		return writeNew(args[8], b)
	}
	if len(args) != 5 {
		return errors.New("usage: doc-a1 regions [options] <pdf> <new-folder> | save-region <pdf> <review.json> <index|x0,y0,x1,y1> <new.json> | evidence [options] <pdf> <page> [literal] | reopen-ocr <pdf> <prediction.json> <new.png> [width] | rank [options] <keywords> <path> ... | citations <pdf> [mention|reference <index> <new-locator.json>] | collection [options] <literal> <path> ... | select <pdf> <literal phrase> <locator.json> | reopen <pdf> <locator.json> <highlight.png> | mark <pdf> <page> <left> <bottom> <right> <top> <region.json> | reopen-region <pdf> <region.json> <highlight.png> [width]")
	}
	switch args[1] {
	case "reopen-region":
		b, err := readLocator(args[3])
		if err != nil {
			return err
		}
		var loc documents.VisualLocator
		if err := json.Unmarshal(b, &loc); err != nil {
			return err
		}
		doc, err := documents.Open(args[2])
		if err != nil {
			return err
		}
		defer doc.Close()
		im, err := doc.RenderRegionAtWidth(loc, width)
		if err != nil {
			return err
		}
		var output bytes.Buffer
		if err := png.Encode(&output, im); err != nil {
			return err
		}
		return writeNew(args[4], output.Bytes())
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
		if _, err = doc.RenderHighlight(result.Matches[1]); err != nil {
			return err
		}
		b, err := json.MarshalIndent(result.Matches[1], "", "  ")
		if err != nil {
			return err
		}
		return writeNew(args[4], b)
	case "reopen":
		b, err := readLocator(args[3])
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
