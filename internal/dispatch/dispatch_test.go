package dispatch

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/tool"
)

// fakeExec answers every Execute with res and has every blob.
type fakeExec struct{ res executor.Result }

func (f fakeExec) Execute(context.Context, executor.Action) (executor.Result, error) {
	return f.res, nil
}

func (fakeExec) Missing(context.Context, []executor.Digest) ([]executor.Digest, error) {
	return nil, nil
}
func (fakeExec) Upload(context.Context, executor.Digest, io.Reader) error { return nil }

func TestDispatchInterceptorPassesPermittedFallbackToNativeOnce(t *testing.T) {
	args, _, _ := layout(t)
	env := []string{PackagesEnv + "=.", "TOOLEXEC_IMPORTPATH=example.com/p", "GOBUILDD_EXEC_URL=http://executor.invalid"}
	cfg, ok, err := ConfigFromEnv(env)
	if !ok || err != nil {
		t.Fatal(ok, err)
	}
	remote := executor.Result{Status: executor.StatusExecFailed, Fallback: true, Stderr: []byte("remote failure")}
	d := &Dispatcher{cfg: cfg, exec: fakeExec{remote}}
	terminal := func(_ context.Context, inv tool.Invocation) tool.Result {
		fmt.Fprint(inv.Stderr, "native error")
		return tool.Result{ExitCode: 23}
	}
	run := tool.Chain(terminal, d.Interceptor(io.Discard, filepath.Join(t.TempDir(), "spool")))
	compile := filepath.Join(runtime.GOROOT(), "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH, "compile")
	var stderr bytes.Buffer
	res := run(t.Context(), tool.Invocation{Args: append([]string{compile}, args...), Env: env, Stdout: io.Discard, Stderr: &stderr})
	if stderr.String() != "native error" || res.ExitCode != 23 || res.Dispatch != "fallback:exec_failed" {
		t.Fatalf("stderr %q, result %+v", stderr.String(), res)
	}
}

func TestRunObeysServerFallback(t *testing.T) {
	args, _, _ := layout(t)
	for _, c := range []struct {
		res      executor.Result
		fallback bool
	}{
		{executor.Result{Status: executor.StatusExecFailed, Fallback: true}, true},
		{executor.Result{Status: executor.StatusRejectedResources, Fallback: true}, true},
		{executor.Result{Status: executor.StatusQueueTimeout, Fallback: true}, true},
		{executor.Result{Status: executor.StatusNoToolchain, Fallback: true}, true},
		{executor.Result{Status: executor.StatusCompileError, ExitCode: 2, Stderr: []byte("src/0/a.go:1: bad\n")}, false},
	} {
		p, err := plan(args)
		if err != nil {
			t.Fatal(err)
		}
		d := &Dispatcher{exec: fakeExec{c.res}}
		res, err := d.run(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		out := d.finish(p, res, &stdout, &stderr)
		if out.Handled == c.fallback {
			t.Errorf("%s: handled=%v, want fallback=%v", c.res.Status, out.Handled, c.fallback)
		}
		if c.fallback && (stdout.Len() > 0 || stderr.Len() > 0) {
			t.Errorf("%s: a fallback wrote to the tool's output", c.res.Status)
		}
		if !c.fallback && (out.ExitCode != 2 || !bytes.Contains(stderr.Bytes(), []byte("a.go:1: bad"))) {
			t.Errorf("compile_error: exit %d stderr %q", out.ExitCode, stderr.String())
		}
	}
}

func TestConfigFromEnvDispatchPackages(t *testing.T) {
	cfg, enabled, err := ConfigFromEnv([]string{PackagesEnv + "= !^example/skip$, ^example/"})
	if err != nil || !enabled {
		t.Fatalf("enabled = %t, err = %v", enabled, err)
	}
	for _, tc := range []struct {
		pkg      string
		rule     string
		negative bool
	}{
		{"example/skip", "!^example/skip$", true},
		{"example/build", "^example/", false},
	} {
		i, ok := cfg.Packages.Match(tc.pkg)
		if !ok || cfg.Packages[i].Raw != tc.rule || cfg.Packages[i].Neg != tc.negative {
			t.Errorf("match for %q: index %d, ok %t, want rule %q", tc.pkg, i, ok, tc.rule)
		}
	}
}

func TestConfigFromEnvDisabledDispatch(t *testing.T) {
	for _, value := range []string{"", " ", "none", " , "} {
		env := []string{PackagesEnv + "=" + value, "GOBUILDD_DISPATCH_TIMEOUT=invalid"}
		if _, enabled, err := ConfigFromEnv(env); enabled || err != nil {
			t.Errorf("packages %q: enabled = %t, err = %v", value, enabled, err)
		}
	}
}

func TestConfigFromEnvInvalidDispatchPackage(t *testing.T) {
	_, _, err := ConfigFromEnv([]string{PackagesEnv + "=^example/,![bad"})
	if err == nil || !strings.Contains(err.Error(), PackagesEnv) || !strings.Contains(err.Error(), "![bad") {
		t.Errorf("err = %v, want %s and ![bad", err, PackagesEnv)
	}
}
