package dispatch

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/diagnostics"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// recSpan is a recording span that keeps its attributes.
type recSpan struct {
	noop.Span
	attrs map[attribute.Key]attribute.Value
}

func (s *recSpan) IsRecording() bool { return true }

func (s *recSpan) SetAttributes(kv ...attribute.KeyValue) {
	if s.attrs == nil {
		s.attrs = map[attribute.Key]attribute.Value{}
	}
	for _, a := range kv {
		s.attrs[a.Key] = a.Value
	}
}

// intercepted is what one run of the interceptor did.
type intercepted struct {
	res            toolexec.Result
	next           bool // next ran, i.e. the tool compiled locally
	stdout, stderr string
	decision       string // Attr on the span in ctx
}

func all(string) bool { return true }

// platformEnv is the target platform go build sets for its tools.
var platformEnv = []string{"GOOS=linux", "GOARCH=amd64"}

// intercept runs d's interceptor on the compile go runs with args for
// package pkg, in platformEnv, inside a recording span. next exits 9.
func intercept(d *Dispatcher, args []string, pkg string) intercepted {
	return interceptEnv(d, args, pkg, platformEnv)
}

// interceptEnv is intercept with the tool environment env.
func interceptEnv(d *Dispatcher, args []string, pkg string, env []string) intercepted {
	if d.version == nil {
		d.version = func(string, []string) (string, error) { return "compile version go1.25.12", nil }
	}
	span := &recSpan{}
	ctx := trace.ContextWithSpan(context.Background(), span)
	var stdout, stderr bytes.Buffer
	inv := toolexec.NewInvocation(toolexec.Parse(append([]string{"compile"}, args...), pkg), env, "", nil, &stdout, &stderr)
	var got intercepted
	got.res = d.Interceptor()(ctx, inv, func(context.Context, *toolexec.Invocation) toolexec.Result {
		got.next = true
		return toolexec.Result{ExitCode: 9}
	})
	got.stdout, got.stderr = stdout.String(), stderr.String()
	got.decision = span.attrs[Attr].AsString()
	return got
}

func TestInterceptorKeepsTheRemoteRun(t *testing.T) {
	args, src, work := layout(t)
	var recorded []Blob
	var reported []Outcome
	d := New(Options{
		Executor: fakeExec{executor.Result{
			Outputs: map[string][]byte{"out/_pkg_.a": []byte("archive")},
			Stderr:  []byte("src/0/a.go:1: note\n"),
		}},
		Select: all,
		Record: func(_ executor.Action, blobs []Blob, _ executor.Result) error {
			recorded = blobs
			return nil
		},
		Report: func(o Outcome) { reported = append(reported, o) },
	})
	got := intercept(d, args, "example.com/p")
	if got.next || got.res.ExitCode != 0 || got.res.Err != nil {
		t.Fatalf("next ran %v, result %+v: want the remote run kept", got.next, got.res)
	}
	if got.decision != "remote" {
		t.Errorf("%s = %q, want remote", Attr, got.decision)
	}
	if b, err := os.ReadFile(filepath.Join(work, "_pkg_.a")); err != nil || string(b) != "archive" {
		t.Errorf("output = %q, %v; want the remote archive", b, err)
	}
	if want := filepath.Join(src, "a.go") + ":1: note\n"; got.stderr != want {
		t.Errorf("stderr = %q, want the compile's own output with local paths %q", got.stderr, want)
	}
	if len(recorded) == 0 {
		t.Error("a remote run was not recorded")
	}
	if len(reported) != 1 || !reported[0].Handled {
		t.Errorf("reported %+v, want one handled outcome", reported)
	}
}

func TestInterceptorKeepsACompileError(t *testing.T) {
	args, _, _ := layout(t)
	d := New(Options{
		Executor: fakeExec{executor.Result{Status: executor.StatusCompileError, ExitCode: 2, Stderr: []byte("bad\n")}},
		Select:   all,
	})
	got := intercept(d, args, "example.com/p")
	if got.next || got.res.ExitCode != 2 || got.stderr != "bad\n" || got.decision != "remote" {
		t.Errorf("got %+v, want the remote compile error kept", got)
	}
}

