//go:build windows

package documents

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Exercise the built CLI rather than a test binary. Every operation starts a
// new process with an empty profile and no OCR or developer environment.
// This checks local dependencies, not OS-enforced network isolation.
func TestPortableResearchWorkflow(t *testing.T) {
	binary := os.Getenv("DOC_TEST_CLI")
	if binary == "" {
		t.Skip("set DOC_TEST_CLI to the built doc-a1.exe")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "Research Ω")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	read := func(path string) []byte {
		t.Helper()
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	write := func(path string, b []byte) {
		t.Helper()
		if err := os.WriteFile(path, b, 0600); err != nil {
			t.Fatal(err)
		}
	}
	tool := filepath.Join(dir, "doc-a1.exe")
	write(tool, read(binary))
	paper := filepath.Join(root, "Étude 1.pdf")
	alias := filepath.Join(root, "نسخة.pdf")
	data := citationPDF(citationLines("We measured a response [2].", "We measured a response [2] and compared it with controls [1]."), citationLines("References", citationFirst, citationSecond, "Journal of Examples, volume 2."))
	write(paper, data)
	write(alias, data)
	invoke := func(code int, args ...string) []byte {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, tool, args...)
		cmd.Dir = root
		sys := os.Getenv("SystemRoot")
		cmd.Env = []string{"SystemRoot=" + sys, "WINDIR=" + sys, "PATH=" + filepath.Join(sys, "System32"), "TEMP=" + root, "TMP=" + root, "USERPROFILE=" + root}
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != code || code != 0 && stderr.Len() == 0 {
			t.Fatalf("%s expected exit %d: %v %s", args[0], code, err, stderr.String())
		}
		return out
	}
	absent := func(name string) {
		t.Helper()
		if _, err := os.Stat(filepath.Join(root, name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected output %s: %v", name, err)
		}
	}
	const phrase = "measured a response"
	invoke(1, "select", paper, phrase, "second.json")
	absent("second.json")
	write(filepath.Join(dir, "pdfium.dll"), read(os.Getenv("SCHOLAR_PDFIUM_DLL")))
	invoke(0, "select", paper, phrase, "second.json")
	var group CollectionResult
	if err := json.Unmarshal(invoke(0, "collection", "-save", "alias.json", "-file", "2", "-match", "2", phrase, paper, alias), &group); err != nil || !group.Complete || len(group.Documents) != 1 || len(group.Files) != 2 || len(group.Documents[0].Matches) != 2 {
		t.Fatal("collection", err)
	}
	var ranked RankedResult
	if err := json.Unmarshal(invoke(0, "rank", "-save", "rank.json", "measured response", paper), &ranked); err != nil || !ranked.Complete || len(ranked.Results) == 0 || ranked.Results[0].Page != 1 {
		t.Fatal("ranking", err)
	}
	var inspected EvidenceReport
	if err := json.Unmarshal(invoke(0, "evidence", "-save", "native.json", "-hit", "2", paper, "1", phrase), &inspected); err != nil || !inspected.Complete || inspected.OCR.Status != "disabled" || len(inspected.Hits) != 2 {
		t.Fatal("inspect", err)
	}
	var citations CitationReport
	if err := json.Unmarshal(invoke(0, "citations", paper, "mention", "2", "marker.json"), &citations); err != nil || !citations.Complete || len(citations.Mentions) < 2 || citations.Mentions[1].Reference != 2 {
		t.Fatal("citation", err)
	}
	invoke(0, "citations", paper, "reference", "2", "entry.json")
	for _, name := range []string{"second", "alias", "rank", "native", "marker", "entry"} {
		var loc Locator
		if err := json.Unmarshal(read(filepath.Join(root, name+".json")), &loc); err != nil {
			t.Fatal(err)
		}
		page := 1
		if name == "entry" {
			page = 2
		}
		if loc.Page != page || loc.Digest != sha256.Sum256(data) {
			t.Fatal("wrong source", name)
		}
		if (name == "second" || name == "alias" || name == "native") && loc.Region != group.Documents[0].Matches[1].Region {
			t.Fatal("wrong occurrence", name)
		}
		invoke(0, "reopen", alias, name+".json", name+".png")
		if _, err := png.Decode(bytes.NewReader(read(filepath.Join(root, name+".png")))); err != nil {
			t.Fatal(name, err)
		}
	}
	missing := filepath.Join(root, "missing.pdf")
	var partial CollectionResult
	if err := json.Unmarshal(invoke(1, "collection", "-save", "bad.json", phrase, paper, missing), &partial); err != nil || partial.Complete || len(partial.Documents) != 1 {
		t.Fatal("partial search", err)
	}
	absent("bad.json")
	write(missing, data)
	invoke(0, "collection", "-save", "retry.json", phrase, missing)
	write(paper, append(data, ' '))
	invoke(1, "reopen", paper, "second.json", "stale.png")
	absent("stale.png")
	invoke(0, "reopen", alias, "second.json", "recovered.png")
	if !bytes.Equal(read(alias), data) {
		t.Fatal("unchanged alias was modified")
	}
}
