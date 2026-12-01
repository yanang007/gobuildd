package tool

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"

	"github.com/yanang007/gobuildd/internal/rusage"
)

// Native runs the tool as a child process with its original arguments,
// streams and environment. Nil Env inherits the process environment.
func Native(ctx context.Context, inv Invocation) Result {
	if inv.Stderr == nil {
		inv.Stderr = io.Discard
	}
	if len(inv.Args) == 0 {
		fmt.Fprintln(inv.Stderr, "gobuildd toolexec: missing tool")
		return Result{ExitCode: 2}
	}
	cmd := exec.CommandContext(ctx, inv.Args[0], inv.Args[1:]...)
	cmd.Env = inv.Env
	cmd.Stdin, cmd.Stdout, cmd.Stderr = inv.Stdin, inv.Stdout, inv.Stderr
	usage, err := rusage.Run(cmd, nil)
	res := Result{Usage: usage}
	if err == nil {
		return res
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		if code := exitErr.ExitCode(); code >= 0 {
			res.ExitCode = code
			return res
		}
	} else {
		res.Err = err
	}
	res.ExitCode = 1
	fmt.Fprintln(inv.Stderr, "gobuildd toolexec:", err)
	return res
}
