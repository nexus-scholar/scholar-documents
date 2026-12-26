//go:build windows

// Command doc-a1 is a small local demonstration of the A1 locator lifecycle.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"image/png"
	"os"

	documents "github.com/nexus-scholar/scholar-documents"
)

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
		return os.WriteFile(args[4], b, 0600)
	case "reopen":
		b, err := os.ReadFile(args[3])
		if err != nil {
			return err
		}
		var loc documents.Locator
		if err = json.Unmarshal(b, &loc); err != nil {
			return err
		}
		if _, err = documents.Reopen(args[2], loc); err != nil {
			return err
		}
		doc, err := documents.Open(args[2])
		if err != nil {
			return err
		}
		defer doc.Close()
		im, err := doc.RenderHighlight(loc)
		if err != nil {
			return err
		}
		f, err := os.Create(args[4])
		if err != nil {
			return err
		}
		if err = png.Encode(f, im); err != nil {
			f.Close()
			return err
		}
		return f.Close()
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