func TestInterceptorFallsBackThroughNext(t *testing.T) {
	args, _, _ := layout(t)
	noRecord := func(executor.Action, []Blob, executor.Result) error {
		t.Error("recorded an action that fell back")
		return nil
	}
	for _, c := range []struct {
		name string
		d    *Dispatcher
		want string
	}{
		{"not selected", New(Options{Executor: fakeExec{}, Select: func(p string) bool { return p == "other" }}), "local"},
		{"no selection", New(Options{Executor: fakeExec{}}), "local"},
		{"no executor", New(Options{Select: all}), "fallback:no_url"},
		{"server fallback", New(Options{
			Executor: fakeExec{executor.Result{Status: executor.StatusExecFailed, Fallback: true}},
			Select:   all,
			Record:   noRecord,
		}), "fallback:exec_failed"},
	} {
		got := intercept(c.d, args, "example.com/p")
		if !got.next || got.res.ExitCode != 9 || got.stdout != "" || got.stderr != "" || got.decision != c.want {
			t.Errorf("%s: got %+v, want next with decision %q and no output", c.name, got, c.want)
		}
	}
}

// TestInterceptorRefusesWithoutPlatform checks that a compile whose
// environment lacks GOOS or GOARCH runs locally, since the executor would
// otherwise build for its own host.
func TestInterceptorRefusesWithoutPlatform(t *testing.T) {
	args, _, _ := layout(t)
	for _, env := range [][]string{nil, {"GOOS=linux"}, {"GOARCH=amd64"}, {"GOOS=", "GOARCH=amd64"}} {
		d := New(Options{Executor: fakeExec{}, Select: all})
		got := interceptEnv(d, args, "example.com/p", env)
		if !got.next || got.res.ExitCode != 9 || got.decision != "fallback:no_platform" {
			t.Errorf("env %q: got %+v, want next with decision fallback:no_platform", env, got)
		}
	}
}

// TestInterceptorReadsTheCachedCompileParse checks that dispatch plans from
// the compile view other interceptors already parsed. Compile caches the
// parse error, so a second parse would show up as a different error value.
func TestInterceptorReadsTheCachedCompileParse(t *testing.T) {
	var warnings bytes.Buffer
	defer diagnostics.Install(&warnings, "")()
	var outerErr error
	outer := func(ctx context.Context, inv *toolexec.Invocation, next toolexec.Handler) toolexec.Result {
		ev := inv.Event()
		_, outerErr = ev.Compile()
		return next(ctx, inv)
	}
	var reported Outcome
	d := New(Options{Executor: fakeExec{}, Select: all, Report: func(o Outcome) { reported = o }})
	args := []string{"compile", "-newflag", "-o", "x.a", "-p", "p", "a.go"}
	inv := toolexec.NewInvocation(toolexec.Parse(args, "p"), nil, "", nil, &bytes.Buffer{}, &bytes.Buffer{})
	local := func(context.Context, *toolexec.Invocation) toolexec.Result { return toolexec.Result{ExitCode: 9} }
	if res := toolexec.Chain(local, outer, d.Interceptor())(context.Background(), inv); res.ExitCode != 9 {
		t.Fatalf("result %+v, want the local fallback", res)
	}
	if outerErr == nil || reported.Err != outerErr {
		t.Errorf("dispatch error %p (%v), outer %p (%v): want the same unknown-flag error, parsed once", reported.Err, reported.Err, outerErr, outerErr)
	}
	if got := reported.Decision(); got != "fallback:unknown_flag:-newflag" {
		t.Errorf("decision = %q", got)
	}
	if bytes.Count(warnings.Bytes(), []byte("level=WARN")) != 1 || !bytes.Contains(warnings.Bytes(), []byte("decision=fallback:unknown_flag")) {
		t.Errorf("want one fallback warning, got %q", warnings.String())
	}
}
