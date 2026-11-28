package client

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"time"

	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gocached/backend"
	"github.com/yanang007/gocached/backend/breaker"
	"github.com/yanang007/gocached/backend/disk"
	"github.com/yanang007/gocached/backend/remote"
	"github.com/yanang007/gocached/chain"
	"github.com/yanang007/gocached/internal/toolexec"
	"github.com/yanang007/gocached/internal/tooltrace"
	"github.com/yanang007/gocached/internal/tracectx"
	"github.com/yanang007/gocached/internal/tracing"
	"github.com/yanang007/gocached/internal/wire"
	"github.com/yanang007/gocached/protocol/gocache"
)

// traceEnv turns on tool and prog spans when set to any non-empty value.
const traceEnv = "GOCACHED_TRACE"

// tracingOn reports whether traceEnv is set.
func tracingOn() bool { return os.Getenv(traceEnv) != "" }

// RunToolexec runs one tool for go's -toolexec with the process's stdio and
// returns its exit code. args are the tool and its arguments, untouched.
// Without GOCACHED_TRACE it reads no other config and only runs the tool
// (ADR 0006).
func RunToolexec(args []string) int {
	opts := toolexec.Options{
		Trace:  tracingOn(),
		Stdin:  os.Stdin,
		Stdout: os.Stdout,
		Stderr: os.Stderr,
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
		DrainTimeout:  time.Duration(cfg.DrainTimeout),
		Upload:        cfg.upload(),
		UploadTimeout: time.Duration(cfg.UploadTimeout),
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
		fmt.Fprintln(os.Stderr, "gocached trace: warning:", err)
		return tracing.Config{}, trace.SpanContext{}
	}
	if !parent.IsValid() {
		return tracing.Config{}, parent
	}
	cfg, err := tracing.ConfigFromEnviron(os.Environ(), os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gocached trace: warning:", err)
	}
	return cfg, parent
}
