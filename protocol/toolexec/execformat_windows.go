//go:build windows

package toolexec

import (
	"errors"
	"syscall"
)

// Windows errors for a file that is not a program it can run, which the
// syscall package does not name.
const (
	errorBadExeFormat           syscall.Errno = 193 // ERROR_BAD_EXE_FORMAT
	errorExeMachineTypeMismatch syscall.Errno = 216 // ERROR_EXE_MACHINE_TYPE_MISMATCH
)

// badExecFormat reports whether err says the file is not a program the
// system can run.
func badExecFormat(err error) bool {
	var errno syscall.Errno
	if !errors.As(err, &errno) {
		return false
	}
	return errno == errorBadExeFormat || errno == errorExeMachineTypeMismatch
}
