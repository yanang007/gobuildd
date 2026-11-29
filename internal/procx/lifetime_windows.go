package procx

import (
	"golang.org/x/sys/windows"
	"os"
)

func watchParent() (func() bool, func()) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(os.Getppid()))
	if err != nil {
		// An already exited parent has no handle. A permissions failure by
		// itself is not evidence that the build was canceled.
		return func() bool { return err == windows.ERROR_INVALID_PARAMETER }, func() {}
	}
	return func() bool {
		state, err := windows.WaitForSingleObject(h, 0)
		return err == nil && state == windows.WAIT_OBJECT_0
	}, func() { windows.CloseHandle(h) }
}
