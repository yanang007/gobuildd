// Package tracing is a protocol/toolexec interceptor that records one span
// per tool run, through the OpenTelemetry API only. It never imports an
// OpenTelemetry SDK and never owns a TracerProvider: the program that
// builds the chain creates the provider, passes it to Interceptor and shuts
// it down after the tool has run.
//
// The span is a child of the span in ctx and is put into the ctx that next
// receives, so interceptors later in the chain (dispatch, rusage) add their
// attributes with trace.SpanFromContext. No span is started for the
// -V=full version probe, without a valid parent in ctx (a tool span is
// never a root), or when Options.Skip says so; next then gets ctx
// unchanged.
//
// The span records only what happened to the tool, as toolexec.Classify
// classifies it, so it says what the gobuildd toolexec wrapper prints on
// stderr. A tool that exited by itself gets ExitCodeAttr, its exit code, and
// status error "exit status N" when N is not 0. A tool that did not (it
// could not start, was killed by a signal, or could not be waited for) gets
// no ExitCodeAttr and status error with the classified error as the
// description: the start or wait error, or the signal joined with any
// separate error of the run.
//
// The interceptor follows the contract of protocol/toolexec: it never
// writes to or wraps the tool's stdout or stderr, it treats the Invocation
// and its Event as read-only, and it reports nothing itself (recording
// failures are the TracerProvider's to report). Event.Compile caches the
// compile view of the Args seen at Parse, and copies of the Event share that
// cache. An interceptor that needs a tool run with other arguments must
// Parse them into a new Event (or return its own Result) and never rely on
// the old Event's compile view.
package tracing

import (
	"context"
	"strings"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// InstrumentationName is the name of the tracer that starts tool spans.
const InstrumentationName = "github.com/yanang007/gobuildd/executor/tracing"

// Tool span attribute keys.
const (
	ToolAttr     = "gobuildd.tool"
	PackageAttr  = "gobuildd.package"
	ActionIDAttr = "gobuildd.action_id"
	OutputAttr   = "gobuildd.output"
	ExitCodeAttr = "gobuildd.exit_code"
)

// Options configures Interceptor.
type Options struct {
	// Skip, if set, reports whether ev gets no span, e.g. by its SkipKey.
	Skip func(ev toolexec.Event) bool
}

// Interceptor returns an interceptor that runs next inside a tool span
// started from tp's InstrumentationName tracer: named SpanName, with the
// Event's Attributes, and ended after next with how the tool ended (see the
// package doc). The caller owns tp and shuts it down.
func Interceptor(tp trace.TracerProvider, opts Options) toolexec.Interceptor {
	tracer := tp.Tracer(InstrumentationName)
	return func(ctx context.Context, inv *toolexec.Invocation, next toolexec.Handler) toolexec.Result {
		ev := inv.Event()
		if ev.VersionProbe || !trace.SpanContextFromContext(ctx).IsValid() || (opts.Skip != nil && opts.Skip(ev)) {
			return next(ctx, inv)
		}
		ctx, span := tracer.Start(ctx, SpanName(ev), trace.WithAttributes(Attributes(ev)...))
		res := next(ctx, inv)
		end(span, res)
		return res
	}
}

// end records how the tool ended on span and ends it.
func end(span trace.Span, res toolexec.Result) {
	o := toolexec.Classify(res)
	if o.Exited {
		span.SetAttributes(attribute.Int(ExitCodeAttr, o.ExitCode))
	}
	if o.Err != nil {
		span.SetStatus(codes.Error, o.Err.Error())
	}
	span.End()
}

// SpanName is the name of a tool run's span, "<tool> <package>", or just
// "<tool>" without TOOLEXEC_IMPORTPATH.
func SpanName(ev toolexec.Event) string {
	if ev.ImportPath == "" {
		return ev.Tool
	}
	return ev.Tool + " " + ev.ImportPath
}

// SkipKey is the skip key of a tool run (GOBUILDD_TRACE_SKIP in gobuildd):
// tool.<name> for compile, asm, link, cgo and vet, tool.other for the rest.
func SkipKey(ev toolexec.Event) string {
	if ev.Known {
		return "tool." + ev.Tool
	}
	return "tool.other"
}

// Attributes are the span attributes of ev known before the tool runs: the
// tool, and its package, action ID and outputs when it has them.
func Attributes(ev toolexec.Event) []attribute.KeyValue {
	attrs := []attribute.KeyValue{attribute.String(ToolAttr, ev.Tool)}
	for _, kv := range [...][2]string{
		{PackageAttr, ev.ImportPath},
		{ActionIDAttr, ev.ActionID},
		{OutputAttr, strings.Join(ev.Outputs, " ")},
	} {
		if kv[1] != "" {
			attrs = append(attrs, attribute.String(kv[0], kv[1]))
		}
	}
	return attrs
}
