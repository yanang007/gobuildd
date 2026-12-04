// Package sigforward is a protocol/toolexec interceptor that forwards the
// signals this process receives to the tool process while it runs. A
// wrapper such as `gobuildd trace exec` installs it so that Ctrl+C or a
// terminate signal stops the tool, while the wrapper itself survives to
// finish its own work (closing and exporting its span) and exit with the
// tool's Result.
//
// Only a program that runs a command on behalf of a user installs it.
// `gobuildd toolexec` does not: go already delivers Ctrl+C to the whole
// process group, and a -toolexec wrapper that survived it would only delay
// go.
//
// The interceptor follows the contract of protocol/toolexec: it observes
// the tool only through a ProcessHook registered on the Invocation, never
// writes to or wraps the tool's stdout or stderr, and reads no Event field.
package sigforward

import (
	"context"
	"os"
	"os/exec"
	"os/signal"
	"sync"
	"syscall"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// defaultSignals are the signals Interceptor forwards when given none.
var defaultSignals = []os.Signal{os.Interrupt, syscall.SIGTERM}

// Interceptor returns an interceptor that, for as long as next runs,
// catches sigs (os.Interrupt and syscall.SIGTERM when none are given)
// instead of letting them stop this process, and sends each one to the tool
// process. A signal caught before the tool starts is sent once it starts
// (at most one is kept); one caught when the tool did not start or after it
// was waited for is dropped.
//
// On Windows a console Ctrl+C already reaches the tool, and sending
// os.Interrupt to a process is unsupported; the send error is ignored.
func Interceptor(sigs ...os.Signal) toolexec.Interceptor {
	return interceptor(sigs, (*os.Process).Signal)
}

// interceptor is Interceptor with the function that sends a signal to the
// tool, which tests replace.
func interceptor(sigs []os.Signal, send func(*os.Process, os.Signal) error) toolexec.Interceptor {
	if len(sigs) == 0 {
		sigs = defaultSignals
	}
	return func(ctx context.Context, inv *toolexec.Invocation, next toolexec.Handler) toolexec.Result {
		h := newHook(send)
		// Catch before the tool starts, and stop on every path, including a
		// BeforeStart or Start failure after which Exec calls no more hooks.
		signal.Notify(h.sigs, sigs...)
		defer h.stop()
		inv.AddProcessHook(h)
		return next(ctx, inv)
	}
}

// hook forwards the signals caught on sigs to the one process Exec starts.
type hook struct {
	send func(*os.Process, os.Signal) error
	sigs chan os.Signal
	done chan struct{}
	wg   sync.WaitGroup
	once sync.Once
}

func newHook(send func(*os.Process, os.Signal) error) *hook {
	return &hook{send: send, sigs: make(chan os.Signal, 1), done: make(chan struct{})}
}

func (*hook) BeforeStart(*exec.Cmd) error { return nil }

// AfterStart forwards caught signals to p until the process is waited for.
func (h *hook) AfterStart(p *os.Process) {
	h.wg.Add(1)
	go func() {
		defer h.wg.Done()
		for {
			select {
			case s := <-h.sigs:
				_ = h.send(p, s) // e.g. os.ErrProcessDone, or unsupported on Windows
			case <-h.done:
				return
			}
		}
	}()
}

// AfterWait stops forwarding: the process is gone.
func (h *hook) AfterWait(*os.ProcessState, error) { h.halt() }

// stop stops catching signals and forwarding them.
func (h *hook) stop() {
	signal.Stop(h.sigs)
	h.halt()
}

// halt ends the forwarding goroutine, if any, and waits for it.
func (h *hook) halt() {
	h.once.Do(func() { close(h.done) })
	h.wg.Wait()
}
