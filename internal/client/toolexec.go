package client

import (
	"context"
	"io"
	"os"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	toolusage "github.com/yanang007/gobuildd/executor/rusage"
	toolspan "github.com/yanang007/gobuildd/executor/tracing"
	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/envx"
	"github.com/yanang007/gobuildd/internal/toolexec"
	"github.com/yanang007/gobuildd/internal/tracectx"
	"github.com/yanang007/gobuildd/internal/tracing"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

// ToolexecOptions configures Toolexec.
type ToolexecOptions struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Env            []string // tool environment; nil means os.Environ()

	// TracerProvider returns the provider of tool spans for the trace
	// configuration, and a function that Toolexec calls after the tool has
	// run (nil for none). Nil means the in-house provider,
	// tracing.Config.TracerProvider (docs/research/otel-sdk-toolexec.md).
	TracerProvider func(cfg tracing.Config) (trace.TracerProvider, func())
}

// RunToolexec runs one tool for go's -toolexec with the process's stdio and
// environment and returns its exit code. args are the tool and its
// arguments, untouched.
func RunToolexec(args []string) int {
	return Toolexec(args, ToolexecOptions{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
}

// Toolexec runs one tool through the chain of ADR 0011 in its fixed order:
// tracing, dispatch, rusage, Exec. It is the chain's composition root: it
// reads the trace configuration and TRACEPARENT once, creates the
// TracerProvider and shuts it down after the tool has run. Each interceptor
// is in the chain only when it is on: tracing with GOBUILDD_TRACE, dispatch
// with GOBUILDD_DISPATCH_PACKAGES (ADR 0010), rusage with GOBUILDD_TRACE
// and GOBUILDD_TRACE_RUSAGE. With none of them it reads no other config,
// does not parse the tool's arguments and only runs the tool (ADR 0006).
func Toolexec(args []string, o ToolexecOptions) int {
	env := o.Env
	if env == nil {
		env = os.Environ()
	}
	traceOn := envx.Get(env, traceEnv) != ""
	dispatchOn := envx.Get(env, dispatch.PackagesEnv) != ""
	var ics []ptoolexec.Interceptor
	if traceOn || dispatchOn {
		cfg, cfgErr := tracing.ConfigFromEnviron(env, nil)
		parent, parentErr := tracectx.FromEnviron(env)
		// Problems go to the trace session's warnings.log, if there is a
		// session, never to the tool's stderr.
		cfg.Warn = warnLog(cfg, parent)
		if traceOn {
			err := parentErr
			if err == nil {
				err = cfgErr
			}
			var tp trace.TracerProvider
			if err == nil {
				newTP := o.TracerProvider
				if newTP == nil {
					newTP = inHouseProvider
				}
				var shutdown func()
				if tp, shutdown = newTP(cfg); shutdown != nil {
					defer shutdown()
				}
			}
			ics = append(ics, toolTracing(cfg, parent, tp, err))
		}
		if dispatchOn {
			ics = append(ics, dispatchInterceptor(dispatcher(cfg.Warn)))
		}
		if traceOn && cfg.Rusage {
			ics = append(ics, toolusage.Interceptor())
		}
	}
	return toolexec.Run(context.Background(), args, toolexec.Options{
		Stdin: o.Stdin, Stdout: o.Stdout, Stderr: o.Stderr, Env: env, Interceptors: ics,
	})
}

// inHouseProvider is the default ToolexecOptions.TracerProvider.
func inHouseProvider(cfg tracing.Config) (trace.TracerProvider, func()) {
	return cfg.TracerProvider(), nil
}

// toolTracing is the executor/tracing interceptor for the trace setup read
// at startup: tool spans are children of parent (TRACEPARENT) and are
// recorded through tp. When TRACEPARENT or a trace setting is malformed
// (err), every tool except the -V=full probe warns in the session instead
// and runs without a span.
func toolTracing(cfg tracing.Config, parent trace.SpanContext, tp trace.TracerProvider, err error) ptoolexec.Interceptor {
	if err != nil {
		return func(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
			if !inv.Event().VersionProbe {
				warnf(cfg.Warn, "trace: %v", err)
			}
			return next(ctx, inv)
		}
	}
	span := toolspan.Interceptor(tp, toolspan.Options{
		Skip: func(ev ptoolexec.Event) bool { return cfg.Skip(toolspan.SkipKey(ev)) },
	})
	return func(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
		return span(trace.ContextWithRemoteSpanContext(ctx, parent), inv, next)
	}
}

// dispatchInterceptor adapts the dispatch hook to the chain until dispatch
// becomes its own interceptor (#141). It writes the decision to the span in
// ctx and returns the remote compile's Result when it handled the tool.
func dispatchInterceptor(d func(ev *ptoolexec.Event, env []string, stdout, stderr io.Writer) (bool, int, string)) ptoolexec.Interceptor {
	return func(ctx context.Context, inv *ptoolexec.Invocation, next ptoolexec.Handler) ptoolexec.Result {
		ev := inv.Event()
		handled, code, decision := d(&ev, inv.Env(), inv.Stdout(), inv.Stderr())
		if decision != "" {
			trace.SpanFromContext(ctx).SetAttributes(attribute.String(tracing.DispatchAttr, decision))
		}
		if handled {
			return ptoolexec.Result{ExitCode: code}
		}
		return next(ctx, inv)
	}
}

// warnLog returns where toolexec's warnings go for cfg and the current
// span cur (from TRACEPARENT): the capped warnings.log of the trace session
// (from cur, GOBUILDD_TRACE_SESSION_DIR or GOBUILDD_TRACE_KEY), never the
// tool's stderr, which go caches and replays on every cache hit. Without a
// session the warnings are dropped.
func warnLog(cfg tracing.Config, cur trace.SpanContext) io.Writer {
	if !cur.IsValid() && cfg.SessionDir == "" && cfg.Key == "" {
		return io.Discard
	}
	return tracing.WarnLog(cfg.SessionDirFor(cur.TraceID()))
}
