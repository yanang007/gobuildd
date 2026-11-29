package dispatch_test

import (
	"bytes"
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/native"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

func TestCompilerArchiveAndErrorParity(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "x.go")
	cfg := filepath.Join(dir, "importcfg")
	out := filepath.Join(dir, "pkg.a")
	if err := os.WriteFile(cfg, []byte("# import config\n"), 0600); err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	if runtime.GOOS != "windows" {
		alias := filepath.Join(t.TempDir(), "executor")
		if err := os.Symlink(scratch, alias); err != nil {
			t.Fatal(err)
		}
		scratch = alias
	}
	h, err := native.New(t.TempDir(), scratch, []string{runtime.GOROOT()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	tool := filepath.Join(runtime.GOROOT(), "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH, "compile")
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	for _, s := range []string{"package x\nfunc F() int {return 42}\n", "package x\nfunc F() int {return unknown}\n"} {
		if err := os.WriteFile(src, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		ev := toolexec.Parse([]string{tool, "-o", out, "-p", "demo", "-trimpath", dir + "=>demo", "-buildid", "xy/xy", "-importcfg", cfg, "-pack", src}, "demo")
		cmd := exec.Command(tool, ev.Args...)
		local, localErr := cmd.CombinedOutput()
		var localArc []byte
		if localErr == nil {
			localArc, err = os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(out); err != nil {
				t.Fatal(err)
			}
		}
		var stdout, stderr bytes.Buffer
		code, err := dispatch.Try(context.Background(), ev, []string{"GOBUILDD_URL=" + srv.URL}, &stdout, &stderr)
		if err != nil {
			t.Fatal(err)
		}
		if localErr == nil {
			if code != 0 {
				t.Fatal(code, stdout.String(), stderr.String())
			}
			got, e := os.ReadFile(out)
			if e != nil || !bytes.Equal(got, localArc) {
				t.Errorf("different archives: %d, %d (%v)", len(got), len(localArc), e)
			}
		} else if code != cmd.ProcessState.ExitCode() || string(local) != stdout.String()+stderr.String() {
			t.Errorf("local %d %q, remote %d %q %q", cmd.ProcessState.ExitCode(), local, code, stdout.String(), stderr.String())
		}
	}
}
