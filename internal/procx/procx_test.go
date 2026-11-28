package procx_test

import (
	"testing"

	"github.com/yanang007/gobuildd/internal/procx"
)

func TestCommand_Linux(t *testing.T) {
	p := procx.Process{Exe: "/usr/local/go/bin/go", Args: []string{"/usr/local/go/bin/go", "list", "-e", "./..."}}
	got := p.Command("linux")
	want := []string{"go", "list", "-e", "./..."}
	if !sliceEqual(got, want) {
		t.Errorf("Command(linux) = %v, want %v", got, want)
	}
}

func TestCommand_Darwin(t *testing.T) {
	p := procx.Process{Exe: "/usr/local/go/bin/go", Args: []string{"/usr/local/go/bin/go", "list", "-export=true"}}
	got := p.Command("darwin")
	want := []string{"go", "list", "-export=true"}
	if !sliceEqual(got, want) {
		t.Errorf("Command(darwin) = %v, want %v", got, want)
	}
}

func TestCommand_Windows_StripExeAndLowercase(t *testing.T) {
	p := procx.Process{Exe: `C:\Go\bin\GO.EXE`, Args: []string{`C:\Go\bin\GO.EXE`, "list"}}
	got := p.Command("windows")
	want := []string{"go", "list"}
	if !sliceEqual(got, want) {
		t.Errorf("Command(windows) = %v, want %v", got, want)
	}
}

func TestCommand_Windows_NoExeSuffix(t *testing.T) {
	// A windows binary without .exe suffix should still be lowercased.
	p := procx.Process{Exe: `C:\tools\Staticcheck`, Args: []string{`C:\tools\Staticcheck`}}
	got := p.Command("windows")
	want := []string{"staticcheck"}
	if !sliceEqual(got, want) {
		t.Errorf("Command(windows no .exe) = %v, want %v", got, want)
	}
}

func TestCommand_NoArgs(t *testing.T) {
	// Args is empty (pathological case): Command still returns exe basename.
	p := procx.Process{Exe: "/usr/bin/staticcheck", Args: nil}
	got := p.Command("linux")
	want := []string{"staticcheck"}
	if !sliceEqual(got, want) {
		t.Errorf("Command(no args) = %v, want %v", got, want)
	}
}

func TestCommand_OnlyArgv0(t *testing.T) {
	p := procx.Process{Exe: "/usr/bin/staticcheck", Args: []string{"/usr/bin/staticcheck"}}
	got := p.Command("linux")
	want := []string{"staticcheck"}
	if !sliceEqual(got, want) {
		t.Errorf("Command(only argv0) = %v, want %v", got, want)
	}
}

func sliceEqual(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
