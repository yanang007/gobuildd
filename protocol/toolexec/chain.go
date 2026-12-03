package toolexec

import (
	"context"
	"io"
	"os"
	"os/exec"
)

// Invocation is one tool run as it passes through a Chain.
type Invocation struct {
	event  Event
	env    []string
	dir    string
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	hooks  []ProcessHook
}

// ProcessHook observes the tool process that Exec starts. Exec calls
// BeforeStart before starting it (an error aborts the run), AfterStart only
// when it started, and AfterWait after a started process was waited for.
type ProcessHook interface {
	BeforeStart(cmd *exec.Cmd) error
	AfterStart(p *os.Process)
	AfterWait(ps *os.ProcessState, err error)
}

// AddProcessHook registers h to be called by Exec, after the hooks added
// before it.
func (inv *Invocation) AddProcessHook(h ProcessHook) {
	inv.hooks = append(inv.hooks, h)
}

// NewInvocation returns an invocation of the tool ev describes, run in dir
// ("" means the current directory) with env and the given stdio.
func NewInvocation(ev Event, env []string, dir string, stdin io.Reader, stdout, stderr io.Writer) *Invocation {
	return &Invocation{event: ev, env: env, dir: dir, stdin: stdin, stdout: stdout, stderr: stderr}
}

// Event returns the parsed invocation. Its slices are copies, so changing
// them does not change what Exec runs or what other interceptors see.
func (inv *Invocation) Event() Event {
	ev := inv.event
	ev.Args = append([]string(nil), ev.Args...)
	ev.Outputs = append([]string(nil), ev.Outputs...)
	return ev
}

// Env returns a copy of the tool's environment.
func (inv *Invocation) Env() []string { return append([]string(nil), inv.env...) }

// Dir returns the tool's working directory; "" means the current one.
func (inv *Invocation) Dir() string { return inv.dir }

// Stdin returns the tool's standard input.
func (inv *Invocation) Stdin() io.Reader { return inv.stdin }

// Stdout returns the tool's standard output.
func (inv *Invocation) Stdout() io.Writer { return inv.stdout }

// Stderr returns the tool's standard error.
func (inv *Invocation) Stderr() io.Writer { return inv.stderr }

// Result is how a tool invocation ended.
type Result struct {
	ExitCode int
	Signal   os.Signal
	Err      error
}

// Handler runs an invocation and reports how it ended.
type Handler func(ctx context.Context, inv *Invocation) Result

// Interceptor wraps a Handler. It runs code around next, or returns its own
// Result without calling next.
type Interceptor func(ctx context.Context, inv *Invocation, next Handler) Result

// Chain returns a Handler that runs interceptors around terminal, the first
// interceptor outermost.
func Chain(terminal Handler, interceptors ...Interceptor) Handler {
	h := terminal
	for i := len(interceptors) - 1; i >= 0; i-- {
		ic, next := interceptors[i], h
		h = func(ctx context.Context, inv *Invocation) Result {
			return ic(ctx, inv, next)
		}
	}
	return h
}
