//go:build unix

package toolexec

import (
	"errors"
	"syscall"
)

// badExecFormat reports whether err says the file is not a program the
// system can run (ENOEXEC).
func badExecFormat(err error) bool { return errors.Is(err, syscall.ENOEXEC) }
