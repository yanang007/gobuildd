package client

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/tracectx"
	"github.com/yanang007/gobuildd/internal/tracing"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

func TestDispatchInterceptorWritesTheDecisionToTheCtxSpan(t *testing.T) {
	for _, c := range []struct {
		handled  bool
		decision string
		wantNext bool
		wantCode int
	}{
		{true, "remote", false, 4},
		{false, "fallback:network", true, 9},
		{false, "", true, 9},
	} {
		dir := t.TempDir()
		parent := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}})
		ctx, span := tracing.Config{SessionDir: dir}.TracerProvider().Tracer("t").Start(trace.ContextWithRemoteSpanContext(context.Background(), parent), "compile p")

		var out bytes.Buffer
		d := func(ev *ptoolexec.Event, _ []string, stdout, _ io.Writer) (bool, int, string) {
			if ev.Tool != "compile" {
				t.Errorf("dispatcher got tool %q", ev.Tool)
			}
			io.WriteString(stdout, "remote output")
			return c.handled, 4, c.decision
		}
		inv := ptoolexec.NewInvocation(ptoolexec.Parse([]string{"compile", "a.go"}, "p"), nil, "", nil, &out, io.Discard)
		called := false
		next := func(context.Context, *ptoolexec.Invocation) ptoolexec.Result {
			called = true
			return ptoolexec.Result{ExitCode: 9}
		}
		res := dispatchInterceptor(d)(ctx, inv, next)
		span.End()

		if called != c.wantNext || res.ExitCode != c.wantCode || out.String() != "remote output" {
			t.Errorf("%s: next called %v, result %+v, stdout %q", c.decision, called, res, out.String())
		}
		var got string
		for _, s := range readSpans(t, dir) {
			for _, a := range s.Attrs {
				if a.Key == tracing.DispatchAttr {
					got = a.Value.String()
				}
			}
		}
		if got != c.decision {
			t.Errorf("gobuildd.dispatch = %q, want %q", got, c.decision)
		}
	}
}

// TestDispatchSharesTheCompileParse checks that the Event the dispatcher
// gets shares the invocation's cached compile view with the Events other
// interceptors read. Compile caches the parse error, so a second parse
// would show up as a different error value.
func TestDispatchSharesTheCompileParse(t *testing.T) {
	var errs []error
	read := func(ev ptoolexec.Event) {
		_, err := ev.Compile()
		errs = append(errs, err)
	}
	outer := func(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
		read(inv.Event())
		return next(ctx, inv)
	}
	d := func(ev *ptoolexec.Event, _ []string, _, _ io.Writer) (bool, int, string) {
		read(*ev)
		read(*ev)
		return true, 0, "remote"
	}
	args := []string{"compile", "-newflag", "-o", "x.a", "-p", "p", "a.go"}
	inv := ptoolexec.NewInvocation(ptoolexec.Parse(args, "p"), nil, "", nil, io.Discard, io.Discard)
	if res := ptoolexec.Chain(ptoolexec.Exec, outer, dispatchInterceptor(d))(context.Background(), inv); res.ExitCode != 0 || res.Err != nil {
		t.Fatalf("result %+v, want the dispatcher's exit 0", res)
	}
	if len(errs) != 3 {
		t.Fatalf("compile view read %d times, want 3", len(errs))
	}
	for i, err := range errs {
		if err == nil || err != errs[0] {
			t.Errorf("read %d: error %p (%v), read 0 got %p: want the same unknown-flag error, parsed once", i, err, err, errs[0])
		}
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
