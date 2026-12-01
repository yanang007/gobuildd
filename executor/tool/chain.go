// Package tool composes execution of one local Go tool invocation. Dispatch
// can translate it to a remote executor.Action when the tool is eligible.
package tool

import (
	"context"
	"io"

	"github.com/yanang007/gobuildd/internal/rusage"
)

// Invocation carries the arguments (tool path first), environment and
// streams that go supplied. Interceptors must preserve the tool's output.
type Invocation struct {
	Args, Env      []string
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

// Usage is the CPU time and peak resident memory of the tool process.
type Usage = rusage.Usage

// Result is the final outcome of running the tool.
type Result struct {
	ExitCode int
	Err      error  // starting or waiting for the tool failed
	Usage    Usage  // native tool CPU time and peak memory
	Dispatch string // remote, local or fallback:<reason>; empty when off
}

// Next runs an invocation and returns its final result.
type Next func(context.Context, Invocation) Result

// Interceptor wraps the next execution step. It can handle the invocation
// itself or pass it to next with the current context.
type Interceptor func(context.Context, Invocation, Next) Result

// Chain wraps terminal in interceptors, outermost first. An empty chain
// returns terminal directly.
func Chain(terminal Next, interceptors ...Interceptor) Next {
	run := terminal
	for i := len(interceptors) - 1; i >= 0; i-- {
		intercept, next := interceptors[i], run
		run = func(ctx context.Context, inv Invocation) Result {
			return intercept(ctx, inv, next)
		}
	}
	return run
}
