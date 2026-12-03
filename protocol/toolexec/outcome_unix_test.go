//go:build unix

package toolexec_test

import (
	"errors"
	"os/exec"
	"syscall"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// killedBySignal is the Result of a process that SIGKILL killed, with the
// *exec.ExitError of that kill as Err.
func killedBySignal(t *testing.T) toolexec.Result {
	err := exec.Command("sh", "-c", "kill -9 $$").Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("sh: %v, want an ExitError", err)
	}
	return toolexec.Result{ExitCode: 128 + 9, Signal: syscall.SIGKILL, Err: err}
}
