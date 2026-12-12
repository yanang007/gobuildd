package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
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

// Use the built binary as the tool too, so its output identifies what ran.
func TestToolexecResponseFile(t *testing.T) {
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

	argv, cleanup, err := toolexec.WriteResponseFile(toolexec.LineFormat, []string{"compile", bin, "version"})
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	alias := filepath.Join(dir, "compile")
	if runtime.GOOS == "windows" {
		alias += ".exe"
	}
	for _, args := range [][]string{
		{bin, "toolexec", argv[1]},
		{alias, bin, "version"},
		{alias, argv[1]},
	} {
		cmd := exec.Command(bin, args[1:]...)
		cmd.Args[0] = args[0]
		cmd.Env = append(os.Environ(), toolexec.GoVersionEnv+"=go1.26")
		if out, err := cmd.CombinedOutput(); err != nil || string(out) != "gobuildd dev\n" {
			t.Errorf("%v: %q, %v", cmd.Args, out, err)
		}
	}
}
