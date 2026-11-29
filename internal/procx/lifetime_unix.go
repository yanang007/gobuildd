//go:build !windows

package procx

import "os"

func watchParent() (func() bool, func()) {
	pid := os.Getppid()
	return func() bool { return os.Getppid() != pid }, func() {}
}
