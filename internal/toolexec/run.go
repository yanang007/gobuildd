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
	"strings"

	"github.com/yanang007/gobuildd/internal/conf"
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

// Run expands response files and runs the tool through opts.Interceptors
// and Exec. Even without interceptors the tool path may be inside a file.
// Run returns 2 for an invalid invocation, 1 if the tool could not start
// or was killed, and the tool's own exit code otherwise. Without
// interceptors it skips parsing the Event on the normal path (ADR 0006).
func Run(ctx context.Context, args []string, opts Options) int {
	env := opts.Env
	if env == nil {
		env = os.Environ()
	}
	args, err := expandArgs(args, env)
	if err != nil {
		fmt.Fprintln(opts.Stderr, "gobuildd", err)
		return 2
	}
	if len(args) == 0 || args[0] == "" {
		fmt.Fprintln(opts.Stderr, "gobuildd toolexec: missing tool")
		return 2
	}
	ev := toolexec.Event{Path: args[0], Args: args[1:]}
	if len(opts.Interceptors) > 0 {
		ev, err = parseEvent(args, env)
		if err != nil {
			fmt.Fprintln(opts.Stderr, "gobuildd toolexec:", err)
			return 2
		}
	}
	inv := toolexec.NewInvocation(ev, env, "", opts.Stdin, opts.Stdout, opts.Stderr)
	res := toolexec.Chain(toolexec.Exec, opts.Interceptors...)(ctx, inv)
	// On the pass-through path only a signal diagnostic needs the tool
	// name and package. Leave successful invocations unparsed.
	if res.Signal != nil && len(opts.Interceptors) == 0 {
		ev, err = parseEvent(args[:1], env)
		if err != nil {
			// Preserve the tool's signal even if the package is unavailable.
			ev = parse(args[:1], "")
		}
	}
	return exitCode(ev.Classify(res), opts.Stderr)
}

func parseEvent(args, env []string) (Event, error) {
	var cfg struct {
		ImportPath string `env:"TOOLEXEC_IMPORTPATH"`
	}
	if err := conf.ParseEnviron(&cfg, env); err != nil {
		return Event{}, err
	}
	return parse(args, cfg.ImportPath), nil
}

// Keep the common inline path free of Go version lookups and parsing.
func expandArgs(args, env []string) ([]string, error) {
	for _, arg := range args {
		if strings.HasPrefix(arg, "@") {
			var cfg struct {
				GoVersion toolexec.GoVersion `env:"GOVERSION,required,notEmpty"`
			}
			if err := conf.ParseEnviron(&cfg, env); err != nil {
				return nil, fmt.Errorf("toolexec: %w", err)
			}
			return toolexec.ExpandArgs(cfg.GoVersion.Format(), args)
		}
	}
	return args, nil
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
