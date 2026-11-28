//go:build linux

package procx

import (
	"os"
	"strconv"
	"strings"
)

// Parent returns the parent process's executable path and argv.
func Parent() (Process, error) {
	ppid := os.Getppid()
	pidStr := strconv.Itoa(ppid)

	exe, err := os.Readlink("/proc/" + pidStr + "/exe")
	if err != nil {
		return Process{}, err
	}

	raw, err := os.ReadFile("/proc/" + pidStr + "/cmdline")
	if err != nil {
		return Process{}, err
	}
	// cmdline is NUL-separated; the last byte is also NUL.
	parts := strings.Split(string(raw), "\x00")
	// Drop the trailing empty element produced by the final NUL.
	if len(parts) > 0 && parts[len(parts)-1] == "" {
		parts = parts[:len(parts)-1]
	}

	return Process{Exe: exe, Args: parts}, nil
}
