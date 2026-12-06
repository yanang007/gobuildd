package execserver_test

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	toolusage "github.com/yanang007/gobuildd/executor/rusage"
	toolspan "github.com/yanang007/gobuildd/executor/tracing"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

const interceptorPkg = "example.com/p"

type interceptorRig struct {
	runner  *execserver.Runner
	adm     *execserver.Admission
	action  executor.Action
	compile string
}

// newInterceptorRig is newFakeRigOpts over a freshly built fake compile, with
// the action's package, GOARCH and platform set.
func newInterceptorRig(t *testing.T, mode string, opts func(*execserver.RunnerOptions)) interceptorRig {
	t.Helper()
	compile := buildFakeCompile(t)
	fr := newFakeRigOpts(t, compile, mode, `^example\.com/big$=>cpu=3`, opts)
	fr.action.Command = []string{"-o", "out/_pkg_.a", "-p", interceptorPkg, "src/0/p.go"}
	fr.action.Env = []string{"GOARCH=amd64"}
	fr.action.Platform = map[string]string{executor.PropPackage: interceptorPkg}
	return interceptorRig{runner: fr.runner, adm: fr.adm, action: fr.action, compile: compile}
}

func TestRunnerRunsTheProcessStepThroughTheHandler(t *testing.T) {
	var (
		ev       toolexec.Event
		dir      string
		env      []string
		sawStdin bool
	)
	rig := newInterceptorRig(t, "", func(o *execserver.RunnerOptions) {
		o.Handler = func(ctx context.Context, inv *toolexec.Invocation) toolexec.Result {
			ev, dir, env = inv.Event(), inv.Dir(), inv.Env()
			sawStdin = inv.Stdin() != nil
			fmt.Fprint(inv.Stdout(), "p.go:1:1: from the handler\n")
			fmt.Fprint(inv.Stderr(), "handler stderr\n")
			return toolexec.Result{ExitCode: 2}
		}
	})
	res, err := rig.runner.Run(context.Background(), rig.action)
	if err != nil {
		t.Fatal(err)
	}
	if ev.Tool != "compile" || ev.Path != rig.compile || ev.ImportPath != interceptorPkg {
		t.Errorf("event tool %q path %q package %q; want compile at %s for %s", ev.Tool, ev.Path, ev.ImportPath, rig.compile, interceptorPkg)
	}
	if !slices.Equal(ev.Args, rig.action.Command) {
		t.Errorf("event args %q; want the staged command %q", ev.Args, rig.action.Command)
	}
	if !slices.Equal(ev.Outputs, []string{"out/_pkg_.a"}) {
		t.Errorf("event outputs %q; want out/_pkg_.a", ev.Outputs)
	}
	if root, _ := filepath.EvalSymlinks(rig.runner.Root()); filepath.Dir(dir) != root || !strings.HasPrefix(filepath.Base(dir), "action-") {
		t.Errorf("dir %q; want an action directory under %s", dir, root)
	}
	wantEnv := []string{"FAKECOMPILE=", "GOARCH=amd64", "PWD=" + dir}
	if !slices.Equal(env, wantEnv) {
		t.Errorf("env %q; want %q", env, wantEnv)
	}
	if sawStdin {
		t.Error("compile got a stdin; want none")
	}
	if res.Status != executor.StatusCompileError || res.Fallback || res.ExitCode != 2 ||
		string(res.Stdout) != "p.go:1:1: from the handler\n" || string(res.Stderr) != "handler stderr\n" {
		t.Errorf("got %+v; want compile_error exit 2 with the handler's output", res)
	}
}

func TestRunnerClassifiesTheHandlerResult(t *testing.T) {
	for _, c := range []struct {
		name     string
		res      toolexec.Result
		output   string
		status   string
		fallback bool
		message  string
	}{
		{"signal", toolexec.Result{ExitCode: 137, Signal: os.Kill}, "partial", executor.StatusExecFailed, true, "signal: killed (compile [" + interceptorPkg + "])"},
		{"start error", toolexec.Result{ExitCode: 127, Err: os.ErrNotExist}, "", executor.StatusExecFailed, true, os.ErrNotExist.Error()},
		{"stopped", toolexec.Result{ExitCode: 1, Err: fmt.Errorf("tool stopped: %w", context.Canceled)}, "x", executor.StatusExecFailed, true, "tool stopped: context canceled"},
		{"compile error", toolexec.Result{ExitCode: 3}, "p.go:1:1: bad", executor.StatusCompileError, false, ""},
		{"no output", toolexec.Result{ExitCode: 1}, "", execserver.ExitStatus(runtime.GOOS, 1, nil, nil), runtime.GOOS == "windows", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			rig := newInterceptorRig(t, "", func(o *execserver.RunnerOptions) {
				o.Handler = func(_ context.Context, inv *toolexec.Invocation) toolexec.Result {
					fmt.Fprint(inv.Stdout(), c.output)
					return c.res
				}
			})
			res, err := rig.runner.Run(context.Background(), rig.action)
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != c.status || res.Fallback != c.fallback || string(res.Stdout) != c.output {
				t.Fatalf("got %q fallback %v stdout %q; want %q fallback %v stdout %q", res.Status, res.Fallback, res.Stdout, c.status, c.fallback, c.output)
			}
			if c.message != "" && res.Message != c.message {
				t.Errorf("message %q; want %q", res.Message, c.message)
			}
			if c.status == executor.StatusCompileError && res.ExitCode != c.res.ExitCode {
				t.Errorf("exit code %d; want %d", res.ExitCode, c.res.ExitCode)
			}
		})
	}
}

