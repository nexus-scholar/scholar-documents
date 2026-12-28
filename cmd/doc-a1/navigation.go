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

type navigationReport struct {
	documents.PageNavigation
	Status string
	Error  string
}

func navigate(args []string, out io.Writer) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	var r navigationReport
	emit := func(status string, err error) error {
		r.Status = status
		if err != nil {
			r.Error = err.Error()
		}
		if e := json.NewEncoder(out).Encode(r); e != nil {
			return e
		}
		return err
	}
	if len(args) != 2 && len(args) != 5 {
		return emit("error", errors.New("usage: doc-a1 navigate <pdf> <page> [line|figure <position> <new-locator.json>]"))
	}
	page, err := strconv.Atoi(args[1])
	if err != nil || page < 1 {
		return emit("error", errors.New("invalid physical page"))
	}
	d, err := documents.Open(args[0])
	if err != nil {
		return emit("error", err)
	}
	defer d.Close()
	r.PageNavigation, err = d.NavigatePage(ctx, page)
	if errors.Is(err, documents.ErrPartial) {
		return emit("partial", err)
	}
	if err != nil {
		return emit("error", err)
	}
	if len(args) == 5 {
		n, err := strconv.Atoi(args[3])
		if err != nil || n < 1 {
			return emit("error", errors.New("invalid item position"))
		}
		var loc any
		switch {
		case args[2] == "line" && n <= len(r.Lines):
			loc = r.Lines[n-1].Source
		case args[2] == "figure" && n <= len(r.Figures):
			loc = r.Figures[n-1].Source
		default:
			return emit("error", errors.New("navigation item unavailable"))
		}
		data, err := json.MarshalIndent(loc, "", "  ")
		if err != nil {
			return emit("error", err)
		}
		if err := ctx.Err(); err != nil {
			return emit("error", err)
		}
		if err := writeNew(args[4], data); err != nil {
			return emit("error", err)
		}
	}
	if len(r.Order) == 0 {
		return emit("abstained", nil)
	}
	return emit("suggested", nil)
}
