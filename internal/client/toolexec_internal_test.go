package client

import (
	"bytes"
	"context"
	"io"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/diagnostics"
	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/tracing"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

func TestToolexecSetupOff(t *testing.T) {
	opts := ToolexecOptions{Stderr: io.Discard, Env: []string{"GOBUILDD_SERIAL_PACKAGES=none"}}
	// Missing tool stops Run before process creation.
	if n := testing.AllocsPerRun(100, func() { Toolexec(nil, opts) }); n != 0 {
		t.Fatalf("disabled setup took %g allocations", n)
	}
}

func TestSerialAloneSkipsTracing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "session")
	var stderr bytes.Buffer
	code := Toolexec(nil, ToolexecOptions{
		Env:    []string{"GOBUILDD_SERIAL_PACKAGES=^example/", "GOBUILDD_TRACE_SESSION_DIR=" + dir, "GOBUILDD_TRACE_EXPORT_BATCH=0", "TRACEPARENT=bad"},
		Stderr: &stderr,
		TracerProvider: func(tracing.Config) (trace.TracerProvider, func()) {
			t.Fatal("serial started a tracer provider")
			return nil, nil
		},
	})
	if code != 2 || stderr.String() != "gobuildd toolexec: missing tool\n" {
		t.Errorf("serial rejected unrelated settings: exit %d, stderr %q", code, stderr.String())
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("quiet setup touched the session: %v", err)
	}
}

func TestToolexecLogger(t *testing.T) {
	old, writer, flags := slog.Default(), log.Writer(), log.Flags()
	dir := t.TempDir()
	env := []string{"GOBUILDD_TRACE=1", "GOBUILDD_TRACE_SESSION_DIR=" + t.TempDir()}
	Toolexec(nil, ToolexecOptions{
		Env:    env,
		Stderr: io.Discard,
		TracerProvider: func(cfg tracing.Config) (trace.TracerProvider, func()) {
			slog.Info("discard")
			// Both records must go to the directory in effect for the
			// first enabled warning. Neither setup nor Info may resolve it.
			env[1] = "GOBUILDD_TRACE_SESSION_DIR=" + dir
			slog.Warn("one")
			env[1] = "GOBUILDD_TRACE_SESSION_DIR=" + t.TempDir()
			return cfg.TracerProvider(), func() { slog.Error("two") }
		},
	})
	if old != slog.Default() || writer != log.Writer() || flags != log.Flags() {
		t.Error("toolexec left a process logger installed")
	}
	b, err := os.ReadFile(filepath.Join(dir, "warnings.log"))
	if err != nil || string(b) != "gobuildd toolexec: level=WARN msg=one\ngobuildd toolexec: level=ERROR msg=two\n" {
		t.Errorf("warnings.log = %q, %v", b, err)
	}
}

// runTraced runs ic on a compile of pkg inside a recorded tool span and
// returns the result, whether next ran, and the span's gobuildd.dispatch.
func runTraced(t *testing.T, ic ptoolexec.Interceptor, pkg string) (ptoolexec.Result, bool, string) {
	t.Helper()
	dir := t.TempDir()
	parent := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}})
	ctx, span := tracing.Config{SessionDir: dir}.TracerProvider().Tracer("t").Start(trace.ContextWithRemoteSpanContext(context.Background(), parent), "compile "+pkg)
	inv := ptoolexec.NewInvocation(ptoolexec.Parse([]string{"compile", "a.go"}, pkg), nil, "", nil, io.Discard, io.Discard)
	called := false
	res := ic(ctx, inv, func(context.Context, *ptoolexec.Invocation) ptoolexec.Result {
		called = true
		return ptoolexec.Result{ExitCode: 9}
	})
	span.End()
	var got string
	for _, s := range readSpans(t, dir) {
		for _, a := range s.Attrs {
			if a.Key == tracing.DispatchAttr {
				got = a.Value.String()
			}
		}
	}
	return res, called, got
}

func TestDispatchRecordsTheDecisionOnTheSpanAndInTheSpool(t *testing.T) {
	cfg, ok, err := loadDispatch([]string{dispatch.PackagesEnv + "=^example/"})
	if err != nil || !ok {
		t.Fatalf("config: ok = %v, err = %v", ok, err)
	}
	spool := filepath.Join(t.TempDir(), "1.log")
	if err := dispatch.CreateSpool(spool); err != nil {
		t.Fatal(err)
	}
	var warn bytes.Buffer
	defer diagnostics.Install(&warn, "")()
	ic := newDispatcher(cfg, func() string { return spool }).Interceptor()
	for _, c := range []struct{ pkg, want string }{
		{"example/p", "fallback:no_url"}, // selected, but no GOBUILDD_EXEC_URL
		{"other/q", "local"},
	} {
		res, called, got := runTraced(t, ic, c.pkg)
		if !called || res.ExitCode != 9 {
			t.Errorf("%s: next called %v, result %+v; want the local compile", c.pkg, called, res)
		}
		if got != c.want {
			t.Errorf("%s: gobuildd.dispatch = %q, want %q", c.pkg, got, c.want)
		}
	}
	sum, err := dispatch.ReadSpool(spool)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := sum.String(), "dispatch=0 fallback=1(no_url)"; got != want {
		t.Errorf("spool = %q, want %q", got, want)
	}
	if warn.Len() != 0 {
		t.Errorf("warnings %q, want none", warn.String())
	}
}

type memExporter struct{ spans []tracing.Span }

func (m *memExporter) Export(spans []tracing.Span) error {
	m.spans = append(m.spans, spans...)
	return nil
}

func readSpans(t *testing.T, dir string) []tracing.Span {
	t.Helper()
	exp := &memExporter{}
	if err := (tracing.Config{SessionDir: dir, Exporters: []tracing.Exporter{exp}}).Export(dir); err != nil {
		t.Fatal(err)
	}
	return exp.spans
}
