package toolexec_test

import (
	"context"
	"errors"
	"io"
	"os"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	toolspan "github.com/yanang007/gobuildd/executor/tracing"
	"github.com/yanang007/gobuildd/internal/toolexec"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

// statusSpan records the status and attributes set on it.
type statusSpan struct {
	noop.Span
	code  codes.Code
	desc  string
	attrs []attribute.KeyValue
}

func (s *statusSpan) SetStatus(c codes.Code, d string)       { s.code, s.desc = c, d }
func (s *statusSpan) SetAttributes(kv ...attribute.KeyValue) { s.attrs = append(s.attrs, kv...) }

// oneSpanProvider starts its one span for every tool.
type oneSpanProvider struct {
	noop.TracerProvider
	span *statusSpan
}

func (p *oneSpanProvider) Tracer(string, ...trace.TracerOption) trace.Tracer {
	return oneSpanTracer{span: p.span}
}

type oneSpanTracer struct {
	noop.Tracer
	span *statusSpan
}

func (t oneSpanTracer) Start(ctx context.Context, _ string, _ ...trace.SpanStartOption) (context.Context, trace.Span) {
	return trace.ContextWithSpan(ctx, t.span), t.span
}

func TestSpanAndStderrReportASignalAndItsErrorTheSameWay(t *testing.T) {
	stopped := errors.New("tool stopped: context canceled")
	killed := func(context.Context, *ptoolexec.Invocation, ptoolexec.Handler) ptoolexec.Result {
		return ptoolexec.Result{ExitCode: 137, Signal: os.Kill, Err: stopped}
	}
	tp := &oneSpanProvider{span: &statusSpan{}}
	parent := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled, Remote: true,
	})
	var stderr strings.Builder
	code := toolexec.Run(trace.ContextWithRemoteSpanContext(context.Background(), parent),
		[]string{"compile", "-o", "_pkg_.a", "a.go"},
		toolexec.Options{
			Stdout: io.Discard, Stderr: &stderr, Env: []string{},
			Interceptors: []ptoolexec.Interceptor{toolspan.Interceptor(tp, toolspan.Options{}), killed},
		})

	want := "signal: " + os.Kill.String() + " (compile)\n" + stopped.Error()
	if code != 1 {
		t.Errorf("wrapper exit %d, want 1", code)
	}
	if tp.span.code != codes.Error || tp.span.desc != want {
		t.Errorf("span status %v %q, want error %q", tp.span.code, tp.span.desc, want)
	}
	if got := strings.TrimSuffix(strings.TrimPrefix(stderr.String(), "gobuildd toolexec: "), "\n"); got != tp.span.desc {
		t.Errorf("stderr %q, want the span description %q", stderr.String(), tp.span.desc)
	}
	for _, a := range tp.span.attrs {
		if a.Key == toolspan.ExitCodeAttr {
			t.Errorf("span has %s = %v, want none", a.Key, a.Value.Emit())
		}
	}
}
