// Command gobuildd-otelsdk is gobuildd with the toolexec tool span recorded
// through the OpenTelemetry SDK instead of the in-house spans: a
// TracerProvider set up per process, a SimpleSpanProcessor and an exporter
// that writes the existing spool. Every other command, and toolexec with
// GOBUILDD_TRACE unset, is the real client, so the binary links the same
// packages as cmd/gobuildd plus the SDK. It exists only for the #139
// benchmark and is not a supported build.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/cli"
	"github.com/yanang007/gobuildd/internal/client"
	"github.com/yanang007/gobuildd/internal/toolexec"
	"github.com/yanang007/gobuildd/internal/tooltrace"
	"github.com/yanang007/gobuildd/internal/tracecmd"
	"github.com/yanang007/gobuildd/internal/tracectx"
	"github.com/yanang007/gobuildd/internal/tracing"
)

var version = "dev"

func main() {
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

// runToolexec is client.RunToolexec with the tool span hook replaced by one
// on the SDK. Tracing off, it is client.RunToolexec itself.
func runToolexec(args []string) int {
	if os.Getenv("GOBUILDD_TRACE") == "" {
		return client.RunToolexec(args)
	}
	env := os.Environ()
	warn := tooltrace.WarnLog(env)
	// The SDK reports export errors to the global handler, which logs to
	// stderr by default; the tool's stderr must stay untouched.
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(err error) {
		fmt.Fprintln(warn, "gobuildd toolexec: trace:", err)
	}))
	return toolexec.Run(args, toolexec.Options{
		Trace:  true,
		Hooks:  []toolexec.Hook{&sdkHook{env: env}},
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Warn:   warn,
	})
}

// sdkHook records the tool span that tooltrace's hook records, through the
// SDK: Before reads the configuration and sets up the provider; After starts
// the span at the tool's start time (as tooltrace does), ends it and shuts
// the provider down, which exports it.
type sdkHook struct {
	env   []string
	cfg   tracing.Config
	tp    *sdktrace.TracerProvider
	ctx   context.Context
	name  string
	attrs []attribute.KeyValue
}

func (h *sdkHook) Before(ev toolexec.Event) error {
	if ev.VersionProbe {
		return nil
	}
	parent, err := tracectx.FromEnviron(h.env)
	if err != nil || !parent.IsValid() {
		return err
	}
	// Same config reads as tooltrace's After, including its WarnLog.
	cfg, err := tracing.ConfigFromEnviron(h.env, tooltrace.WarnLog(h.env))
	if err != nil {
		return err
	}
	if cfg.Skip(tooltrace.SkipKey(ev)) {
		return nil
	}
	var res []attribute.KeyValue
	if cfg.Service != "" {
		res = append(res, attribute.String("service.name", cfg.Service))
	}
	h.cfg = cfg
	h.tp = sdktrace.NewTracerProvider(
		// tooltrace records every span under a valid parent, sampled or not.
		sdktrace.WithSampler(sdktrace.AlwaysSample()),
		sdktrace.WithSpanProcessor(sdktrace.NewSimpleSpanProcessor(spoolExporter{cfg: cfg})),
		sdktrace.WithResource(resource.NewSchemaless(res...)),
	)
	attrs := otelAttrs(cfg.Attrs)
	attrs = append(attrs, attribute.String(tracing.ToolAttr, ev.Tool))
	for _, kv := range [][2]string{
		{tracing.PackageAttr, ev.ImportPath},
		{tracing.ActionIDAttr, ev.ActionID},
		{tracing.OutputAttr, strings.Join(ev.Outputs, " ")},
	} {
		if kv[1] != "" {
			attrs = append(attrs, attribute.String(kv[0], kv[1]))
		}
	}
	h.ctx = trace.ContextWithRemoteSpanContext(context.Background(), parent)
	h.name = tooltrace.SpanName(ev)
	h.attrs = attrs
	return nil
}

func (h *sdkHook) After(_ toolexec.Event, res toolexec.Result) error {
	if h.tp == nil {
		return nil
	}
	attrs := h.attrs
	if res.Dispatch != "" {
		attrs = append(attrs, attribute.String(tracing.DispatchAttr, res.Dispatch))
	}
	attrs = append(attrs, attribute.Int(tracing.ToolExitCodeAttr, res.ExitCode))
	if h.cfg.Rusage {
		attrs = append(attrs, otelAttrs(tracing.UsageAttrs(res.Usage))...)
	}
	_, span := h.tp.Tracer("github.com/yanang007/gobuildd/internal/tooltrace").
		Start(h.ctx, h.name, trace.WithTimestamp(res.Start), trace.WithAttributes(attrs...))
	if st := tracing.ExitStatus(res.ExitCode, res.Err); st.Code == tracing.StatusError {
		span.SetStatus(codes.Error, st.Message)
	}
	span.End(trace.WithTimestamp(res.End))
	return h.tp.Shutdown(context.Background())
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
	out := make([]attribute.KeyValue, 0, len(in)+8)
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
