//go:build unix

package e2e_test

import (
	"os/exec"
	"syscall"
)

// startTree starts cmd in its own process group, so killTree reaches the
// toolexec processes go starts too.
func startTree(cmd *exec.Cmd) error {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	return cmd.Start()
}

func killTree(cmd *exec.Cmd) error {
	return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
}
