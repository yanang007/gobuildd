//go:build windows

package procx

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Parent returns the parent process's executable path and argv.
func Parent() (Process, error) {
	ppid := os.Getppid()
	// Both queries below need only limited query rights, which are granted
	// for more processes than PROCESS_QUERY_INFORMATION or PROCESS_VM_READ.
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(ppid))
	if err != nil {
		return Process{}, err
	}
	defer windows.CloseHandle(h)

	exe, err := imageName(h)
	if err != nil {
		return Process{}, err
	}

	// Command line via NtQueryInformationProcess(ProcessCommandLineInformation).
	args, err := parentArgs(h)
	if err != nil {
		return Process{}, err
	}

	return Process{Exe: exe, Args: args}, nil
}

// imageName returns the full executable path of the process. Paths may be
// longer than MAX_PATH, so the buffer grows until the name fits.
func imageName(h windows.Handle) (string, error) {
	for n := uint32(windows.MAX_PATH); ; n *= 2 {
		buf := make([]uint16, n)
		size := n
		err := windows.QueryFullProcessImageName(h, 0, &buf[0], &size)
		if err == nil {
			return windows.UTF16ToString(buf[:size]), nil
		}
		if err != windows.ERROR_INSUFFICIENT_BUFFER || n >= 1<<15 {
			return "", err
		}
	}
}

// parentArgs reads the parent's command line and splits it into argv.
// ProcessCommandLineInformation needs Windows 8.1 or later.
func parentArgs(h windows.Handle) ([]string, error) {
	// The first call fails but reports the buffer size it needs. A failure that
	// reports no size is the real error (access denied, unsupported class).
	var needed uint32
	err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, nil, 0, &needed)
	if needed < uint32(unsafe.Sizeof(windows.NTUnicodeString{})) {
		if err != nil {
			return nil, err
		}
		return nil, errors.New("procx: NtQueryInformationProcess reported no command line")
	}
	// The buffer holds an NTUnicodeString whose Buffer points into it. Ask for
	// needed bytes, plus enough padding to align the struct to a pointer.
	// Pass nil for the returned length: the kernel overwrites it with the
	// bytes written, which is shorter than the buffer it asked for.
	align := uintptr(unsafe.Alignof(windows.NTUnicodeString{}))
	buf := make([]byte, uintptr(needed)+align)
	p := unsafe.Pointer(&buf[0])
	if off := uintptr(p) % align; off != 0 {
		p = unsafe.Add(p, align-off)
	}
	if err := windows.NtQueryInformationProcess(h, windows.ProcessCommandLineInformation, p, needed, nil); err != nil {
		return nil, err
	}
	us := (*windows.NTUnicodeString)(p)
	return windows.DecomposeCommandLine(us.String())
}
