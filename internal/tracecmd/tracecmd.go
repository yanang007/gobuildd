// Package tracecmd implements `gobuildd trace begin|end|set|export|exec` (ADR
// 0007). Usage errors (bad flags, unknown command) and invalid tracing
// settings exit 2. Otherwise every command fails open, a malformed
// TRACEPARENT included: it warns on stderr and exits 0 on its own errors
// (exec exits with its command's code), and begin and end print the
// unchanged TRACEPARENT when they cannot open or close a span.
package tracecmd

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strconv"
	"time"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/internal/diagnostics"
	"github.com/yanang007/gobuildd/internal/tracectx"
	"github.com/yanang007/gobuildd/internal/tracing"
	"github.com/yanang007/gobuildd/warnlog"
)

// Main runs the trace command on process stdio. Only this entry point
// changes the process logger, so callers can run concurrent sets with Run.
func Main(args []string) int {
	defer diagnostics.Install(os.Stderr, "gobuildd trace: ")()
	return Run(args, Options{Environ: os.Environ(), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
}

// Options configures Run.
type Options struct {
	Environ        []string  // the command's environment, as os.Environ
	Stdin          io.Reader // passed to the command of `trace exec`
	Stdout, Stderr io.Writer
}

const usage = "usage: gobuildd trace begin [-n name] [-s service] [-k kind] [-a k=v]... [--key K] [--start T] [--no-record] | end [-a k=v]... [--exit-code N] [--status ok|error] [-m message] [--export] | set -a k=v... | export [--all] | exec [--go] [--preset name[,name]]... [-n name] [-s service] [-k kind] [-a k=v]... -- cmd [args...]"

// command runs one trace command with its arguments and the tracing config
// Run parsed from opts.Environ.
type command func(args []string, opts Options, cfg tracing.Config) int

// Run runs `gobuildd trace args...` and returns its exit code. A usage
// error (bad flags, unknown command) or an invalid tracing setting is
// misuse and exits 2, before the command does anything. Run parses the
// tracing config once and passes it to the command. Runtime errors of
// tracing, a malformed TRACEPARENT included, only warn: begin, end, set and
// export then exit 0, and exec exits with its command's code.
func Run(args []string, opts Options) int {
	if len(args) == 0 {
		fmt.Fprintln(opts.Stderr, usage)
		return 2
	}
	// The command is looked up before the config is parsed, so an unknown
	// command is reported as misuse whatever the environment holds.
	cmds := map[string]command{
		"begin":  begin,
		"end":    end,
		"set":    set,
		"export": export,
		"exec":   execCmd,
	}
	cmd, ok := cmds[args[0]]
	if !ok {
		fmt.Fprintf(opts.Stderr, "gobuildd trace: unknown command %q\n%s\n", args[0], usage)
		return 2
	}
	cfg, err := tracing.ConfigFromEnviron(opts.Environ)
	if err != nil {
		configError(opts.Stderr, args[0], err)
		return 2
	}
	cfg.Report = opts.Stderr
	return cmd(args[1:], opts, cfg)
}

// configError reports err, an invalid tracing setting, for command cmd.
func configError(stderr io.Writer, cmd string, err error) {
	fmt.Fprintf(stderr, "gobuildd trace %s: %v\n", cmd, err)
}

// SpanFlags are the flags that describe a span: -n name, -s service and
// repeatable -a key=value, and -k kind. `trace exec` reuses them.
type SpanFlags struct {
	Name    string
	Service string
	Attrs   []tracing.Attr
	Kind    tracing.SpanKind
}

// Register adds -n, -s, -a and -k to fs, with defaultName for -n.
func (f *SpanFlags) Register(fs *flag.FlagSet, defaultName string) {
	fs.StringVar(&f.Name, "n", defaultName, "span `name`")
	fs.StringVar(&f.Service, "s", "", "`service` name (default $OTEL_SERVICE_NAME)")
	registerAttrs(fs, &f.Attrs)
	fs.Func("k", "span `kind`: internal (default), server, client, producer or consumer", func(s string) error {
		k, err := tracing.ParseKind(s)
		f.Kind = k
		return err
	})
}

// registerAttrs adds the repeatable -a key=value flag to fs, merging into
// attrs.
func registerAttrs(fs *flag.FlagSet, attrs *[]tracing.Attr) {
	fs.Func("a", "span attribute `key=value`, repeatable (adds to or overrides $GOBUILDD_TRACE_ATTRS)", func(s string) error {
		a, err := tracing.ParseAttr(s)
		if err != nil {
			return err
		}
		*attrs = tracing.MergeAttrs(*attrs, a)
		return nil
	})
}

// Apply returns cfg with the -s and -k overrides.
func (f SpanFlags) Apply(cfg tracing.Config) tracing.Config {
	cfg.Kind = f.Kind
	if f.Service != "" {
		cfg.Service = f.Service
	}
	return cfg
}

func begin(args []string, opts Options, cfg tracing.Config) int {
	fs := newFlagSet("trace begin", opts)
	var sf SpanFlags
	sf.Register(fs, "span")
	var bf BeginFlags
	fs.StringVar(&bf.Key, "key", "", "derive the span, and without a parent the trace, from `K` instead of $GOBUILDD_TRACE_KEY")
	fs.BoolVar(&bf.NoRecord, "no-record", false, "only print the traceparent; record no span")
	fs.Func("start", "start `time` of the span: RFC 3339 or Unix seconds (default now)", func(s string) error {
		t, err := parseStart(s)
		bf.Start = t
		return err
	})
	if err := fs.Parse(args); err != nil {
		return 2
	}
	tp, err := Begin(opts.Environ, cfg, sf, bf)
	fmt.Fprintln(opts.Stdout, tp)
	if err != nil {
		warn("begin", err)
	}
	return 0
}

func end(args []string, opts Options, cfg tracing.Config) int {
	fs := newFlagSet("trace end", opts)
	var attrs []tracing.Attr
	registerAttrs(fs, &attrs)
	export := fs.Bool("export", false, "also export the session")
	exitCode := fs.String("exit-code", "", "set process.exit.code, and status error when not 0")
	statusFlag := fs.String("status", "", "set the span status: ok or error (overrides --exit-code)")
	message := fs.String("m", "", "status `message`")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	attrs, status, err := endStatus(attrs, *exitCode, *statusFlag, *message)
	if err != nil {
		fmt.Fprintf(opts.Stderr, "gobuildd trace end: %v\n%s\n", err, usage)
		return 2
	}
	tp, err := closeSpan(opts.Environ, cfg, attrs, nil, status, func(bool) bool { return *export })
	fmt.Fprintln(opts.Stdout, tp)
	if err != nil {
		warn("end", err)
	}
	return 0
}

// endStatus turns the --exit-code, --status and -m flags of `trace end`
// into the attributes and status of the span. An exit code sets
// process.exit.code and, when not 0, status error as `trace exec` does;
// --status replaces that status and -m its message.
func endStatus(attrs []tracing.Attr, exitCode, status, message string) ([]tracing.Attr, tracing.Status, error) {
	var st tracing.Status
	if exitCode != "" {
		code, err := strconv.Atoi(exitCode)
		if err != nil {
			return nil, st, fmt.Errorf("--exit-code %q: want an integer", exitCode)
		}
		attrs = tracing.MergeAttrs(attrs, tracing.Attr{Key: tracing.ExitCodeAttr, Value: tracing.Int(int64(code))})
		st = tracing.ExitStatus(code, nil)
	}
	switch status {
	case "":
	case "ok":
		st = tracing.Status{Code: tracing.StatusOK}
	case "error":
		st = tracing.Status{Code: tracing.StatusError}
	default:
		return nil, st, fmt.Errorf("--status %q: want ok or error", status)
	}
	if message != "" {
		st.Message = message
	}
	return attrs, st, nil
}

// BeginFlags are the flags only `trace begin` has.
type BeginFlags struct {
	// Key, if set, replaces GOBUILDD_TRACE_KEY for this begin: it derives
	// the span ID, the trace ID without a parent, and the session dir, so
	// every job of a pipeline computes the same pipeline span.
	Key string
	// NoRecord prints the traceparent without opening a span.
	NoRecord bool
	Start    time.Time // start time; zero means now
}

// parseStart parses --start: RFC 3339, or Unix seconds with an optional
// fraction.
func parseStart(s string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, nil
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		sec := int64(f)
		return time.Unix(sec, int64((f-float64(sec))*1e9)), nil
	}
	return time.Time{}, fmt.Errorf("start %q: want RFC 3339 or Unix seconds", s)
}

// Begin opens a child of the span in environ's TRACEPARENT (a root without
// one) with the tracing config cfg, as sf and the `trace begin` flags bf
// describe, and returns its traceparent. On error it returns environ's
// TRACEPARENT unchanged, so the caller can always print the result.
func Begin(environ []string, cfg tracing.Config, sf SpanFlags, bf BeginFlags) (string, error) {
	// Raw read on purpose: TRACEPARENT is W3C trace context set by whatever
	// started the build, not gobuildd config, and is echoed back unchanged.
	unchanged := envx.Get(environ, tracectx.TraceparentEnv)
	parent, err := tracectx.FromEnviron(environ)
	if err != nil {
		return unchanged, err
	}
	cfg = sf.Apply(cfg)
	if bf.Key != "" {
		cfg.Key = bf.Key
	}
	cfg.Start = bf.Start
	if bf.NoRecord {
		return tracectx.Traceparent(cfg.Derive(parent)), nil
	}
	sc, err := cfg.Begin(parent, sf.Name, sf.Attrs)
	if err != nil {
		return unchanged, err
	}
	return tracectx.Traceparent(sc), nil
}

// End closes the span in environ's TRACEPARENT with the tracing config cfg,
// adding attrs, and returns its parent's traceparent ("" at the root). With
// export set, the span's session is exported afterwards; a failed export is
// returned as the error together with the parent's traceparent. On a
// failure to close, End returns environ's TRACEPARENT unchanged.
func End(environ []string, cfg tracing.Config, attrs []tracing.Attr, export bool) (string, error) {
	return closeSpan(environ, cfg, attrs, nil, tracing.Status{}, func(bool) bool { return export })
}

// closeSpan is End with a status, and export decided from whether the span
// was the outermost of its session. usage, the resource usage attributes
// of the command `trace exec` ran, is added when GOBUILDD_TRACE_RUSAGE is
// on.
func closeSpan(environ []string, cfg tracing.Config, attrs, usage []tracing.Attr, status tracing.Status, export func(outermost bool) bool) (string, error) {
	// Raw read on purpose: TRACEPARENT is W3C trace context set by whatever
	// started the build, not gobuildd config, and is echoed back unchanged.
	unchanged := envx.Get(environ, tracectx.TraceparentEnv)
	cur, err := tracectx.FromEnviron(environ)
	if err != nil {
		return unchanged, err
	}
	if cfg.Rusage {
		attrs = append(attrs, usage...)
	}
	parent, outermost, err := cfg.EndStatus(cur, attrs, status)
	if err != nil {
		return unchanged, err
	}
	tp := tracectx.Traceparent(parent)
	if export(outermost) {
		return tp, cfg.Export(cfg.SessionDirFor(cur.TraceID()))
	}
	return tp, nil
}

func set(args []string, opts Options, cfg tracing.Config) int {
	fs := newFlagSet("trace set", opts)
	var attrs []tracing.Attr
	registerAttrs(fs, &attrs)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := Set(opts.Environ, cfg, attrs); err != nil {
		warn("set", err)
	}
	return 0
}

// Set adds attrs to the open span in environ's TRACEPARENT, in the session
// of the tracing config cfg; End and Export merge them into it. Concurrent
// calls are safe.
func Set(environ []string, cfg tracing.Config, attrs []tracing.Attr) error {
	cur, err := tracectx.FromEnviron(environ)
	if err != nil {
		return err
	}
	return cfg.Set(cur, attrs)
}

func export(args []string, opts Options, cfg tracing.Config) int {
	fs := newFlagSet("trace export", opts)
	all := fs.Bool("all", false, "export every session under the base dir")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if err := Export(opts.Environ, cfg, *all); err != nil {
		warn("export", err)
	}
	return 0
}

// Export exports, with the tracing config cfg, the current session (the
// one of environ's TRACEPARENT, or of GOBUILDD_TRACE_SESSION_DIR or
// GOBUILDD_TRACE_KEY), or with all every session under the base dir. Spans
// still open are closed now with status error. Exported sessions are
// emptied.
func Export(environ []string, cfg tracing.Config, all bool) error {
	if all {
		return cfg.ExportAll()
	}
	cur, err := tracectx.FromEnviron(environ)
	identified := cfg.SessionDir != "" || cfg.Key != ""
	if err != nil {
		// A directory or key identifies tool warnings independently of
		// TRACEPARENT. Leave spans untouched until the parent is fixed.
		if identified {
			warnlog.Drain(cfg.SessionDirFor(cur.TraceID()), cfg.Report)
		}
		return err
	}
	if !cur.IsValid() && !identified {
		return errors.New("no current session: set TRACEPARENT, GOBUILDD_TRACE_KEY or GOBUILDD_TRACE_SESSION_DIR, or use --all")
	}
	return cfg.Export(cfg.SessionDirFor(cur.TraceID()))
}

func newFlagSet(name string, opts Options) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(opts.Stderr)
	return fs
}

func warn(cmd string, err error) {
	slog.Warn(cmd, "err", err)
}
