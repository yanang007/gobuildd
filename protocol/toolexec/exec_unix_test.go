//go:build unix

package toolexec_test

import (
	"context"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

func TestExecMapsSignalTo128PlusN(t *testing.T) {
	inv, _, _ := helperInvocation(t, "kill")
	res := toolexec.Exec(context.Background(), inv)
	if res.ExitCode != 128+9 || res.Signal != syscall.SIGKILL {
		t.Errorf("Exec = %+v, want exit code 137 and signal SIGKILL", res)
	}
}

func TestExecMapsPermissionDeniedTo126(t *testing.T) {
	tool := filepath.Join(t.TempDir(), "no-exec-bit")
	if err := os.WriteFile(tool, []byte("#!/bin/sh\nexit 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := toolexec.Exec(context.Background(), toolInvocation(tool))
	if res.ExitCode != 126 || res.Err == nil {
		t.Errorf("Exec = %+v, want exit code 126 with an error", res)
	}
}
