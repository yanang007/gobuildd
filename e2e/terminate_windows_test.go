package e2e_test

import "golang.org/x/sys/windows"

func terminateCompiler(pid int) error {
	h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	// Windows reports exceptional termination through NTSTATUS.
	return windows.TerminateProcess(h, 0xc000013a)
}
