// Package toolexec implements `gobuildd toolexec`, a transparent -toolexec
// wrapper. It runs tools locally by default, dispatches selected compiles
// (ADR 0010), and calls read-only tracing hooks around the invocation.
package toolexec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/dispatchstats"
	"github.com/yanang007/gobuildd/internal/envx"
	"github.com/yanang007/gobuildd/internal/procx"
	"github.com/yanang007/gobuildd/internal/rules"
	"github.com/yanang007/gobuildd/internal/rusage"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Event is one tool invocation by go, parsed from the wrapper's arguments
// by protocol/toolexec.
type Event = toolexec.Event

// Hook observes tool invocations. It gets copies of the event and result and
// cannot change the invocation (ADR 0006). Each wrapper process runs exactly
// one tool, so a hook may keep per-invocation state in itself between Before
// and After. Errors and panics go to Options.Warn and never fail the tool.
type Hook interface {
	Before(ev Event) error
	After(ev Event, res Result) error
}

// Result is how a tool invocation ended.
type Result struct {
	Start, End time.Time
	ExitCode   int
	Dispatch   string       // local, remote, or fallback:<reason>
	Err        error        // set when the tool could not be started or waited for
	Usage      rusage.Usage // CPU time and peak memory of the tool
}

// Options configures Run.
type Options struct {
	// Trace enables tool observation. DispatchPackages selects remote compiles.
	Trace            bool
	DispatchPackages string
	Hooks            []Hook

	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Env            []string // tool environment; nil means os.Environ()

	// Warn receives hook errors and panics; nil drops them. It must not be
	// the tool's stderr: go caches a compile's or link's output and replays
	// it on every cache hit, so a warning there would be replayed forever.
	Warn io.Writer
}

// Run runs the tool args[0] with args[1:], the given stdio and environment,
// and returns its exit code. With opts.Trace it parses the invocation and
// calls each hook's Before and After around the tool. Run itself never
// writes to stdout: the tool's -V=full output is part of every action ID.
func Run(args []string, opts Options) int {
	if len(args) == 0 {
		fmt.Fprintln(opts.Stderr, "gobuildd toolexec: missing tool")
		return 2
	}
	env := opts.Env
	if env == nil {
		env = os.Environ()
	}
	if !opts.Trace && opts.DispatchPackages == "" {
		_, err := runTool(args, env, opts)
		return exitCode(err, opts.Stderr)
	}
	ev := toolexec.Parse(args, envx.Get(env, "TOOLEXEC_IMPORTPATH"))
	for _, h := range opts.Hooks {
		callHook(opts.Warn, "before", func() error { return h.Before(copyEvent(ev)) })
	}
	res := Result{Start: time.Now()}
	code, decision := tryDispatch(ev, env, opts)
	if opts.DispatchPackages != "" && !ev.VersionProbe {
		dispatchstats.Append(decision)
	}
	res.Dispatch = decision
	if reason, ok := strings.CutPrefix(decision, "fallback:"); ok {
		class, _, _ := strings.Cut(reason, ":")
		res.Dispatch = "fallback:" + class
	}
	if decision == "remote" {
		res.ExitCode = code
	} else {
		usage, err := runTool(args, env, opts)
		res.Usage = usage
		res.ExitCode = exitCode(err, opts.Stderr)
		var exitErr *exec.ExitError
		if err != nil && !errors.As(err, &exitErr) {
			res.Err = err
		}
	}
	res.End = time.Now()
	for _, h := range opts.Hooks {
		callHook(opts.Warn, "after", func() error { return h.After(copyEvent(ev), res) })
	}
	return res.ExitCode
}

func tryDispatch(ev Event, env []string, opts Options) (int, string) {
	if opts.DispatchPackages == "" || ev.Tool != "compile" || ev.VersionProbe || ev.ImportPath == "" {
		return 0, "local"
	}
	set, err := rules.Parse(opts.DispatchPackages)
	if err != nil {
		return 0, "fallback:invalid_config"
	}
	i := set.FirstMatch(toolexec.MatchImportPath(ev.ImportPath))
	if i < 0 || set[i].Negative {
		return 0, "local"
	}
	ctx, stop := procx.ParentContext(context.Background())
	defer stop()
	code, err := dispatch.Try(ctx, ev, env, opts.Stdout, opts.Stderr)
	if ctx.Err() != nil {
		return 1, "remote"
	}
	if err != nil {
		return 0, "fallback:" + dispatch.Reason(err)
	}
	return code, "remote"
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

// copyEvent gives each hook its own slices, so no hook can change what the
// next one sees.
func copyEvent(ev Event) Event {
	ev.Args = append([]string(nil), ev.Args...)
	ev.Outputs = append([]string(nil), ev.Outputs...)
	return ev
}
