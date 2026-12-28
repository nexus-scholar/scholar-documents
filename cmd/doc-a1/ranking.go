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

func rankCommand(args []string, out io.Writer) error {
	flags := flag.NewFlagSet("rank", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	recursive := flags.Bool("recursive", false, "descend into subfolders")
	save := flags.String("save", "", "new locator file")
	rank, span := 1, 1
	selected := false
	position := func(dst *int) func(string) error {
		return func(s string) error {
			v, err := strconv.Atoi(s)
			if err != nil || v < 1 {
				return errors.New("expected a positive decimal position")
			}
			*dst = v
			selected = true
			return nil
		}
	}
	flags.Func("rank", "one-based result", position(&rank))
	flags.Func("span", "one-based matched occurrence", position(&span))
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() < 2 || selected && *save == "" {
		return errors.New("usage: doc-a1 rank [-recursive] [-save locator.json -rank 1 -span 1] [--] <keywords> <path> ...")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	r, err := documents.RankCollection(ctx, flags.Arg(0), flags.Args()[1:], documents.CollectionOptions{Recursive: *recursive})
	if len(r.Files) == 0 {
		return err
	}
	if e := json.NewEncoder(out).Encode(r); e != nil {
		return e
	}
	if err != nil || *save == "" {
		return err
	}
	if !r.Complete || rank > len(r.Results) || span > len(r.Results[rank-1].Spans) {
		return errors.New("selected ranked span unavailable")
	}
	hit := r.Results[rank-1]
	for _, file := range r.Files {
		if file.Document != hit.Document {
			continue
		}
		loc, e := documents.Reopen(file.Path, hit.Spans[span-1])
		if e != nil {
			return e
		}
		data, e := json.MarshalIndent(loc, "", "  ")
		if e != nil {
			return e
		}
		if e = ctx.Err(); e != nil {
			return e
		}
		return writeNew(*save, data)
	}
	return errors.New("no verified source for ranked result")
}
