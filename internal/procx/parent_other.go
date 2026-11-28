//go:build !linux && !windows && !darwin

package procx

import "errors"

// Parent is not supported on this platform.
func Parent() (Process, error) {
	return Process{}, errors.ErrUnsupported
}
