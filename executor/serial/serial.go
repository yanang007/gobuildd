// Package serial limits concurrent local compiles within a single Go command.
package serial

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/gofrs/flock"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// PackagesEnv enables grouping when it contains package rules.
const PackagesEnv = "GOBUILDD_SERIAL_PACKAGES"

// Config selects local compiles to serialize. Its zero value selects none.
type Config struct {
	// Packages uses the index of the first matching positive rule as the
	// group. A negative first match excludes the package.
	Packages envx.Rules[struct{}] `env:"GOBUILDD_SERIAL_PACKAGES"`
	// Group, when set, overrides Packages. It receives a normalized import
	// path and returns the group or false to skip the package.
	Group func(string) (int, bool) `env:"-"`
	// Timeout bounds the time without a successful lock acquisition in the group.
	// The default is ten minutes.
	Timeout envx.Duration `env:"GOBUILDD_SERIAL_TIMEOUT"`
	// Warn receives errors outside the tool's stdio. It may be nil.
	Warn func(error) `env:"-"`
}

// Interceptor serializes each selected group independently. Place it inside
// remote dispatch so only local compiles and fallbacks wait.
func Interceptor(cfg Config) toolexec.Interceptor {
	if cfg.Group == nil {
		cfg.Group = cfg.Packages.SelectIndex
	}
	timeout := time.Duration(cfg.Timeout)
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	return func(ctx context.Context, inv *toolexec.Invocation, next toolexec.Handler) toolexec.Result {
		ev := inv.Event()
		if ev.Tool != "compile" || ev.VersionProbe || ev.ImportPath == "" {
			return next(ctx, inv)
		}
		pkg := toolexec.MatchImportPath(ev.ImportPath)
		group, ok := cfg.Group(pkg)
		if !ok {
			return next(ctx, inv)
		}
		if ev.WorkDir == "" {
			if cfg.Warn != nil {
				cfg.Warn(fmt.Errorf("%s: cannot identify Go work directory from compile outputs", pkg))
			}
			return next(ctx, inv)
		}
		start := time.Now()
		lock, err := acquire(ctx, ev.WorkDir, group, timeout)
		trace.SpanFromContext(ctx).SetAttributes(attribute.Int64("gobuildd.serial.wait_ms", time.Since(start).Milliseconds()))
		if err != nil {
			if cfg.Warn != nil {
				cfg.Warn(fmt.Errorf("%s (group %d): %w", pkg, group, err))
			}
		} else {
			defer func() {
				if err := lock.Unlock(); err != nil && cfg.Warn != nil {
					cfg.Warn(fmt.Errorf("%s: unlock: %w", pkg, err))
				}
			}()
		}
		return next(ctx, inv)
	}
}

func acquire(ctx context.Context, work string, group int, timeout time.Duration) (*flock.Flock, error) {
	path := filepath.Join(work, fmt.Sprintf("gobuildd-serial-%d.lock", group))
	// Keep a separate handle for progress. TryLock closes its own handle
	// on contention. Never replace the file while other compiles use it.
	progress, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	defer progress.Close()
	lock := flock.New(path)
	if err := waitForLock(ctx, lock, progress, timeout); err != nil {
		return nil, err
	}
	// Only the holder advances the generation. Windows locks byte
	// zero, so write the first marker at offset one even if empty.
	info, err := progress.Stat()
	if err == nil {
		_, err = progress.WriteAt([]byte{1}, max(1, info.Size()))
	}
	if err != nil {
		lock.Unlock()
		return nil, err
	}
	return lock, nil
}

func waitForLock(ctx context.Context, lock *flock.Flock, progress *os.File, timeout time.Duration) error {
	if ok, err := lock.TryLock(); ok || err != nil {
		return err
	}
	last, err := progress.Stat()
	if err != nil {
		return err
	}
	deadline := time.Now().Add(timeout)
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(100*time.Millisecond, time.Until(deadline))):
		}
		// Check for a handoff before retrying. A release alone cannot
		// extend the deadline or let a timed-out waiter advance the group.
		current, err := progress.Stat()
		if err != nil {
			return err
		}
		if current.Size() != last.Size() {
			last = current
			deadline = time.Now().Add(timeout)
		} else if !time.Now().Before(deadline) {
			return fmt.Errorf("timeout after %s without progress", timeout)
		}
		if ok, err := lock.TryLock(); ok || err != nil {
			return err
		}
	}
}
