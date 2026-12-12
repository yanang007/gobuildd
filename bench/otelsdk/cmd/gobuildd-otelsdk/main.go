// Command gobuildd-otelsdk is gobuildd with the toolexec tool span recorded
// through the OpenTelemetry SDK instead of the in-house TracerProvider: an
// SDK TracerProvider set up per process, a SimpleSpanProcessor and an
// exporter that writes the existing spool. The tool runs through the same
// interceptor chain as in cmd/gobuildd (client.Toolexec), so the binary
// links the same packages plus the SDK. It exists only for the #139
// benchmark and is not a supported build.
package main

import (
	"context"
	"fmt"
	"os"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/cli"
	"github.com/yanang007/gobuildd/internal/client"
	"github.com/yanang007/gobuildd/internal/tracecmd"
	"github.com/yanang007/gobuildd/internal/tracing"
)

var version = "dev"

func main() {
	if tracecmd.IsToolexecAlias(os.Args[0]) {
		os.Exit(runToolexec(os.Args[1:]))
	}
	app := &cli.App{
		Name:    "gobuildd",
		Version: version,
		Summary: "gobuildd with OpenTelemetry SDK tool spans (benchmark only).",
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}
	app.Commands = []cli.Command{
		{Name: "prog", Summary: "GOCACHEPROG client", Run: func([]string) int {
			return app.Fail(client.RunProg())
		}},
		{Name: "toolexec", Args: "<tool> [args...]", Summary: "-toolexec wrapper, SDK tool spans", Run: runToolexec},
		{Name: "trace", Args: "begin|end|set|export|exec ...", Summary: "record build trace spans", Run: func(args []string) int {
			return tracecmd.Run(args, tracecmd.Options{Environ: os.Environ(), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
		}},
	}
	os.Exit(app.Run(os.Args[1:]))
}

// runToolexec is client.RunToolexec with the SDK as the tool span's
// TracerProvider. Tracing off, it is client.RunToolexec itself.
func runToolexec(args []string) int {
	if os.Getenv("GOBUILDD_TRACE") == "" {
		return client.RunToolexec(args)
	}
	return client.Toolexec(args, client.ToolexecOptions{
		Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
		TracerProvider: sdkProvider,
	})
}

// sdkProvider returns an SDK TracerProvider that records like the in-house
// one: every span (the in-house provider records every span under a valid
// parent, sampled or not), with cfg's service and attributes, written to
// the spool when it ends. The returned shutdown flushes it.
func sdkProvider(cfg tracing.Config) (trace.TracerProvider, func()) {
	// The SDK reports export errors to the global handler, which logs to
	// stderr by default; the tool's stderr must stay untouched.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		if cfg.Warn != nil {
			fmt.Fprintln(cfg.Warn, "gobuildd toolexec: trace:", err)
		}
	}))
	var res []attribute.KeyValue
	if cfg.Service != "" {
		res = append(res, attribute.String("service.name", cfg.Service))
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(spoolExporter{cfg: cfg})),
		sdktrace.WithResource(resource.NewSchemaless(res...)),
	)
	return attrProvider{TracerProvider: tp, attrs: otelAttrs(cfg.Attrs)}, func() { _ = tp.Shutdown(context.Background()) }
}

// attrProvider adds attrs to every span its tracers start, as
// tracing.Config.NewSpan adds the configured attributes.
type attrProvider struct {
	trace.TracerProvider
	attrs []attribute.KeyValue
}

func (p attrProvider) Tracer(name string, opts ...trace.TracerOption) trace.Tracer {
	return attrTracer{Tracer: p.TracerProvider.Tracer(name, opts...), attrs: p.attrs}
}

type attrTracer struct {
	trace.Tracer
	attrs []attribute.KeyValue
}

func (t attrTracer) Start(ctx context.Context, name string, opts ...trace.SpanStartOption) (context.Context, trace.Span) {
	opts = append([]trace.SpanStartOption{trace.WithAttributes(t.attrs...)}, opts...)
	return t.Tracer.Start(ctx, name, opts...)
}

// spoolExporter is an SDK SpanExporter that writes finished spans to the
// trace session's spool, as tracing.Config.Record does.
type spoolExporter struct{ cfg tracing.Config }

func (e spoolExporter) ExportSpans(_ context.Context, spans []sdktrace.ReadOnlySpan) error {
	out := make([]tracing.Span, 0, len(spans))
	for _, s := range spans {
		out = append(out, spoolSpan(s))
	}
	return e.cfg.Record(out...)
}

func (spoolExporter) Shutdown(context.Context) error { return nil }

func spoolSpan(s sdktrace.ReadOnlySpan) tracing.Span {
	sc := s.SpanContext()
	out := tracing.Span{
		TraceID:    sc.TraceID(),
		SpanID:     sc.SpanID(),
		TraceState: sc.TraceState().String(),
		Name:       s.Name(),
		Start:      s.StartTime(),
		End:        s.EndTime(),
		Kind:       tracing.SpanKind(s.SpanKind()), // same numbering as OTLP
		Attrs:      spoolAttrs(s.Attributes()),
	}
	if p := s.Parent(); p.IsValid() {
		out.ParentSpanID = p.SpanID()
	}
	if v, ok := s.Resource().Set().Value("service.name"); ok {
		out.Service = v.Emit()
	}
	for _, l := range s.Links() {
		out.Links = append(out.Links, tracing.Link{
			TraceID: l.SpanContext.TraceID(), SpanID: l.SpanContext.SpanID(), Attrs: spoolAttrs(l.Attributes),
		})
	}
	for _, ev := range s.Events() {
		out.Events = append(out.Events, tracing.Event{Time: ev.Time, Name: ev.Name, Attrs: spoolAttrs(ev.Attributes)})
	}
	// codes numbers Error and Ok differently from OTLP.
	switch st := s.Status(); st.Code {
	case codes.Error:
		out.Status = tracing.Status{Code: tracing.StatusError, Message: st.Description}
	case codes.Ok:
		out.Status = tracing.Status{Code: tracing.StatusOK}
	}
	return out
}

func spoolAttrs(in []attribute.KeyValue) []tracing.Attr {
	out := make([]tracing.Attr, 0, len(in))
	for _, kv := range in {
		var v tracing.Value
		switch kv.Value.Type() {
		case attribute.INT64:
			v = tracing.Int(kv.Value.AsInt64())
		case attribute.FLOAT64:
			v = tracing.Double(kv.Value.AsFloat64())
		case attribute.BOOL:
			v = tracing.Bool(kv.Value.AsBool())
		default:
			v = tracing.String(kv.Value.Emit())
		}
		out = append(out, tracing.Attr{Key: string(kv.Key), Value: v})
	}
	return out
}

func otelAttrs(in []tracing.Attr) []attribute.KeyValue {
	out := make([]attribute.KeyValue, 0, len(in))
	for _, a := range in {
		switch a.Value.Type {
		case tracing.IntType:
			out = append(out, attribute.Int64(a.Key, a.Value.AsInt()))
		case tracing.DoubleType:
			out = append(out, attribute.Float64(a.Key, a.Value.AsDouble()))
		case tracing.BoolType:
			out = append(out, attribute.Bool(a.Key, a.Value.AsBool()))
		default:
			out = append(out, attribute.String(a.Key, a.Value.String()))
		}
	}
	return out
}
