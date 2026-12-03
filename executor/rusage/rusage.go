// Package rusage measures the CPU time and peak memory of a child process,
// and provides a protocol/toolexec interceptor that records them on the
// span in ctx through the OpenTelemetry API only.
//
// The interceptor follows the contract of protocol/toolexec: it observes
// the tool only through a ProcessHook registered on the Invocation, never
// writes to or wraps the tool's stdout or stderr, and reads no Event field.
package rusage

import (
	"context"
	"os"
	"os/exec"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Span attribute keys: CPU time in seconds (doubles) and peak memory in
// bytes (an int).
const (
	CPUUserAttr    = "gobuildd.cpu.user"
	CPUSystemAttr  = "gobuildd.cpu.system"
	MemoryPeakAttr = "gobuildd.memory.peak"
)

// Usage is the resource usage of a process that has ended.
type Usage struct {
	User, System time.Duration // CPU time in user and kernel mode
	PeakMemory   int64         // peak resident set size in bytes; 0 if unknown
}

// Watcher collects a started process's usage. Call Watch after the process
// starts and before it is waited for, then Usage with its ProcessState.
type Watcher struct{ w watcher }

// Watch begins watching p. On Windows it opens a handle to p, so the peak
// working set can still be read after Wait has released os.Process's own.
func Watch(p *os.Process) *Watcher { return &Watcher{watch(p)} }

// Usage returns the usage of the process, which ps says has ended, and
// releases the watcher. A nil ps gives the zero Usage.
func (w *Watcher) Usage(ps *os.ProcessState) Usage {
	defer w.w.close()
	if ps == nil {
		return Usage{}
	}
	return Usage{User: ps.UserTime(), System: ps.SystemTime(), PeakMemory: w.w.peak(ps)}
}

// Attributes are the span attributes of u: CPU user and system seconds, and
// peak memory when it is known.
func Attributes(u Usage) []attribute.KeyValue {
	attrs := []attribute.KeyValue{
		attribute.Float64(CPUUserAttr, u.User.Seconds()),
		attribute.Float64(CPUSystemAttr, u.System.Seconds()),
	}
	if u.PeakMemory > 0 {
		attrs = append(attrs, attribute.Int64(MemoryPeakAttr, u.PeakMemory))
	}
	return attrs
}

// Interceptor returns an interceptor that, when the span in ctx is
// recording, registers a ProcessHook that adds the tool process's
// Attributes to that span after the process is waited for. A tool that did
// not start, or that an earlier interceptor ran elsewhere, gets none.
func Interceptor() toolexec.Interceptor {
	return func(ctx context.Context, inv *toolexec.Invocation, next toolexec.Handler) toolexec.Result {
		if span := trace.SpanFromContext(ctx); span.IsRecording() {
			inv.AddProcessHook(&hook{span: span})
		}
		return next(ctx, inv)
	}
}

// hook watches the one process Exec starts for an invocation.
type hook struct {
	span trace.Span
	w    *Watcher
}

func (*hook) BeforeStart(*exec.Cmd) error { return nil }

func (h *hook) AfterStart(p *os.Process) { h.w = Watch(p) }

func (h *hook) AfterWait(ps *os.ProcessState, _ error) {
	if h.w == nil {
		return
	}
	h.span.SetAttributes(Attributes(h.w.Usage(ps))...)
	h.w = nil
}
