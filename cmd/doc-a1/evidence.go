//go:build windows

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/signal"
	"strconv"

	documents "github.com/nexus-scholar/scholar-documents"
)

func evidenceCommand(args []string, out io.Writer) error {
	f := flag.NewFlagSet("evidence", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	nfc := f.Bool("nfc", false, "compare canonical segments")
	block := f.Bool("block", false, "recognize one uniform text block")
	exe := f.String("ocr", "", "absolute Tesseract 5 executable")
	data := f.String("data", "", "absolute model directory")
	lang := f.String("lang", "", "ordered language list")
	hit := f.String("hit", "", "one-based hit")
	save := f.String("save", "", "new locator")
	usage := errors.New("usage: doc-a1 evidence [-nfc] [-ocr exe -data dir -lang ara+fra+eng [-block]] [-hit N -save new.json] <pdf> <page> [literal]")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return usage
		}
		return err
	}
	if f.NArg() < 2 || f.NArg() > 3 {
		return usage
	}
	var opts documents.EvidenceOptions
	opts.NFC = *nfc
	selected := 0
	var err error
	requested := false
	export := false
	f.Visit(func(v *flag.Flag) {
		switch v.Name {
		case "ocr", "lang", "data", "block":
			requested = true
		case "hit", "save":
			export = true
		}
	})
	if requested {
		opts.OCR = &documents.TesseractOptions{Executable: *exe, DataDir: *data, Languages: *lang, SingleBlock: *block}
	}
	if export {
		selected, err = strconv.Atoi(*hit)
		if err != nil || selected < 1 || *save == "" || f.Arg(2) == "" {
			return usage
		}
	}
	page, err := strconv.Atoi(f.Arg(1))
	if err != nil || page < 1 {
		return usage
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	d, err := documents.Open(f.Arg(0))
	if err != nil {
		return err
	}
	defer d.Close()
	r, err := d.InspectEvidence(ctx, page, f.Arg(2), opts)
	if err != nil && !errors.Is(err, documents.ErrPartial) {
		return err
	}
	if e := json.NewEncoder(out).Encode(r); e != nil {
		return e
	}
	if err != nil || !export {
		return err
	}
	if selected > len(r.Hits) {
		return errors.New("requested evidence hit unavailable")
	}
	h := r.Hits[selected-1]
	// Reporting may have blocked while the source changed. Recheck the
	// selection against the file and the default output resolution before saving.
	if err = ctx.Err(); err != nil {
		return err
	}
	var loc any
	if h.Layer == "ocr" {
		prediction, e := r.OCRLocator(selected)
		if e != nil {
			return e
		}
		if _, e = d.RenderOCRAtWidth(prediction, 1600); e != nil {
			return e
		}
		loc = prediction
	} else {
		if _, err = d.RenderHighlight(*h.Source); err != nil {
			return err
		}
		loc = h.Source
	}
	b, err := json.Marshal(loc)
	if err != nil {
		return err
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	return writeNew(*save, b)
}

func reopenOCR(args []string) error {
	usage := errors.New("usage: doc-a1 reopen-ocr <pdf> <prediction.json> <new.png> [width]")
	if len(args) != 3 && len(args) != 4 {
		return usage
	}
	width := 1600
	if len(args) == 4 {
		var err error
		width, err = strconv.Atoi(args[3])
		if err != nil {
			return usage
		}
	}
	b, err := readLocator(args[1])
	if err != nil {
		return err
	}
	var loc documents.OCRLocator
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&loc); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return errors.New("unexpected OCR locator data")
	}
	d, err := documents.Open(args[0])
	if err != nil {
		return err
	}
	defer d.Close()
	im, err := d.RenderOCRAtWidth(loc, width)
	if err != nil {
		return err
	}
	fmt.Fprintln(os.Stderr, "Unverified OCR prediction. Inspect the original page.")
	var buf bytes.Buffer
	if err := png.Encode(&buf, im); err != nil {
		return err
	}
	return writeNew(args[2], buf.Bytes())
}
