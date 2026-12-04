package client

import (
	"context"
	"io"
	"os"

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
// parses the trace and dispatch configuration and TRACEPARENT once, builds
// each interceptor once (the dispatcher included), creates the
// TracerProvider and shuts it down after the tool has run. Each interceptor
// is in the chain only when it is on: tracing with GOBUILDD_TRACE, dispatch
// when GOBUILDD_DISPATCH_PACKAGES selects packages (ADR 0010), rusage with
// GOBUILDD_TRACE and GOBUILDD_TRACE_RUSAGE. With tracing and dispatch off it
// reads no other config, does not parse the tool's arguments and only runs
// the tool (ADR 0006). An invalid trace or dispatch setting fails the tool
// with exit 2 and an error naming the variable, without running it; a
// malformed TRACEPARENT only warns.
func Toolexec(args []string, o ToolexecOptions) int {
	env := o.Env
	if env == nil {
		env = os.Environ()
	}
	// Raw read on purpose: GOBUILDD_TRACE and GOBUILDD_DISPATCH_PACKAGES are
	// the zero-cost check of ADR 0006. With both off, toolexec parses no
	// config and only runs the tool, so a globally set -toolexec costs one
	// process start per tool.
	traceOn := envx.Get(env, traceEnv) != ""
	dispOn := dispatchOn(env)
	var ics []ptoolexec.Interceptor
	if traceOn || dispOn {
		// Every interceptor's config is parsed here, before any interceptor
		// is built (ADR 0011), so none gets a partly valid config.
		cfg, err := tracing.ConfigFromEnviron(env, nil)
		if err != nil {
			return configError(o.Stderr, err)
		}
		var dcfg dispatch.Config
		if dispOn {
			if dcfg, _, err = loadDispatch(env); err != nil {
				return configError(o.Stderr, err)
			}
		}
		parent, parentErr := tracectx.FromEnviron(env)
		// Warnings go to the trace session's warnings.log, if there is a
		// session, never to the tool's stderr.
		cfg.Warn = warnLog(cfg, parent)
		if traceOn {
			var tp trace.TracerProvider
			if parentErr == nil {
				newTP := o.TracerProvider
				if newTP == nil {
					newTP = inHouseProvider
				}
				var shutdown func()
				if tp, shutdown = newTP(cfg); shutdown != nil {
					defer shutdown()
				}
			}
			ics = append(ics, toolTracing(cfg, parent, tp, parentErr))
		}
		if dispOn {
			// go is the parent of prog and of every toolexec it runs.
			ics = append(ics, newDispatcher(dcfg, cfg.Warn, dispatch.SpoolPath(os.Getppid())).Interceptor())
		}
		if traceOn && cfg.Rusage {
			ics = append(ics, toolusage.Interceptor())
		}
	}
	return toolexec.Run(context.Background(), args, toolexec.Options{
		Stdin: o.Stdin, Stdout: o.Stdout, Stderr: o.Stderr, Env: env, Interceptors: ics,
	})
}

// exitConfig is the exit code of a tool not run because of an invalid
// setting, as for misuse.
const exitConfig = 2

// configError reports err, an invalid setting, on stderr and returns
// exitConfig. The tool does not run, and go does not cache a failed action,
// so the error does not replay on later cache hits as a warning on the
// tool's stderr would.
func configError(stderr io.Writer, err error) int {
	warnf(stderr, "%v", err)
	return exitConfig
}

// inHouseProvider is the default ToolexecOptions.TracerProvider.
func inHouseProvider(cfg tracing.Config) (trace.TracerProvider, func()) {
	return cfg.TracerProvider(), nil
}

// toolTracing is the executor/tracing interceptor for the trace setup read
// at startup: tool spans are children of parent (TRACEPARENT) and are
// recorded through tp. When TRACEPARENT is malformed (err), every tool
// except the -V=full probe warns in the session instead and runs without a
// span.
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
