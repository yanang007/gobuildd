package toolexec_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// seenInvocation is what the "run" helper's handler saw, printed as JSON.
type seenInvocation struct {
	Tool, ImportPath string
	Args             []string
	EnvHasMarker     bool
}

// runHelperThroughRun is the "run" helper mode: it calls toolexec.Run with a
// handler that prints what it saw to stdout and fails with exit code 5 and
// an error.
func runHelperThroughRun() int {
	return toolexec.Run(context.Background(), os.Args[1:], func(ctx context.Context, inv *toolexec.Invocation) toolexec.Result {
		ev := inv.Event()
		seen := seenInvocation{Tool: ev.Tool, ImportPath: ev.ImportPath, Args: ev.Args}
		for _, kv := range inv.Env() {
			if kv == "TOOLEXEC_TEST_MARKER=1" {
				seen.EnvHasMarker = true
			}
		}
		json.NewEncoder(inv.Stdout()).Encode(seen)
		return toolexec.Result{ExitCode: 5, Err: errors.New("boom")}
	})
}

func TestRunParsesArgsAndReportsError(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "/go/pkg/tool/compile", "-o", "x.a", "a.go")
	cmd.Env = append(os.Environ(), helperEnv+"=run", "TOOLEXEC_IMPORTPATH=example.com/p", "TOOLEXEC_TEST_MARKER=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() != 5 {
		t.Fatalf("Run: %v, want exit code 5; stderr:\n%s", err, stderr.String())
	}
	var seen seenInvocation
	if err := json.Unmarshal(stdout.Bytes(), &seen); err != nil {
		t.Fatalf("handler printed %q: %v", stdout.String(), err)
	}
	want := seenInvocation{Tool: "compile", ImportPath: "example.com/p", Args: []string{"-o", "x.a", "a.go"}, EnvHasMarker: true}
	if fmt.Sprint(seen) != fmt.Sprint(want) {
		t.Errorf("handler saw %+v, want %+v", seen, want)
	}
	if got, want := stderr.String(), "gobuildd toolexec: boom\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}

func TestRunWithoutToolFails(t *testing.T) {
	called := false
	code := toolexec.Run(context.Background(), nil, func(context.Context, *toolexec.Invocation) toolexec.Result {
		called = true
		return toolexec.Result{}
	})
	if code != 2 || called {
		t.Errorf("Run(no args) = %d, handler called %v; want 2, not called", code, called)
	}
}
