//go:build !linux && !darwin && !windows

package native

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
)

func runCompiler(context.Context, *exec.Cmd, string) error {
	return fmt.Errorf("compiler write confinement unavailable on %s", runtime.GOOS)
}
