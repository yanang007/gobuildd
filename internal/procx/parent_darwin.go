//go:build darwin

package procx

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"

	"golang.org/x/sys/unix"
)

// Parent returns the parent process's executable path and argv.
//
// It uses sysctl KERN_PROCARGS2 which returns:
//
//	int32 argc | exec_path (NUL-terminated) | argv[0]…argv[argc-1] (NUL-separated) | env…
func Parent() (Process, error) {
	ppid := os.Getppid()

	raw, err := unix.SysctlRaw("kern.procargs2", ppid)
	if err != nil {
		return Process{}, fmt.Errorf("sysctl kern.procargs2 %d: %w", ppid, err)
	}
	if len(raw) < 4 {
		return Process{}, fmt.Errorf("kern.procargs2: response too short (%d bytes)", len(raw))
	}

	argc := int(binary.LittleEndian.Uint32(raw[:4]))
	rest := raw[4:]

	// Skip the executable path (NUL-terminated, then padded to pointer alignment).
	nulIdx := bytes.IndexByte(rest, 0)
	if nulIdx < 0 {
		return Process{}, fmt.Errorf("kern.procargs2: no NUL after exec path")
	}
	exePath := string(rest[:nulIdx])
	rest = rest[nulIdx+1:]

	// The exec path is NUL-padded before argv[0] starts.
	for len(rest) > 0 && rest[0] == 0 {
		rest = rest[1:]
	}

	// Read argc NUL-separated strings.
	args := make([]string, 0, argc)
	for i := 0; i < argc && len(rest) > 0; i++ {
		nulIdx = bytes.IndexByte(rest, 0)
		if nulIdx < 0 {
			args = append(args, string(rest))
			break
		}
		args = append(args, string(rest[:nulIdx]))
		rest = rest[nulIdx+1:]
	}

	return Process{Exe: exePath, Args: args}, nil
}
