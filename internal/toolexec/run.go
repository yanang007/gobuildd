// Package toolexec observes Go tool invocations without changing their
// arguments, streams or exit code (ADR 0006).
package toolexec

import (
	"context"
	"fmt"
	"io"
	"time"

	"github.com/yanang007/gobuildd/executor/tool"
	"github.com/yanang007/gobuildd/internal/envx"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Event is one tool invocation parsed from the wrapper's arguments.
type Event = toolexec.Event

// Hook observes copies of the event and result. A wrapper process runs a
// single invocation, so a hook may keep state between Before and After.
type Hook interface {
	Before(ev Event) error
	After(ev Event, res Result) error
}

// Result includes the time spent in dispatch and any native fallback.
type Result struct {
	tool.Result
	Start, End time.Time
}

// Observe calls each hook around the rest of the chain. Hook errors and
// panics go only to warn (nil drops them), never to the tool's output.
func Observe(hooks []Hook, warn io.Writer) tool.Interceptor {
	return func(ctx context.Context, inv tool.Invocation, next tool.Next) tool.Result {
		ev := toolexec.Parse(inv.Args, envx.Get(inv.Env, "TOOLEXEC_IMPORTPATH"))
		for _, h := range hooks {
			callHook(warn, "before", func() error { return h.Before(copyEvent(ev)) })
		}
		start := time.Now()
		result := next(ctx, inv)
		observed := Result{Result: result, Start: start, End: time.Now()}
		for _, h := range hooks {
			callHook(warn, "after", func() error { return h.After(copyEvent(ev), observed) })
		}
		return result
	}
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
