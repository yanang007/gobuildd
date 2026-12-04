package client

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/tracectx"
	"github.com/yanang007/gobuildd/internal/tracing"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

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
	cfg, ok, err := dispatch.ConfigFromEnv([]string{dispatch.PackagesEnv + "=^example/"})
	if err != nil || !ok {
		t.Fatalf("config: ok = %v, err = %v", ok, err)
	}
	spool := filepath.Join(t.TempDir(), "1.log")
	if err := dispatch.CreateSpool(spool); err != nil {
		t.Fatal(err)
	}
	var warn bytes.Buffer
	ic := newDispatcher(cfg, &warn, spool).Interceptor()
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

func TestDispatchIsLeftOutOfTheChainWhenOff(t *testing.T) {
	var warn bytes.Buffer
	if ic := dispatchInterceptor([]string{dispatch.PackagesEnv + "=none"}, &warn); ic != nil || warn.Len() != 0 {
		t.Errorf("none: interceptor %v, warnings %q; want neither", ic != nil, warn.String())
	}
	if ic := dispatchInterceptor([]string{dispatch.PackagesEnv + "=^example/,![bad"}, &warn); ic != nil {
		t.Error("a bad rule must leave dispatch out of the chain")
	}
	if got := warn.String(); !strings.Contains(got, "dispatch disabled") || !strings.Contains(got, "![bad") {
		t.Errorf("warnings = %q, want dispatch disabled naming ![bad", got)
	}
}

const sessionTraceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"

// warnLogFor is the warnings writer Toolexec sets up for env.
func warnLogFor(env []string) io.Writer {
	cfg, _ := tracing.ConfigFromEnviron(env, nil)
	cur, _ := tracectx.FromEnviron(env)
	return warnLog(cfg, cur)
}

func TestWarningsGoToWarningsLogOfTheSession(t *testing.T) {
	base := t.TempDir()
	io.WriteString(warnLogFor([]string{"TRACEPARENT=" + sessionTraceparent, "GOBUILDD_TRACE_BASE_DIR=" + base}), "gobuildd toolexec: broken\n")
	got, err := os.ReadFile(filepath.Join(base, sessionTraceparent[3:35], "warnings.log"))
	if err != nil || string(got) != "gobuildd toolexec: broken\n" {
		t.Errorf("warnings.log of the TRACEPARENT session = %q, %v", got, err)
	}
}

func TestWarningsWithoutSessionAreDropped(t *testing.T) {
	base := t.TempDir()
	io.WriteString(warnLogFor([]string{"GOBUILDD_TRACE_BASE_DIR=" + base}), "lost\n")
	if entries, _ := os.ReadDir(base); len(entries) != 0 {
		t.Errorf("wrote %d entries without a session", len(entries))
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
