package client

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"go.opentelemetry.io/otel/trace"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/breaker"
	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/cache/remote"
	"github.com/yanang007/gobuildd/executor/tool"
	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/toolexec"
	"github.com/yanang007/gobuildd/internal/tooltrace"
	"github.com/yanang007/gobuildd/internal/tracectx"
	"github.com/yanang007/gobuildd/internal/tracing"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// traceEnv turns on tool and prog spans when set to any non-empty value.
const traceEnv = "GOBUILDD_TRACE"

// tracingOn reports whether traceEnv is set.
func tracingOn() bool { return os.Getenv(traceEnv) != "" }

// RunToolexec runs one tool for go's -toolexec with the process's stdio and
// returns its exit code. args are the tool and its arguments, untouched.
// With tracing and dispatch off, go's invocation goes directly to Native.
func RunToolexec(args []string) int {
	ctx := context.Background()
	inv := tool.Invocation{Args: args, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	traceOn, dispatchOn := tracingOn(), os.Getenv(dispatch.PackagesEnv) != ""
	if len(args) == 0 || !traceOn && !dispatchOn {
		return tool.Native(ctx, inv).ExitCode
	}

	inv.Env = os.Environ()
	warn := tooltrace.WarnLog(inv.Env)
	var interceptors []tool.Interceptor
	if traceOn {
		interceptors = append(interceptors, toolexec.Observe(tooltrace.Hooks(inv.Env), warn))
	} else {
		ctx = upstreamContext(ctx)
	}
	if dispatchOn {
		cfg, ok, err := dispatch.ConfigFromEnv(inv.Env)
		if err != nil {
			fmt.Fprintf(warn, "gobuildd toolexec: dispatch disabled: %v\n", err)
		} else if ok {
			interceptors = append(interceptors, dispatch.New(cfg).Interceptor(warn, dispatch.SpoolPath(os.Getppid())))
		}
	}
	run := tool.Chain(tool.Native, interceptors...)
	return run(ctx, inv).ExitCode
}

// RunProg reads Config from the environment and serves one go command's
// GOCACHEPROG session on the process's stdio.
func RunProg() error {
	cfg, err := ConfigFromEnv()
	if err != nil {
		return err
	}
	cache, err := disk.New(cfg.Dir)
	if err != nil {
		return err
	}
	var rest []backend.Backend
	if cfg.URL != "" {
		client := &http.Client{Transport: wire.NodeTagTransport(string(cfg.NodeTag), wire.BearerTransport(cfg.Token, nil))}
		rest = append(rest, breaker.New(remote.New(cfg.URL, client), breakerMaxFailures, time.Duration(cfg.RemoteTimeout)))
	}
	opts := Options{
		Chain:         chain.New(cache, rest...),
		Quiet:         bool(cfg.Quiet),
		Skip:          gocache.Set(cfg.SkipKinds),
		SkipCommands:  cfg.SkipCommands,
		DrainTimeout:  time.Duration(cfg.DrainTimeout),
		Upload:        cfg.upload(),
		UploadTimeout: time.Duration(cfg.UploadTimeout),
	}
	if os.Getenv(dispatch.PackagesEnv) != "" {
		// go is the parent of prog and of every toolexec it runs.
		opts.DispatchSpool = dispatch.SpoolPath(os.Getppid())
	}
	ctx := context.Background()
	if tracingOn() {
		opts.Trace, opts.TraceParent = progTrace()
	} else if cfg.URL != "" {
		ctx = upstreamContext(ctx)
	}
	return Run(ctx, os.Stdin, os.Stdout, os.Stderr, opts)
}

// upstreamContext propagates TRACEPARENT on outgoing requests even when
// local span recording is off.
func upstreamContext(ctx context.Context) context.Context {
	if parent, _ := tracectx.FromEnv(); parent.IsValid() {
		return trace.ContextWithRemoteSpanContext(ctx, parent)
	}
	return ctx
}

// progTrace reads the tracing environment for prog spans. Tracing fails
// open: a bad setting is a warning, and without a valid TRACEPARENT the
// returned parent is invalid, so nothing is recorded.
func progTrace() (tracing.Config, trace.SpanContext) {
	parent, err := tracectx.FromEnv()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gobuildd trace: warning:", err)
		return tracing.Config{}, trace.SpanContext{}
	}
	if !parent.IsValid() {
		return tracing.Config{}, parent
	}
	cfg, err := tracing.ConfigFromEnviron(os.Environ(), os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gobuildd trace: warning:", err)
	}
	return cfg, parent
}
