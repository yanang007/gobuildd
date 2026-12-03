//go:build !unix

package toolexec

import "os"

// signaled always reports false: processes on this platform do not end by
// signals.
func signaled(*os.ProcessState) (os.Signal, int, bool) { return nil, 0, false }
