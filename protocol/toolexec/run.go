package toolexec

import (
	"context"
	"fmt"
	"os"
)

// exitUsage is Run's exit code when it is given no tool.
const exitUsage = 2

// Run is the main of a -toolexec program. It parses args (the tool path
// first, then its arguments) and TOOLEXEC_IMPORTPATH once into an Event,
// runs h on an Invocation with the process's environment and stdio, prints
// Result.Err to stderr as "gobuildd toolexec: <err>" when it is set, and
// returns Result.ExitCode:
//
//	os.Exit(toolexec.Run(ctx, os.Args[1:], toolexec.Exec))
//
// Run itself never writes to stdout: a tool's -V=full output is part of
// every action ID.
func Run(ctx context.Context, args []string, h Handler) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "gobuildd toolexec: missing tool")
		return exitUsage
	}
	// Raw read on purpose: TOOLEXEC_IMPORTPATH is go's per-tool protocol
	// variable, and this package imports only the standard library.
	ev := Parse(args, os.Getenv("TOOLEXEC_IMPORTPATH"))
	inv := NewInvocation(ev, os.Environ(), "", os.Stdin, os.Stdout, os.Stderr)
	res := h(ctx, inv)
	if res.Err != nil {
		fmt.Fprintln(os.Stderr, "gobuildd toolexec:", res.Err)
	}
	return res.ExitCode
}
