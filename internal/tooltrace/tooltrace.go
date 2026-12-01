// Package tooltrace records one tool span per tool run by `gobuildd
// toolexec`, as a child of the current TRACEPARENT (ADR 0006, ADR 0007).
package tooltrace

import (
	"context"
	"io"
	"strings"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/internal/toolexec"
	"github.com/yanang007/gobuildd/internal/tracectx"
	"github.com/yanang007/gobuildd/internal/tracing"
)

// Hooks returns the toolexec hooks that spool a tool span for each tool run,
// reading the trace environment from env (KEY=value pairs, as os.Environ).
func Hooks(env []string) []toolexec.Hook {
	return []toolexec.Hook{&spanHook{env: env}}
}

// SkipKey is the GOBUILDD_TRACE_SKIP key of a tool run: tool.<name> for
// compile, asm, link, cgo and vet, tool.other for the rest.
func SkipKey(ev toolexec.Event) string {
	if ev.Known {
		return "tool." + ev.Tool
	}
	return "tool.other"
}

// SpanName is the name of a tool run's span, "<tool> <package>", or just
// "<tool>" without TOOLEXEC_IMPORTPATH.
func SpanName(ev toolexec.Event) string {
	if ev.ImportPath == "" {
		return ev.Tool
	}
	return ev.Tool + " " + ev.ImportPath
}

// WarnLog returns where toolexec's tracing warnings go for env: the capped
// warnings.log of the current trace session (from TRACEPARENT,
// GOBUILDD_TRACE_SESSION_DIR or GOBUILDD_TRACE_KEY), never the tool's
// stderr, which go caches and replays on every cache hit. Without a
// session the warnings are dropped.
func WarnLog(env []string) io.Writer {
	cfg, _ := tracing.ConfigFromEnviron(env, nil)
	cur, _ := tracectx.FromEnviron(env)
	if !cur.IsValid() && cfg.SessionDir == "" && cfg.Key == "" {
		return io.Discard
	}
	return tracing.WarnLog(cfg.SessionDirFor(cur.TraceID()))
}

type spanHook struct {
	env  []string
	cfg  tracing.Config
	span tracing.Span
}

// Before makes the tool span current for dispatch. A skipped tool keeps
// its upstream parent, and a tool without a parent never starts a trace.
func (h *spanHook) Before(ctx context.Context, ev toolexec.Event) (context.Context, error) {
	if ev.VersionProbe {
		return ctx, nil
	}
	parent := trace.SpanContextFromContext(ctx)
	if !parent.IsValid() {
		var err error
		parent, err = tracectx.FromEnviron(h.env)
		if err != nil || !parent.IsValid() {
			return ctx, err
		}
		ctx = trace.ContextWithRemoteSpanContext(ctx, parent)
	}
	cfg, err := tracing.ConfigFromEnviron(h.env, WarnLog(h.env))
	if err != nil {
		return ctx, err
	}
	if cfg.Skip(SkipKey(ev)) {
		return ctx, nil
	}
	h.cfg = cfg
	h.span = cfg.NewSpan(parent, SpanName(ev))
	return trace.ContextWithSpanContext(ctx, tracing.Context(h.span, parent.TraceFlags())), nil
}

func (h *spanHook) After(ev toolexec.Event, res toolexec.Result) error {
	s := h.span
	if !s.SpanID.IsValid() {
		return nil
	}
	s.Start, s.End = res.Start, res.End
	attrs := []tracing.Attr{{Key: tracing.ToolAttr, Value: tracing.String(ev.Tool)}}
	add := func(key, value string) {
		if value != "" {
			attrs = append(attrs, tracing.Attr{Key: key, Value: tracing.String(value)})
		}
	}
	add(tracing.PackageAttr, ev.ImportPath)
	add(tracing.ActionIDAttr, ev.ActionID)
	add(tracing.OutputAttr, strings.Join(ev.Outputs, " "))
	add(tracing.DispatchAttr, res.Dispatch)
	attrs = append(attrs, tracing.Attr{Key: tracing.ToolExitCodeAttr, Value: tracing.Int(int64(res.ExitCode))})
	if h.cfg.Rusage {
		attrs = append(attrs, tracing.UsageAttrs(res.Usage)...)
	}
	s.Attrs = tracing.MergeAttrs(s.Attrs, attrs...)
	s.Status = tracing.ExitStatus(res.ExitCode, res.Err)
	return h.cfg.Record(s)
}
