package toolexec_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// helperEnv, when set, makes the test binary a fake tool: see runHelper.
const helperEnv = "TOOLEXEC_TEST_HELPER"

// helperInvocation is an invocation of the test binary as a fake tool that
// does what mode says (see runHelper), with stdout and stderr captured.
func helperInvocation(t *testing.T, mode string) (*toolexec.Invocation, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	ev := toolexec.Parse([]string{exe}, "")
	env := append(os.Environ(), helperEnv+"="+mode)
	return toolexec.NewInvocation(ev, env, "", nil, &stdout, &stderr), &stdout, &stderr
}

// toolInvocation is an invocation of the program at path with the test's
// environment and discarded output.
func toolInvocation(path string) *toolexec.Invocation {
	return toolexec.NewInvocation(toolexec.Parse([]string{path}, ""), os.Environ(), "", nil, io.Discard, io.Discard)
}

// runHelper is the fake tool's main. Modes:
//
//	exit3  prints "out" to stdout and exits with code 3
//	kill   kills itself (by SIGKILL on Unix)
//	sleep  sleeps for a minute, then exits with code 0
//	args0  records its argv (see runArgsHelper) and exits with code 0
//	args7  records its argv (see runArgsHelper) and exits with code 7
//	run    calls toolexec.Run with os.Args[1:] (see runHelperThroughRun)
func runHelper(mode string) int {
	switch mode {
	case "exit3":
		fmt.Println("out")
		return 3
	case "kill":
		p, err := os.FindProcess(os.Getpid())
		if err == nil {
			err = p.Kill()
		}
		fmt.Fprintln(os.Stderr, "kill:", err)
		time.Sleep(time.Minute)
		return 2
	case "sleep":
		time.Sleep(time.Minute)
		return 0
	case "args0":
		return runArgsHelper(0)
	case "args7":
		return runArgsHelper(7)
	case "run":
		return runHelperThroughRun()
	}
	fmt.Fprintf(os.Stderr, "unknown helper mode %q\n", mode)
	return 2
}

func TestExecStopsToolWhenContextIsDone(t *testing.T) {
	inv, _, _ := helperInvocation(t, "sleep")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	res := toolexec.Exec(ctx, inv)
	if elapsed := time.Since(start); elapsed > 20*time.Second {
		t.Errorf("Exec returned after %v, want soon after the context is done", elapsed)
	}
	if res.ExitCode == 0 || !errors.Is(res.Err, context.DeadlineExceeded) {
		t.Errorf("Exec = %+v, want a non-zero exit code and an error wrapping %v", res, context.DeadlineExceeded)
	}
}

func TestExecMapsBadExecutableTo126(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "not-a-program.exe")
	if err := os.WriteFile(tool, []byte("not a program\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	res := toolexec.Exec(context.Background(), toolInvocation(tool))
	if res.ExitCode != 126 || res.Err == nil {
		t.Errorf("Exec = %+v, want exit code 126 with an error", res)
	}
}

func TestExecReturnsChildExitCode(t *testing.T) {
	inv, stdout, _ := helperInvocation(t, "exit3")
	res := toolexec.Exec(context.Background(), inv)
	if res.ExitCode != 3 || res.Signal != nil || res.Err != nil {
		t.Errorf("Exec = %+v, want exit code 3, no signal, no error", res)
	}
	if got := stdout.String(); got != "out\n" {
		t.Errorf("stdout = %q, want %q", got, "out\n")
	}
}
