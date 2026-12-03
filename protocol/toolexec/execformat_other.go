//go:build !unix && !windows

package toolexec

// badExecFormat always reports false: this platform has no distinct error
// for a file that is not a program.
func badExecFormat(error) bool { return false }
