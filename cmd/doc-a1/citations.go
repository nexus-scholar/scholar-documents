//go:build windows

package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/signal"
	"strconv"

	documents "github.com/nexus-scholar/scholar-documents"
)

func citationCommand(args []string, out io.Writer) error {
	if len(args) != 1 && len(args) != 4 {
		return errors.New("usage: doc-a1 citations <pdf> [mention|reference <index> <new-locator.json>]")
	}
	var n int
	if len(args) == 4 {
		var err error
		n, err = strconv.Atoi(args[2])
		if err != nil || n < 1 || (args[1] != "mention" && args[1] != "reference") {
			return errors.New("expected mention or reference and a positive decimal position")
		}
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	d, err := documents.Open(args[0])
	if err != nil {
		return err
	}
	defer d.Close()
	report, err := d.Citations(ctx)
	if err != nil && !errors.Is(err, documents.ErrPartial) && !errors.Is(err, documents.ErrAllPagesFailed) {
		return err
	}
	if e := json.NewEncoder(out).Encode(report); e != nil {
		return e
	}
	if err != nil || n == 0 {
		return err
	}
	var loc documents.Locator
	switch {
	case args[1] == "mention" && n <= len(report.Mentions):
		loc = report.Mentions[n-1].Source
	case args[1] == "reference" && n <= len(report.References):
		loc = report.References[n-1].Source
	default:
		return errors.New("selected citation span unavailable")
	}
	if _, err := documents.Reopen(args[0], loc); err != nil {
		return err
	}
	data, err := json.MarshalIndent(loc, "", "  ")
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return writeNew(args[3], data)
}
