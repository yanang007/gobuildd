package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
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

// envWithGoVersion returns the current environment without GoVersionEnv,
// plus GoVersionEnv=v when v is not empty.
func envWithGoVersion(v string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, ptoolexec.GoVersionEnv+"=") {
			env = append(env, kv)
		}
	}
	if v != "" {
		env = append(env, ptoolexec.GoVersionEnv+"="+v)
	}
	return env
}

// TestMainExpandsResponseFiles builds gobuildd and checks that the main
// entry expands "@file" before dispatch, fails on an unreadable one, and,
// without GoVersionEnv, fails on a file whose format cannot be detected.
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
	// "version" decodes the same in both formats, so any Go version that
	// ForGoVersion parses selects a format that reads it.
	goVersion := runtime.Version()

	good := filepath.Join(dir, "good.rsp")
	if err := os.WriteFile(good, []byte("version\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "@"+good)
	cmd.Env = envWithGoVersion(goVersion)
	out, err := cmd.Output()
	if err != nil || string(out) != "gobuildd dev\n" {
		t.Errorf("%s=%s gobuildd @%s = %q, %v; want %q", ptoolexec.GoVersionEnv, goVersion, good, out, err, "gobuildd dev\n")
	}

	var ee *exec.ExitError

	missing := filepath.Join(dir, "missing.rsp")
	cmd = exec.Command(bin, "@"+missing)
	cmd.Env = envWithGoVersion(goVersion)
	out, err = cmd.CombinedOutput()
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Errorf("gobuildd @%s: %v, want exit code 1", missing, err)
	}
	if !strings.Contains(string(out), "gobuildd: toolexec: read response file") {
		t.Errorf("gobuildd @%s printed %q, want a read response file error", missing, out)
	}

	// Without GoVersionEnv the format is detected. "version" names no
	// existing file, so neither format's Sniff succeeds and Detect fails
	// with an error that names GoVersionEnv (#159).
	cmd = exec.Command(bin, "@"+good)
	cmd.Env = envWithGoVersion("")
	out, err = cmd.CombinedOutput()
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Errorf("gobuildd @%s without %s: %v, want exit code 1", good, ptoolexec.GoVersionEnv, err)
	}
	if !strings.Contains(string(out), ptoolexec.GoVersionEnv) {
		t.Errorf("gobuildd @%s without %s printed %q, want an error naming %s", good, ptoolexec.GoVersionEnv, out, ptoolexec.GoVersionEnv)
	}
}
