//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"os/signal"
	"strconv"

	documents "github.com/nexus-scholar/scholar-documents"
)

func collectionCommand(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("collection", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	recursive := flags.Bool("recursive", false, "descend into subfolders")
	save := flags.String("save", "", "new locator file")
	file, match := 1, 1
	selector := func(dst *int) func(string) error {
		return func(s string) error {
			n, err := strconv.Atoi(s)
			if err != nil || n < 1 {
				return errors.New("expected a positive decimal position")
			}
			*dst = n
			return nil
		}
	}
	flags.Func("file", "one-based file position in the report", selector(&file))
	flags.Func("match", "one-based match within that file", selector(&match))
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() < 2 || (*save == "" && (file != 1 || match != 1)) {
		return errors.New("usage: doc-a1 collection [-recursive] [-save locator.json -file 1 -match 1] [--] <literal> <file-or-folder> ...")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	report, err := documents.SearchCollection(ctx, flags.Arg(0), flags.Args()[1:], documents.CollectionOptions{Recursive: *recursive})
	if len(report.Files) == 0 {
		return err
	}
	if e := json.NewEncoder(out).Encode(report); e != nil {
		return e
	}
	if err != nil || *save == "" {
		return err
	}
	if file > len(report.Files) || report.Files[file-1].Document == 0 {
		return errors.New("selected file unavailable")
	}
	f := report.Files[file-1]
	matches := report.Documents[f.Document-1].Matches
	if match > len(matches) {
		return errors.New("selected match unavailable")
	}
	loc, err := documents.Reopen(f.Path, matches[match-1])
	if err != nil {
		return err
	}
	b, err := json.MarshalIndent(loc, "", "  ")
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writeNew(*save, b)
}
