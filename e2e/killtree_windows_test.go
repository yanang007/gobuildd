package e2e_test

import (
	"os/exec"
	"strconv"
)

func startTree(cmd *exec.Cmd) error { return cmd.Start() }

// killTree kills cmd and every process it started. taskkill exits non-zero
// when some process of the tree (such as a console host) cannot be ended,
// though the rest are, so its status is ignored; the caller checks the
// effect.
func killTree(cmd *exec.Cmd) error {
	exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
	cmd.Process.Kill()
	return nil
}
