//go:build unix

package toolexec

import (
	"os"
	"syscall"
)

// signaled reports the signal that ended the process ps describes, and its
// number.
func signaled(ps *os.ProcessState) (os.Signal, int, bool) {
	ws, ok := ps.Sys().(syscall.WaitStatus)
	if !ok || !ws.Signaled() {
		return nil, 0, false
	}
	return ws.Signal(), int(ws.Signal()), true
}
