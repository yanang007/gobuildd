package client

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/envx"
	toolusage "github.com/yanang007/gobuildd/executor/rusage"
	"github.com/yanang007/gobuildd/executor/serial"
	toolspan "github.com/yanang007/gobuildd/executor/tracing"
	"github.com/yanang007/gobuildd/internal/diagnostics"
	"github.com/yanang007/gobuildd/internal/dispatch"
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

	// DispatchSpool resolves the statistics spool for a non-local decision.
	// Nil uses the parent go command's PID.
	DispatchSpool func() string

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
// tracing, dispatch, serial, rusage, Exec. It parses configuration once,
// builds only enabled interceptors and shuts down the TracerProvider after
// the tool runs. With all interceptors off it expands response files and
// runs the tool without parsing an Event (ADR 0006). Invalid tracing or
// dispatch settings exit 2 before execution. A malformed TRACEPARENT or
// invalid serial setting only warns. Toolexec controls the process logger
// for the duration of the command and must not run concurrently.
func Toolexec(args []string, o ToolexecOptions) int {
	env := o.Env
	if env == nil {
		env = os.Environ()
	}
	// Raw reads for the zero-cost check of ADR 0006.
	traceOn := envx.Get(env, traceEnv) != ""
	dispOn := dispatchOn(env)
	serialOn := packageRulesOn(env, serial.PackagesEnv)
	var ics []ptoolexec.Interceptor
	if traceOn || dispOn || serialOn {
		// Every interceptor's config is parsed here, before any interceptor
		// is built (ADR 0011), so none gets a partly valid config.
		defer diagnostics.Install(&toolWarnings{env: env}, "gobuildd toolexec: ")()
		var cfg tracing.Config
		// ADR 0007 requires dispatch to validate trace settings too.
		if traceOn || dispOn {
			var err error
			cfg, err = tracing.ConfigFromEnviron(env)
			if err != nil {
				return configError(o.Stderr, err)
			}
		}
		var dcfg dispatch.Config
		if dispOn {
			var err error
			if dcfg, _, err = loadDispatch(env); err != nil {
				return configError(o.Stderr, err)
			}
		}
		var scfg serial.Config
		if serialOn {
			if err := envx.ParseEnviron(&scfg, env); err != nil {
				slog.Warn("serial disabled", "err", err)
				serialOn = false
			}
		}
		if traceOn {
			parent, parentErr := tracectx.FromEnviron(env)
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
			if o.DispatchSpool == nil {
				o.DispatchSpool = goDispatchSpool
			}
			ics = append(ics, newDispatcher(dcfg, o.DispatchSpool).Interceptor())
		}
		if serialOn {
			ics = append(ics, serial.Interceptor(scfg))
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
	if stderr != nil {
		fmt.Fprintln(stderr, "gobuildd toolexec:", err)
	}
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
				slog.Warn("trace", "err", err)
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
