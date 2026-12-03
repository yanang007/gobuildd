package tracing_test

import (
	"context"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/tracing"
)

func exportedSpans(t *testing.T, dir string) []tracing.Span {
	t.Helper()
	exp := &memExporter{}
	if err := (tracing.Config{SessionDir: dir, Exporters: []tracing.Exporter{exp}}).Export(dir); err != nil {
		t.Fatal(err)
	}
	return exp.spans
}

func TestTracerProviderSpoolsSpansUnderTheParentInCtx(t *testing.T) {
	dir := t.TempDir()
	cfg := tracing.Config{SessionDir: dir, Service: "ci", Attrs: []tracing.Attr{{Key: "job", Value: tracing.String("7")}}}
	parent := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, Remote: true})
	ctx := trace.ContextWithRemoteSpanContext(context.Background(), parent)

	start := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	ctx, span := cfg.TracerProvider().Tracer("t").Start(ctx, "compile p",
		trace.WithTimestamp(start), trace.WithSpanKind(trace.SpanKindClient),
		trace.WithAttributes(attribute.String("gobuildd.tool", "compile")))
	if trace.SpanFromContext(ctx) != span || !span.IsRecording() || span.SpanContext().TraceID() != parent.TraceID() {
		t.Fatalf("span not in ctx, not recording, or not in the parent's trace")
	}
	span.SetAttributes(attribute.Int("gobuildd.exit_code", 1), attribute.Float64("gobuildd.cpu.user", 1.5), attribute.Bool("b", true))
	span.SetStatus(codes.Error, "exit status 1")
	span.End(trace.WithTimestamp(start.Add(time.Second)))
	span.SetAttributes(attribute.String("late", "x")) // after End: ignored
	span.End()                                        // a second End records nothing
	if span.IsRecording() {
		t.Error("span still recording after End")
	}

	spans := exportedSpans(t, dir)
	if len(spans) != 1 {
		t.Fatalf("got %d spans, want 1", len(spans))
	}
	s := spans[0]
	if s.Name != "compile p" || s.TraceID != parent.TraceID() || s.ParentSpanID != parent.SpanID() || s.SpanID != span.SpanContext().SpanID() {
		t.Errorf("span %q %s/%s under %s", s.Name, s.TraceID, s.SpanID, s.ParentSpanID)
	}
	if !s.Start.Equal(start) || !s.End.Equal(start.Add(time.Second)) || s.Service != "ci" || s.Kind != tracing.KindClient {
		t.Errorf("span %v..%v service %q kind %v", s.Start, s.End, s.Service, s.Kind)
	}
	if s.Status != (tracing.Status{Code: tracing.StatusError, Message: "exit status 1"}) {
		t.Errorf("status %+v", s.Status)
	}
	want := map[string]tracing.Value{
		"job": tracing.String("7"), "gobuildd.tool": tracing.String("compile"),
		"gobuildd.exit_code": tracing.Int(1), "gobuildd.cpu.user": tracing.Double(1.5), "b": tracing.Bool(true),
	}
	if len(s.Attrs) != len(want) {
		t.Errorf("attributes %+v, want %d", s.Attrs, len(want))
	}
	for _, a := range s.Attrs {
		if w, ok := want[a.Key]; !ok || a.Value != w {
			t.Errorf("%s = %v (type %v), want %v", a.Key, a.Value, a.Value.Type, w)
		}
	}
}

func TestTracerProviderNewRootStartsATrace(t *testing.T) {
	dir := t.TempDir()
	parent := trace.NewSpanContext(trace.SpanContextConfig{TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}})
	ctx := trace.ContextWithSpanContext(context.Background(), parent)
	cfg := tracing.Config{SessionDir: dir}
	_, span := cfg.TracerProvider().Tracer("t").Start(ctx, "root", trace.WithNewRoot())
	span.End()
	s := exportedSpans(t, dir)
	if len(s) != 1 || s[0].TraceID == parent.TraceID() || s[0].ParentSpanID.IsValid() {
		t.Errorf("spans %+v, want one root in a new trace", s)
	}
}
