package procx

import (
	"context"
	"time"
)

// ParentContext is canceled when the Go command supervising this toolexec
// process exits. Killing go need not terminate its tool wrappers.
func ParentContext(ctx context.Context) (context.Context, context.CancelFunc) {
	ctx, stop := context.WithCancel(ctx)
	exited, closeWatch := watchParent()
	go func() {
		defer closeWatch()
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			if exited() {
				stop()
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
		}
	}()
	return ctx, stop
}