// tracedRig is an interceptor rig running the server's interceptor chain, with spans recorded
// by an SDK provider, and a request span to run actions under.
func tracedRig(t *testing.T, mode string) (interceptorRig, *tracetest.SpanRecorder, *sdktrace.TracerProvider) {
	t.Helper()
	sr := tracetest.NewSpanRecorder()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr))
	t.Cleanup(func() { tp.Shutdown(context.Background()) })
	rig := newInterceptorRig(t, mode, func(o *execserver.RunnerOptions) {
		o.Handler = execserver.CompileHandler(tp)
		o.TracerProvider = tp
	})
	return rig, sr, tp
}

func spanNamed(t *testing.T, sr *tracetest.SpanRecorder, name string) sdktrace.ReadOnlySpan {
	t.Helper()
	var names []string
	for _, s := range sr.Ended() {
		if s.Name() == name {
			return s
		}
		names = append(names, s.Name())
	}
	t.Fatalf("no span %q; got %q", name, names)
	return nil
}

func attrs(s sdktrace.ReadOnlySpan) map[attribute.Key]attribute.Value {
	m := map[attribute.Key]attribute.Value{}
	for _, kv := range s.Attributes() {
		m[kv.Key] = kv.Value
	}
	return m
}

func TestRemoteCompileSpanMatchesTheClientToolSpan(t *testing.T) {
	rig, sr, tp := tracedRig(t, "")
	ctx, req := tp.Tracer("test").Start(context.Background(), "POST /exec/execute")
	res, err := rig.runner.Run(ctx, rig.action)
	req.End()
	if err != nil || res.Status != executor.StatusCompileError {
		t.Fatalf("got %+v, %v; want compile_error", res, err)
	}

	name := "compile " + interceptorPkg
	if name != toolspan.SpanName(toolexec.Parse([]string{rig.compile}, interceptorPkg)) {
		t.Fatalf("span name %q differs from the client's toolspan.SpanName", name)
	}
	s := spanNamed(t, sr, name)
	if s.Parent().SpanID() != req.SpanContext().SpanID() || s.SpanContext().TraceID() != req.SpanContext().TraceID() {
		t.Errorf("compile span parent %s trace %s; want the request span %s", s.Parent().SpanID(), s.SpanContext().TraceID(), req.SpanContext().SpanID())
	}
	got := attrs(s)
	for key, want := range map[string]attribute.Value{
		toolspan.ToolAttr:     attribute.StringValue("compile"),
		toolspan.PackageAttr:  attribute.StringValue(interceptorPkg),
		toolspan.OutputAttr:   attribute.StringValue("out/_pkg_.a"),
		toolspan.ExitCodeAttr: attribute.IntValue(3),
	} {
		if got[attribute.Key(key)] != want {
			t.Errorf("%s = %v; want %v", key, got[attribute.Key(key)].Emit(), want.Emit())
		}
	}
	// The full key set: the client tool span of the same compile (its
	// Event's Attributes and its exit code) plus the executor's resource
	// usage: CPU time and peak memory, on every OS. Every client value is
	// compared, gobuildd.output included: the staged command here is the
	// client's own, so its output path is the same. Across real hosts it is
	// relative to the action dir; the e2e test skips it there.
	client := toolexec.Parse(append([]string{rig.compile}, rig.action.Command...), interceptorPkg)
	want := map[attribute.Key]attribute.Value{attribute.Key(toolspan.ExitCodeAttr): attribute.IntValue(3)}
	for _, kv := range toolspan.Attributes(client) {
		want[kv.Key] = kv.Value
	}
	wantKeys := append(slices.Collect(maps.Keys(want)), toolusage.CPUUserAttr, toolusage.CPUSystemAttr, toolusage.MemoryPeakAttr)
	slices.Sort(wantKeys)
	if gotKeys := slices.Sorted(maps.Keys(got)); !slices.Equal(gotKeys, wantKeys) {
		t.Errorf("compile span attribute keys %q; want %q", gotKeys, wantKeys)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v; want the client's %v", k, got[k].Emit(), v.Emit())
		}
	}
	if v := got[toolusage.MemoryPeakAttr]; v.Type() != attribute.INT64 || v.AsInt64() <= 0 {
		t.Errorf("compile span %s = %v; want a positive int; got %v", toolusage.MemoryPeakAttr, v.Emit(), s.Attributes())
	}
	if s.Status().Code != codes.Error || s.Status().Description != "exit status 3" {
		t.Errorf("compile span status %+v; want error exit status 3", s.Status())
	}
}

