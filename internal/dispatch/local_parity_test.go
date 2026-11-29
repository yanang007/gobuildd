package dispatch_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yanang007/gobuildd/executor"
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
	var legacy atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if legacy.Load() {
			r.Header.Del(executor.DiagnosticBlobsHeader)
		}
		h.ServeHTTP(w, r)
	}))
	defer srv.Close()
	tool := filepath.Join(runtime.GOROOT(), "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH, "compile")
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	rooted := filepath.Join(runtime.GOROOT(), "src", "runtime", "fake.go")
	for _, s := range []string{
		"package x\nfunc F() int {return 42}\n",
		"package x\nfunc F() int {return unknown}\n",
		"package x\n//line " + rooted + ":1\nfunc F() int {return 42}\n",
		"package x\n//line " + filepath.ToSlash(rooted) + ":1\nfunc F() int {return 42}\n",
		"package x\nvar F int = \"src/0/x.go:\"\n",
		"package x\nvar F int = \"" + strings.Repeat("x", 2<<20) + "\"\n",
		"package x\n/*" + strings.Repeat("x", 2<<20) + "*/\n" +
			"const S = `//line fake;name.go:1\n/*line fake;name.go:2*/`\n" +
			"/*line " + rooted + ":123*/func F() int {return 42}\n",
	} {
		if err := os.WriteFile(src, []byte(s), 0600); err != nil {
			t.Fatal(err)
		}
		ev := toolexec.Parse([]string{tool, "-o", out, "-p", "demo", "-trimpath", dir + "=>demo", "-buildid", "xy/xy", "-importcfg", cfg, "-pack", src}, "demo")
		cmd := exec.Command(tool, ev.Args...)
		cmd.Env = append(os.Environ(), "GOROOT="+runtime.GOROOT())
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
		code, err := dispatch.Try(context.Background(), ev, []string{"GOROOT=" + runtime.GOROOT(), "GOBUILDD_URL=" + srv.URL}, &stdout, &stderr)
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
			t.Errorf("diagnostics or exit code differ: local %d (%d bytes), remote %d (%d bytes)", cmd.ProcessState.ExitCode(), len(local), code, stdout.Len()+stderr.Len())
		}
		if len(local) > executor.MaxDiagnosticBytes {
			legacy.Store(true)
			stdout.Reset()
			stderr.Reset()
			_, err := dispatch.Try(t.Context(), ev, []string{"GOROOT=" + runtime.GOROOT(), "GOBUILDD_URL=" + srv.URL}, &stdout, &stderr)
			if err == nil || dispatch.Reason(err) != executor.InternalError || stdout.Len()+stderr.Len() != 0 {
				t.Fatalf("legacy client expected clean fallback for oversized diagnostics: %v", err)
			}
			legacy.Store(false)
		}
	}
}

func TestLargeCompileCommandParity(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.WriteFile("importcfg", nil, 0600); err != nil {
		t.Fatal(err)
	}
	tool := filepath.Join(runtime.GOROOT(), "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH, "compile")
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	args := []string{"-o", "out.a", "-p", "large", "-trimpath", dir + "=>large", "-importcfg", "importcfg"}
	for i := range 400 {
		name := fmt.Sprintf("file%03d.go", i)
		if err := os.WriteFile(name, []byte(fmt.Sprintf("package large\nconst X%d = %d\n", i, i)), 0600); err != nil {
			t.Fatal(err)
		}
		args = append(args, name)
	}
	if out, err := exec.Command(tool, args...).CombinedOutput(); err != nil {
		t.Fatalf("local compile: %v %s", err, out)
	}
	want, err := os.ReadFile("out.a")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("out.a"); err != nil {
		t.Fatal(err)
	}
	h, err := native.New(t.TempDir(), t.TempDir(), []string{runtime.GOROOT()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	ev := toolexec.Parse(append([]string{tool}, args...), "large")
	var diagnostics bytes.Buffer
	code, err := dispatch.Try(t.Context(), ev, []string{"GOBUILDD_URL=" + srv.URL}, &diagnostics, &diagnostics)
	if err != nil || code != 0 {
		t.Fatalf("remote compile: %d %v %s", code, err, &diagnostics)
	}
	got, err := os.ReadFile("out.a")
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("archive differs: got %d bytes, want %d (%v)", len(got), len(want), err)
	}
}
