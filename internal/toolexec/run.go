// Package toolexec implements `gobuildd toolexec`, a transparent -toolexec
// wrapper (ADR 0011). It runs each tool through a chain of interceptors
// around the pass-through Exec, which runs the tool unchanged. It parses the
// invocation into a protocol/toolexec Event once, and only when there is an
// interceptor to read it (ADR 0006).
package toolexec

import (
	"context"
	"fmt"
	"io"
	"os"

	"github.com/yanang007/gobuildd/internal/envx"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Event is one tool invocation by go, parsed from the wrapper's arguments
// by protocol/toolexec.
type Event = toolexec.Event

// Options configures Run.
type Options struct {
	Stdin          io.Reader
	Stdout, Stderr io.Writer
	Env            []string // tool environment; nil means os.Environ()

	// Interceptors run around Exec, the first outermost. They follow the
	// protocol/toolexec interceptor contract: they never write to the
	// tool's stdout or stderr, which go caches and replays on every cache
	// hit.
	Interceptors []toolexec.Interceptor
}

// parse parses a tool invocation; tests replace it to count parses.
var parse = toolexec.Parse

// Run runs the tool args[0] with args[1:] through opts.Interceptors and
// Exec, with the given stdio and environment, and returns the wrapper's
// exit code: the tool's own code, or 1 with a message on stderr when the
// tool could not be started or waited for, or was killed by a signal.
// Without interceptors it does not parse args, since nothing would read
// the Event, so the wrapper costs one extra process start (ADR 0006). Run
// itself never writes to stdout: the tool's -V=full output is part of every
// action ID.
func Run(ctx context.Context, args []string, opts Options) int {
	if len(args) == 0 {
		fmt.Fprintln(opts.Stderr, "gobuildd toolexec: missing tool")
		return 2
	}
	env := opts.Env
	if env == nil {
		env = os.Environ()
	}
	ev := toolexec.Event{Path: args[0], Args: args[1:]}
	if len(opts.Interceptors) > 0 {
		// Raw read on purpose: TOOLEXEC_IMPORTPATH is set by go for each
		// tool, part of the toolexec protocol rather than gobuildd config,
		// and protocol/toolexec reads it the same way.
		ev = parse(args, envx.Get(env, "TOOLEXEC_IMPORTPATH"))
	}
	inv := toolexec.NewInvocation(ev, env, "", opts.Stdin, opts.Stdout, opts.Stderr)
	res := toolexec.Chain(toolexec.Exec, opts.Interceptors...)(ctx, inv)
	// On the pass-through path only a signal diagnostic needs the tool
	// name and package. Leave successful invocations unparsed.
	if res.Signal != nil && len(opts.Interceptors) == 0 {
		ev = parse(args[:1], envx.Get(env, "TOOLEXEC_IMPORTPATH"))
	}
	return exitCode(ev.Classify(res), opts.Stderr)
}

// exitCode maps how the tool ended to the wrapper's exit code, as before
// the interceptor chain: the tool's own code, or 1 when it did not exit by
// itself, with the message of toolexec.Classify on stderr, the same text as
// the tool span's status.
func exitCode(o toolexec.Outcome, stderr io.Writer) int {
	if o.Exited {
		return o.ExitCode
	}
	fmt.Fprintln(stderr, "gobuildd toolexec:", o.Err)
	return 1
}
