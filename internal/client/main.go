package client

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/breaker"
	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/cache/remote"
	"github.com/yanang007/gobuildd/internal/dispatchstats"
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
// With tracing and dispatch disabled the wrapper takes its direct tool path.
func RunToolexec(args []string) int {
	opts := toolexec.Options{
		Trace:            tracingOn(),
		DispatchPackages: os.Getenv("GOBUILDD_DISPATCH_PACKAGES"),
		Stdin:            os.Stdin,
		Stdout:           os.Stdout,
		Stderr:           os.Stderr,
	}
	if opts.Trace {
		env := os.Environ()
		opts.Hooks = tooltrace.Hooks(env)
		opts.Warn = tooltrace.WarnLog(env)
	}
	return toolexec.Run(args, opts)
}

// RunProg reads Config from the environment and serves one go command's
// GOCACHEPROG session on the process's stdio.
func RunProg() error {
	cfg, err := ConfigFromEnv()
	if err != nil {
		return err
	}
	local, err := disk.New(cfg.Dir)
	if err != nil {
		return err
	}
	var rest []cache.Backend
	if cfg.URL != "" {
		client := &http.Client{Transport: wire.NodeTagTransport(string(cfg.NodeTag), wire.BearerTransport(cfg.Token, nil))}
		rest = append(rest, breaker.New(remote.New(cfg.URL, client), breakerMaxFailures, time.Duration(cfg.RemoteTimeout)))
	}
	opts := Options{
		Chain:         chain.New(local, rest...),
		Quiet:         bool(cfg.Quiet),
		Skip:          gocache.Set(cfg.SkipKinds),
		SkipCommands:  cfg.SkipCommands,
		DrainTimeout:  time.Duration(cfg.DrainTimeout),
		Upload:        cfg.upload(),
		UploadTimeout: time.Duration(cfg.UploadTimeout),
	}
	if os.Getenv("GOBUILDD_DISPATCH_PACKAGES") != "" && !opts.Quiet {
		opts.dispatch = dispatchstats.Start()
		defer opts.dispatch.Close()
	}
	if tracingOn() {
		opts.Trace, opts.TraceParent = progTrace()
	}
	return Run(context.Background(), os.Stdin, os.Stdout, os.Stderr, opts)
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
