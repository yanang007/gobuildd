package tracecmd

import (
	"context"
	"fmt"
	"sync"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/yanang007/gobuildd/executor/rusage"
	"github.com/yanang007/gobuildd/executor/sigforward"
	"github.com/yanang007/gobuildd/internal/tracectx"
	"github.com/yanang007/gobuildd/internal/tracing"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// exitCannotRun is the exit code of `trace exec` when it cannot set up the
// command at all, as sh's 127. Once the command runs, the exit code is the
// one Exec reports.
const exitCannotRun = 127

// execCmd runs `trace exec [--go] [--preset names]... [-n name] [-s service]
// [-a k=v]... -- cmd args`: Begin a span, run cmd with TRACEPARENT set to it
// and the environment of each enabled preset, then End it with the exit
// code, exporting the session when it was the outermost span. It returns
// cmd's exit code; tracing errors only warn.
func execCmd(args []string, opts Options, cfg tracing.Config) int {
	fs := newFlagSet("trace exec", opts)
	var sf SpanFlags
	sf.Register(fs, "")
	enabled := map[string]bool{}
	registerPresets(fs, enabled)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	argv := fs.Args()
	if len(argv) == 0 {
		fmt.Fprintf(opts.Stderr, "gobuildd trace exec: no command\n%s\n", usage)
		return 2
	}
	if sf.Name == "" {
		sf.Name = argv[0]
	}
	if enabled[presetGo] {
		env, ok := applyGoPreset(opts.Environ, opts.Stderr)
		if !ok {
			return exitCannotRun
		}
		opts.Environ = env
		// The preset sets tracing variables (GOBUILDD_TRACE_RUSAGE,
		// GOBUILDD_TRACE_FILE), so the config is read again from the new
		// environment. The preset only adds valid values to settings Run
		// has already checked.
		var err error
		if cfg, err = tracing.ConfigFromEnviron(env, opts.Stderr); err != nil {
			configError(opts.Stderr, "exec", err)
			return 2
		}
	}
	return execSpan(argv, sf, opts, cfg)
}

// execSpan runs argv in a span described by sf, with the tracing config
// cfg, as `trace exec` does.
func execSpan(argv []string, sf SpanFlags, opts Options, cfg tracing.Config) int {
	environ := opts.Environ
	tp, beginErr := Begin(opts.Environ, cfg, sf, BeginFlags{})
	if beginErr != nil {
		warn(opts.Stderr, "exec", beginErr)
	} else {
		environ = append(append([]string(nil), opts.Environ...), tracectx.TraceparentEnv+"="+tp)
	}

	res, usage := run(argv, environ, opts)
	// The command's own non-zero exit is not an error of trace exec; a start
	// failure, a signal or a wait failure is, and is reported as the tool
	// spans report it.
	var runErr error
	if out := toolexec.Classify(res); !out.Exited {
		runErr = out.Err
	}
	if runErr != nil {
		fmt.Fprintf(opts.Stderr, "gobuildd trace exec: %v\n", runErr)
	}
	if beginErr != nil {
		return res.ExitCode
	}

	attrs := []tracing.Attr{{Key: tracing.ExitCodeAttr, Value: tracing.Int(int64(res.ExitCode))}}
	status := tracing.ExitStatus(res.ExitCode, runErr)
	_, err := closeSpan(environ, cfg, attrs, usage, status, func(outermost bool) bool { return outermost })
	if err != nil {
		warn(opts.Stderr, "exec", err)
	}
	return res.ExitCode
}

// run runs argv with environ and the given stdio through the shared
// interceptor chain: executor/sigforward forwards interrupt and terminate
// signals to the command, so this process survives them to close and
// export the span, and executor/rusage measures the command. It returns
// Exec's Result and the resource usage attributes, none when the command
// did not start.
func run(argv, environ []string, opts Options) (toolexec.Result, []tracing.Attr) {
	inv := toolexec.NewInvocation(toolexec.Event{Path: argv[0], Args: argv[1:]}, environ, "", opts.Stdin, opts.Stdout, opts.Stderr)
	span := &usageSpan{}
	ctx := trace.ContextWithSpan(context.Background(), span)
	res := toolexec.Chain(toolexec.Exec, sigforward.Interceptor(), rusage.Interceptor())(ctx, inv)
	return res, span.attrs()
}

// usageSpan is the recording span the rusage interceptor writes to. It only
// collects attributes, which closeSpan adds to the command span: that span
// lives in the trace session's spool, opened by Begin and closed by another
// process's End as well as this one's, not as an OpenTelemetry span.
type usageSpan struct {
	noop.Span

	mu  sync.Mutex
	kvs []attribute.KeyValue
}

func (*usageSpan) IsRecording() bool { return true }

func (s *usageSpan) SetAttributes(kv ...attribute.KeyValue) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.kvs = append(s.kvs, kv...)
}

// attrs returns the collected attributes as span attributes.
func (s *usageSpan) attrs() []tracing.Attr {
	s.mu.Lock()
	defer s.mu.Unlock()
	return tracing.FromOTel(s.kvs)
}
