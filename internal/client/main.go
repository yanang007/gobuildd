package client

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"go.opentelemetry.io/otel/trace"

	backend "github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/breaker"
	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/cache/remote"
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
// Without GOBUILDD_TRACE it reads no other config and only runs the tool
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
	// One Getenv keeps the exec path free when dispatch is off (ADR 0010).
	if os.Getenv(dispatch.PackagesEnv) != "" {
		if opts.Warn == nil {
			// Dispatch problems go to the trace session's warnings.log, if
			// there is a session, even when tracing is off.
			opts.Warn = tooltrace.WarnLog(os.Environ())
		}
		opts.Dispatch = dispatcher(opts.Warn)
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
	spool, err := progDispatchSpool(os.Environ())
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
		DispatchSpool: spool,
	}
	if tracingOn() {
		opts.Trace, opts.TraceParent = progTrace()
	}
	return Run(context.Background(), os.Stdin, os.Stdout, os.Stderr, opts)
}

// progDispatchSpool returns the go command's dispatch spool path, or "" when
// dispatch is off. Prog starts once per build, so it validates the dispatch
// rules here: a bad GOBUILDD_DISPATCH_PACKAGES fails the build at startup,
// naming the variable. The per-tool hook still fails open.
func progDispatchSpool(env []string) (string, error) {
	_, ok, err := dispatch.ConfigFromEnv(env)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", nil
	}
	// go is the parent of prog and of every toolexec it runs.
	return dispatch.SpoolPath(os.Getppid()), nil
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

// dispatcher returns the toolexec dispatch hook. It appends each decision
// to the dispatch spool of the go command for `gobuildd prog`'s stats line.
// Problems, including a bad dispatch setting, go to warn, never to the
// tool's stderr.
func dispatcher(warn io.Writer) func(ev *toolexec.Event, env []string, stdout, stderr io.Writer) (bool, int, string) {
	return func(ev *toolexec.Event, env []string, stdout, stderr io.Writer) (bool, int, string) {
		cfg, ok, err := dispatch.ConfigFromEnv(env)
		if err != nil {
			warnf(warn, "dispatch disabled: %v", err)
			return false, 0, ""
		}
		if !ok {
			return false, 0, ""
		}
		out := dispatch.New(cfg).Try(ev, env, stdout, stderr)
		decision := out.Decision()
		if out.Err != nil {
			warnf(warn, "dispatch %s: %v", decision, out.Err)
		}
		if decision != "local" {
			if err := dispatch.AppendRecord(dispatch.SpoolPath(os.Getppid()), decision); err != nil {
				warnf(warn, "dispatch spool: %v", err)
			}
		}
		return out.Handled, out.ExitCode, decision
	}
}

func warnf(w io.Writer, format string, args ...any) {
	if w != nil {
		fmt.Fprintf(w, "gobuildd toolexec: "+format+"\n", args...)
	}
}
