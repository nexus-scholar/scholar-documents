//go:build windows

package documents

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// A copied test executable and DLL exercise the same executable-directory
// discovery as the command, in a fresh process with a restricted environment.
func TestAdjacentDLLInFreshProcess(t *testing.T) {
	if mode := os.Getenv("DOC_A1_PORTABLE_MODE"); mode != "" {
		doc, err := Open(os.Getenv("DOC_A1_PORTABLE_PDF"))
		if mode == "missing" || mode == "relative" {
			if err == nil || !strings.Contains(err.Error(), "PDFium unavailable") {
				t.Fatalf("missing DLL: %v", err)
			}
			if mode == "relative" && !strings.Contains(err.Error(), "absolute") {
				t.Fatalf("relative override: %v", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		defer doc.Close()
		r, err := doc.Search("stable result 42.75 mg")
		if err != nil || len(r.Matches) != 2 {
			t.Fatalf("search: %v", err)
		}
		if _, err = doc.RenderHighlight(r.Matches[1]); err != nil {
			t.Fatal(err)
		}
		return
	}
	dll := os.Getenv("SCHOLAR_PDFIUM_DLL")
	if dll == "" {
		t.Skip("native PDFium DLL unavailable")
	}
	parent := t.TempDir()
	dir := filepath.Join(parent, "portable Ω space")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	copyExe := filepath.Join(dir, "portable-test.exe")
	if err = os.WriteFile(copyExe, binary, 0700); err != nil {
		t.Fatal(err)
	}
	pdf := filepath.Join(dir, "fixture Ω.pdf")
	if err = os.WriteFile(pdf, fixturePDF(), 0600); err != nil {
		t.Fatal(err)
	}
	run := func(mode string) {
		t.Helper()
		cmd := exec.Command(copyExe, "-test.run=^TestAdjacentDLLInFreshProcess$")
		sys := os.Getenv("SystemRoot")
		cmd.Env = []string{"SystemRoot=" + sys, "WINDIR=" + sys, "PATH=" + filepath.Join(sys, "System32"), "TEMP=" + dir, "TMP=" + dir, "USERPROFILE=" + dir, "HF_HUB_OFFLINE=1", "TRANSFORMERS_OFFLINE=1", "DOC_A1_PORTABLE_MODE=" + mode, "DOC_A1_PORTABLE_PDF=" + pdf}
		if mode == "override" {
			cmd.Env = append(cmd.Env, "SCHOLAR_PDFIUM_DLL="+dll)
		}
		if mode == "relative" {
			cmd.Env = append(cmd.Env, "SCHOLAR_PDFIUM_DLL=pdfium.dll")
		}
		if out, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("portable %s: %v\n%s", mode, e, out)
		}
	}
	run("missing")
	run("override")
	data, err := os.ReadFile(dll)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "pdfium.dll"), data, 0600); err != nil {
		t.Fatal(err)
	}
	run("relative")
	run("ok")
}
