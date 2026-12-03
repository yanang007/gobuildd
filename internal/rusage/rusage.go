// Package rusage runs a child process and measures its CPU time and peak
// memory with executor/rusage.
package rusage

import (
	"os/exec"

	exrusage "github.com/yanang007/gobuildd/executor/rusage"
)

// Usage is the resource usage of a process that has ended.
type Usage = exrusage.Usage

// Run starts cmd, calls started (if not nil) once it runs, waits for it and
// returns its usage with cmd.Wait's error, or Start's when it did not
// start. The usage is the zero Usage when cmd did not start.
func Run(cmd *exec.Cmd, started func()) (Usage, error) {
	if err := cmd.Start(); err != nil {
		return Usage{}, err
	}
	w := exrusage.Watch(cmd.Process)
	if started != nil {
		started()
	}
	err := cmd.Wait()
	return w.Usage(cmd.ProcessState), err
}
