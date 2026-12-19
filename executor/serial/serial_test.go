package serial_test

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/executor/serial"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

func workDir(t *testing.T) string {
	t.Helper()
	work, err := os.MkdirTemp(t.TempDir(), "go-build")
	if err != nil {
		t.Fatal(err)
	}
	return work
}

func compile(work string, group int, warn func(error), run func()) {
	inv := toolexec.NewInvocation(toolexec.Parse([]string{"compile", "-o", filepath.Join(work, "b001", "_pkg_.a")}, "example/p"), nil, "", nil, nil, nil)
	ic := serial.Interceptor(serial.Config{
		Group:   func(string) (int, bool) { return group, true },
		Timeout: envx.Duration(time.Second),
		Warn:    warn,
	})
	ic(context.Background(), inv, func(context.Context, *toolexec.Invocation) toolexec.Result {
		run()
		return toolexec.Result{}
	})
}

func TestGroupOverridesPackageRules(t *testing.T) {
	work := workDir(t)
	stop := holder(t, work)
	defer stop(false)
	args := []string{"compile", "-o", filepath.Join(work, "b002", "_pkg_.a")}
	inv := toolexec.NewInvocation(toolexec.Parse(args, "example/p [example/p.test]"), nil, "", nil, nil, nil)
	var cfg serial.Config
	if err := envx.ParseEnviron(&cfg, []string{
		"GOBUILDD_SERIAL_PACKAGES=^example/p$,^example/",
		"GOBUILDD_SERIAL_TIMEOUT=1s",
	}); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		var warning error
		cfg.Warn = func(err error) { warning = err }
		run := func(want time.Duration) {
			t.Helper()
			warning = nil
			start := time.Now()
			res := serial.Interceptor(cfg)(t.Context(), inv, func(context.Context, *toolexec.Invocation) toolexec.Result {
				return toolexec.Result{ExitCode: 7}
			})
			if elapsed := time.Since(start); res.ExitCode != 7 || elapsed != want || (warning != nil) != (want > 0) {
				t.Errorf("exit %d after %v with warning %v, want exit 7 after %v", res.ExitCode, elapsed, warning, want)
			}
		}
		run(time.Second) // The first positive rule selects the occupied group.
		cfg.Group = func(pkg string) (int, bool) {
			if pkg != "example/p" {
				t.Errorf("Group received %q", pkg)
			}
			return 1, true
		}
		run(0)
		cfg.Group = func(string) (int, bool) { return 0, false }
		run(0) // A custom exclusion must not fall through to Packages.
	})
}

// TestHolder runs in a subprocess. Its compile lasts until stdin closes.
func TestHolder(t *testing.T) {
	work := os.Getenv("SERIAL_TEST_WORK")
	if work == "" {
		return
	}
	compile(work, 0, func(err error) { t.Fatal(err) }, func() {
		fmt.Println("running")
		io.Copy(io.Discard, os.Stdin)
	})
}

func holder(t *testing.T, work string) func(bool) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHolder$")
	cmd.Env = append(os.Environ(), "SERIAL_TEST_WORK="+work)
	cmd.Stderr = os.Stderr
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	})
	s := bufio.NewScanner(out)
	if !s.Scan() || s.Text() != "running" {
		t.Fatalf("holder: %s (%v)", s.Text(), s.Err())
	}
	return func(kill bool) {
		if kill {
			if err := cmd.Process.Kill(); err != nil {
				t.Fatal(err)
			}
		}
		in.Close()
		if err := cmd.Wait(); err != nil && !kill {
			t.Fatal(err)
		}
	}
}

func TestStalledHolder(t *testing.T) {
	work := workDir(t)
	stop := holder(t, work)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		// The first waiter's timeout must not refresh the second waiter's.
		done := make(chan time.Duration, 2)
		wait := func() {
			var warning error
			compile(work, 0, func(err error) { warning = err }, func() {
				if warning == nil || !strings.Contains(warning.Error(), "timeout") {
					t.Errorf("want timeout warning, got %v", warning)
				}
				done <- time.Since(start)
			})
		}
		go wait()
		time.Sleep(500 * time.Millisecond)
		go wait()
		if first, second := <-done, <-done; first != time.Second || second != 1500*time.Millisecond {
			t.Errorf("waiters ran at %v and %v, want 1s and 1.5s", first, second)
		}
	})
	stop(true)
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		compile(work, 0, func(err error) { t.Fatal(err) }, func() {})
		if time.Since(start) >= time.Second {
			t.Error("lock not released after process death")
		}
	})
}

func TestReleaseJustBeforeDeadlineDoesNotAdvanceGeneration(t *testing.T) {
	work := workDir(t)
	stop := holder(t, work)
	synctest.Test(t, func(t *testing.T) {
		go func() {
			time.Sleep(950 * time.Millisecond)
			stop(false)
		}()
		var warning error
		compile(work, 0, func(err error) { warning = err }, func() {
			if warning == nil || !strings.Contains(warning.Error(), "timeout") {
				t.Errorf("want timeout warning, got %v", warning)
			}
			// The timeout must leave the group free for a new compile.
			compile(work, 0, func(err error) { t.Error(err) }, func() {})
		})
	})
}

func TestHandoffRestartsInactivityTimeout(t *testing.T) {
	work := workDir(t)
	other := workDir(t)
	stop := holder(t, work)
	// Use real OS locks but advance only the waiter's clock. Both holders
	// change between polls so this test never depends on FIFO scheduling.
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		unexpected := func(err error) { t.Error(err) }
		compile(other, 0, unexpected, func() {})
		compile(work, 1, unexpected, func() {})
		if time.Since(start) != 0 {
			t.Fatal("unrelated group or build had to wait")
		}
		done := make(chan time.Duration, 1)
		go compile(work, 0, unexpected, func() { done <- time.Since(start) })
		time.Sleep(550 * time.Millisecond)
		stop(false)
		stop = holder(t, work)
		time.Sleep(700 * time.Millisecond)
		stop(false)
		if elapsed := <-done; elapsed != 1300*time.Millisecond {
			t.Errorf("compiled after %v, want first poll after the second holder exited", elapsed)
		}
	})
}
