package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestToolHint(t *testing.T) {
	const want = `started as compile without a subcommand; use -toolexec="gobuildd toolexec"`
	cases := map[string]string{
		"bogus":   "",
		"compile": "",
		"/usr/lib/go/pkg/tool/linux_amd64/compile": want,
	}
	if runtime.GOOS == "windows" {
		cases[`C:\go\pkg\tool\windows_amd64\compile.exe`] = want
	}
	for name, w := range cases {
		if got := toolHint(name); got != w {
			t.Errorf("toolHint(%q) = %q, want %q", name, got, w)
		}
	}
}

// TestMainExpandsResponseFiles builds gobuildd and checks that the main
// entry expands "@file" before dispatch and fails on an unreadable one.
func TestMainExpandsResponseFiles(t *testing.T) {
	if testing.Short() {
		t.Skip("builds gobuildd")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "gobuildd")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}

	good := filepath.Join(dir, "good.rsp")
	if err := os.WriteFile(good, []byte("version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(bin, "@"+good).Output()
	if err != nil || string(out) != "gobuildd dev\n" {
		t.Errorf("gobuildd @%s = %q, %v; want %q", good, out, err, "gobuildd dev\n")
	}

	missing := filepath.Join(dir, "missing.rsp")
	out, err = exec.Command(bin, "@"+missing).CombinedOutput()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Errorf("gobuildd @%s: %v, want exit code 1", missing, err)
	}
	if !strings.Contains(string(out), "gobuildd: toolexec: read response file") {
		t.Errorf("gobuildd @%s printed %q, want a read response file error", missing, out)
	}
}
