// Package procx reads the parent process's executable path and argv.
//
// Two layers:
//   - [Parent] is the raw layer: platform-specific, returns a [Process] with
//     the full executable path and argv.
//   - [Process.Command] is the normalised layer: a pure function that takes
//     a GOOS string and returns [basename(exe), argv[1:]...] with
//     OS-specific normalisation applied to the exe name.
//
// Unsupported platforms (anything other than linux, windows, darwin) return
// [errors.ErrUnsupported] from [Parent].
package procx

import "strings"

// Process holds the raw data for a process.
type Process struct {
	Exe  string   // full path to the executable
	Args []string // argv, including argv[0]
}

// Command returns the normalised command tokens: [normalised-exe-basename,
// argv[1:]...].
//
// Normalisation rules applied to the exe basename:
//   - Always: the last element of Exe, split on "/", and also on "\\" when
//     goos is "windows". The split follows goos, not the host, so a Windows
//     path is split the same way on any machine.
//   - goos == "windows": strip a trailing ".exe" suffix (case-insensitive)
//     and lowercase the whole name.
//
// goos is accepted as a parameter (not runtime.GOOS) so that tests can
// exercise all three normalisation paths on any host.
func (p Process) Command(goos string) []string {
	seps := "/"
	if goos == "windows" {
		seps = `/\`
	}
	name := p.Exe[strings.LastIndexAny(p.Exe, seps)+1:]
	if goos == "windows" {
		// Lowercase then strip .exe so "GO.EXE" becomes "go".
		name = strings.TrimSuffix(strings.ToLower(name), ".exe")
	}
	tail := 0
	if len(p.Args) > 1 {
		tail = len(p.Args) - 1
	}
	out := make([]string, 1, 1+tail)
	out[0] = name
	if tail > 0 {
		out = append(out, p.Args[1:]...)
	}
	return out
}
