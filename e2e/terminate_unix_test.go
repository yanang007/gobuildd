//go:build !windows

package e2e_test

import "os"

func terminateCompiler(pid int) error {
	proc, err := os.FindProcess(pid)
	if err != nil {
		return err
	}
	defer proc.Release()
	return proc.Kill()
}
