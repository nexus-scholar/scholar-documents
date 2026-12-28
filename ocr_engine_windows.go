//go:build windows

package documents

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// TesseractOptions requires a trusted, already provisioned local installation.
// Languages is an ordered list such as "ara+fra+eng". No PATH lookup.
type TesseractOptions struct {
	Executable, DataDir, Languages string
	// SingleBlock assumes one uniform text block instead of automatic segmentation.
	SingleBlock bool
}

type OCRProfile struct {
	Engine, Version, Languages string
	SingleBlock                bool
	EngineDigest               [32]byte
	ModelDigests               [][32]byte
	Width, Height              int
}

func ocrLanguages(s string) ([]string, error) {
	var languages []string
	for _, name := range strings.Split(s, "+") {
		if (name != "ara" && name != "fra" && name != "eng") || slices.Contains(languages, name) {
			return nil, errors.New("expected distinct ara, fra or eng OCR languages joined by +")
		}
		languages = append(languages, name)
	}
	return languages, nil
}

func (o TesseractOptions) profile() (OCRProfile, error) {
	var p OCRProfile
	langs, err := ocrLanguages(o.Languages)
	if err != nil {
		return p, err
	}
	for _, path := range []string{o.Executable, o.DataDir} {
		if !filepath.IsAbs(path) || strings.HasPrefix(filepath.VolumeName(path), "\\\\") {
			return p, errors.New("OCR requires absolute local paths")
		}
	}
	if !strings.EqualFold(filepath.Ext(o.Executable), ".exe") {
		return p, errors.New("expected a local Tesseract executable")
	}
	p.Engine, p.Languages = "Tesseract", o.Languages
	p.EngineDigest, err = hashSource(o.Executable)
	if err != nil {
		return p, errors.New("OCR executable unavailable")
	}
	for _, lang := range langs {
		digest, err := hashSource(filepath.Join(o.DataDir, lang+".traineddata"))
		if err != nil {
			return p, fmt.Errorf("missing or unreadable %s OCR model", lang)
		}
		p.ModelDigests = append(p.ModelDigests, digest)
	}
	return p, nil
}

type boundedOutput struct {
	buf   bytes.Buffer
	limit int
}

func (b *boundedOutput) Write(chunk []byte) (int, error) {
	if len(chunk) > b.limit-b.buf.Len() {
		return 0, errors.New("OCR output exceeds limit")
	}
	return b.buf.Write(chunk)
}

func (o TesseractOptions) run(ctx context.Context, input []byte, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, o.Executable, args...)
	cmd.Dir = filepath.Dir(o.Executable)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = []string{"SystemRoot=" + os.Getenv("SystemRoot"), "OMP_THREAD_LIMIT=1"}
	cmd.Stdin = bytes.NewReader(input)
	stdout, stderr := boundedOutput{limit: 4 << 20}, boundedOutput{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 2 * time.Second
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err != nil {
		return nil, errors.New("local OCR process failed or exceeded output limits")
	}
	// Tesseract can continue with a subset of the requested languages.
	diagnostics := strings.ToLower(stderr.buf.String())
	for _, s := range []string{"failed loading", "error opening", "couldn't load", "failed to load", "not found", "failed to initialize"} {
		if strings.Contains(diagnostics, s) {
			return nil, errors.New("OCR could not load all requested languages")
		}
	}
	return stdout.buf.Bytes(), nil
}

func (o TesseractOptions) transcribe(ctx context.Context, input []byte) (OCRProfile, []byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	profile, err := o.profile()
	if err != nil {
		return OCRProfile{}, nil, err
	}
	version, err := o.run(ctx, nil, "--version")
	if err != nil {
		return OCRProfile{}, nil, err
	}
	line, _, _ := strings.Cut(string(version), "\n")
	profile.Version = strings.TrimSpace(line)
	if !strings.HasPrefix(profile.Version, "tesseract 5.") && !strings.HasPrefix(profile.Version, "tesseract v5.") || len(profile.Version) > 128 {
		return OCRProfile{}, nil, errors.New("expected Tesseract 5")
	}
	profile.SingleBlock = o.SingleBlock
	mode := "3"
	if o.SingleBlock {
		mode = "6"
	}
	output, err := o.run(ctx, input, "stdin", "stdout", "--tessdata-dir", o.DataDir, "-l", o.Languages, "--psm", mode, "-c", "tessedit_create_tsv=1")
	if err != nil {
		return OCRProfile{}, nil, err
	}
	after, err := o.profile()
	if err != nil || after.EngineDigest != profile.EngineDigest || !slices.Equal(after.ModelDigests, profile.ModelDigests) {
		return OCRProfile{}, nil, errors.New("OCR executable or model changed")
	}
	return profile, output, nil
}
