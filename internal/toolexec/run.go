// Package toolexec implements `gobuildd toolexec`, a transparent -toolexec
// wrapper (ADR 0006). It parses each tool invocation into a
// protocol/toolexec Event, calls read-only hooks before and after the tool,
// and runs the tool unchanged.
package toolexec

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"time"

	"github.com/yanang007/gobuildd/internal/envx"
	"github.com/yanang007/gobuildd/internal/rusage"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Event is one tool invocation by go, parsed from the wrapper's arguments
// by protocol/toolexec.
type Event = toolexec.Event

// Hook observes tool invocations. It gets copies of the event and result and
// cannot change the invocation (ADR 0006). The copies share the event's
// cached compile view, so reading it does not parse the arguments again.
// Each wrapper process runs exactly one tool, so a hook may keep
// per-invocation state in itself between Before and After. Errors and
// panics go to Options.Warn and never fail the tool.
type Hook interface {
	Before(ev Event) error
	After(ev Event, res Result) error
}

// Result is how a tool invocation ended.
type Result struct {
	Start, End time.Time
	ExitCode   int
	Err        error        // set when the tool could not be started or waited for
	Usage      rusage.Usage // CPU time and peak memory of the tool
	// Dispatch is the dispatch decision, for the gobuildd.dispatch span
	// attribute; empty when dispatch is off.
	Dispatch string
}

// Options configures Run.
type Options struct {
	// Trace turns on hooks. Off, and without Dispatch, Run only runs the
	// tool.
	Trace bool
	Hooks []Hook

	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Env            []string // tool environment; nil means os.Environ()

	// Dispatch, when set, may run the tool elsewhere (ADR 0010). It gets a
	// copy of the parsed invocation that shares its cached compile view. It
	// returns handled=false to have Run compile locally. It must write only
	// the tool's own output to stdout and stderr.
	Dispatch func(ev *Event, env []string, stdout, stderr io.Writer) (handled bool, exitCode int, decision string)

	// Warn receives hook errors and panics; nil drops them. It must not be
	// the tool's stderr: go caches a compile's or link's output and replays
	// it on every cache hit, so a warning there would be replayed forever.
	Warn io.Writer
}

// Run runs the tool args[0] with args[1:], the given stdio and environment,
// and returns its exit code. With opts.Trace or opts.Dispatch it parses the
// invocation once, and with opts.Trace it calls each hook's Before and After
// around the tool. Run itself never writes to stdout: the tool's -V=full
// output is part of every action ID.
func Run(args []string, opts Options) int {
	if len(args) == 0 {
		fmt.Fprintln(opts.Stderr, "gobuildd toolexec: missing tool")
		return 2
	}
	env := opts.Env
	if env == nil {
		env = os.Environ()
	}
	if !opts.Trace && opts.Dispatch == nil {
		_, err := runTool(args, env, opts)
		return exitCode(err, opts.Stderr)
	}
	ev := toolexec.Parse(args, envx.Get(env, "TOOLEXEC_IMPORTPATH"))
	if !opts.Trace {
		if handled, code, _ := dispatch(opts, ev, env); handled {
			return code
		}
		_, err := runTool(args, env, opts)
		return exitCode(err, opts.Stderr)
	}
	for _, h := range opts.Hooks {
		callHook(opts.Warn, "before", func() error { return h.Before(ev.Clone()) })
	}
	res := Result{Start: time.Now()}
	if opts.Dispatch != nil {
		var handled bool
		var code int
		handled, code, res.Dispatch = dispatch(opts, ev, env)
		if handled {
			res.End, res.ExitCode = time.Now(), code
			for _, h := range opts.Hooks {
				callHook(opts.Warn, "after", func() error { return h.After(ev.Clone(), res) })
			}
			return code
		}
	}
	usage, err := runTool(args, env, opts)
	res.End = time.Now()
	res.ExitCode = exitCode(err, opts.Stderr)
	res.Usage = usage
	var exitErr *exec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		res.Err = err
	}
	for _, h := range opts.Hooks {
		callHook(opts.Warn, "after", func() error { return h.After(ev.Clone(), res) })
	}
	return res.ExitCode
}

// dispatch calls opts.Dispatch with its own copy of ev. Each hook and the
// dispatcher get their own Clone, so none can change what another sees;
// the clones share the cached compile view.
func dispatch(opts Options, ev Event, env []string) (bool, int, string) {
	d := ev.Clone()
	return opts.Dispatch(&d, env, opts.Stdout, opts.Stderr)
}

func runTool(args, env []string, opts Options) (rusage.Usage, error) {
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Env = env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = opts.Stdin, opts.Stdout, opts.Stderr
	return rusage.Run(cmd, nil)
}

// exitCode maps the tool's run error to the wrapper's exit code: the tool's
// own code, or 1 (with a message) if it did not start or ended by a signal.
func exitCode(err error, stderr io.Writer) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() >= 0 {
		return exitErr.ExitCode()
	}
	fmt.Fprintln(stderr, "gobuildd toolexec:", err)
	return 1
}

// callHook runs one hook call, writing its error or panic to warn (if set).
func callHook(warn io.Writer, phase string, f func() error) {
	if warn == nil {
		warn = io.Discard
	}
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintf(warn, "gobuildd toolexec: %s hook panicked: %v\n", phase, r)
		}
	}()
	if err := f(); err != nil {
		fmt.Fprintf(warn, "gobuildd toolexec: %s hook: %v\n", phase, err)
	}
}