// TestInterceptorsDoNotWriteToTheReturnedStderr is a regression guard. No
// interceptor in CompileHandler emits warnings today, so it passes without
// exercising one; it fails once an interceptor reports something on the
// tool's stderr instead of its own logger (ADR 0011, error isolation).
func TestInterceptorsDoNotWriteToTheReturnedStderr(t *testing.T) {
	rig, _, tp := tracedRig(t, "")
	ctx, req := tp.Tracer("test").Start(context.Background(), "POST /exec/execute")
	defer req.End()
	res, err := rig.runner.Run(ctx, rig.action)
	if err != nil {
		t.Fatal(err)
	}
	// fakecompile reports its error on stdout and writes nothing to stderr.
	if string(res.Stdout) != "p.go:1:1: fake compile error\n" && string(res.Stdout) != "p.go:1:1: fake compile error\r\n" {
		t.Errorf("stdout %q; want only compile's diagnostic", res.Stdout)
	}
	if len(res.Stderr) != 0 {
		t.Errorf("stderr %q; want nothing, as compile wrote nothing there", res.Stderr)
	}
}

func TestAdmissionSpanIsAChildOfTheRequestSpan(t *testing.T) {
	for _, c := range []struct {
		name   string
		pkg    string
		hold   bool
		status string
	}{
		{"admitted", interceptorPkg, false, execserver.ExecResultAdmitted},
		{"rejected", "example.com/big", false, executor.StatusRejectedResources},
		{"queue timeout", interceptorPkg, true, executor.StatusQueueTimeout},
	} {
		t.Run(c.name, func(t *testing.T) {
			rig, sr, tp := tracedRig(t, "")
			if c.hold {
				release, err := rig.adm.Acquire(context.Background(), execserver.Resources{"cpu": 2})
				if err != nil {
					t.Fatal(err)
				}
				defer release()
			}
			action := rig.action
			action.Platform = map[string]string{executor.PropPackage: c.pkg}
			action.QueueTimeout = 50 * time.Millisecond
			ctx, req := tp.Tracer("test").Start(context.Background(), "POST /exec/execute")
			if _, err := rig.runner.Run(ctx, action); err != nil {
				t.Fatal(err)
			}
			req.End()

			s := spanNamed(t, sr, execserver.AdmissionSpanName)
			if s.Parent().SpanID() != req.SpanContext().SpanID() {
				t.Errorf("admission parent %s; want the request span %s", s.Parent().SpanID(), req.SpanContext().SpanID())
			}
			if got := attrs(s)[execserver.ExecResultAttr].AsString(); got != c.status {
				t.Errorf("%s = %q; want %q", execserver.ExecResultAttr, got, c.status)
			}
			wantErr := c.status != execserver.ExecResultAdmitted
			if (s.Status().Code == codes.Error) != wantErr {
				t.Errorf("admission status %+v; want error %v", s.Status(), wantErr)
			}
			if wantErr {
				for _, other := range sr.Ended() {
					if strings.HasPrefix(other.Name(), "compile") {
						t.Errorf("an action that was not admitted recorded %q", other.Name())
					}
				}
			}
		})
	}
}

func TestRemoteCompileSpanOfATestVariantMatchesTheClientToolSpan(t *testing.T) {
	rig, sr, tp := tracedRig(t, "")
	variant := interceptorPkg + " [" + interceptorPkg + ".test]"
	rig.action.Platform = map[string]string{
		executor.PropPackage:    interceptorPkg,
		executor.PropImportPath: variant,
	}
	ctx, req := tp.Tracer("test").Start(context.Background(), "POST /exec/execute")
	res, err := rig.runner.Run(ctx, rig.action)
	req.End()
	if err != nil || res.Status != executor.StatusCompileError {
		t.Fatalf("got %+v, %v; want compile_error", res, err)
	}
	client := toolexec.Parse([]string{rig.compile}, variant)
	name := toolspan.SpanName(client)
	if !strings.Contains(name, ".test]") {
		t.Fatalf("client span name %q lacks the test variant suffix", name)
	}
	s := spanNamed(t, sr, name)
	if got, want := attrs(s)[attribute.Key(toolspan.PackageAttr)], attribute.StringValue(client.ImportPath); got != want {
		t.Errorf("%s = %v; want %v as on the client", toolspan.PackageAttr, got.Emit(), want.Emit())
	}
}
