package procx_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/procx"
)

// TestParent_ReExec checks Parent against a parent whose argv is known. The
// test process starts a middle process with a marker argument, and the middle
// process starts a child that calls Parent. The child's parent is the middle
// process, so Parent must return the test binary and argv with the marker.
func TestParent_ReExec(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("re-exec test only runs on linux/windows/darwin")
	}
	switch os.Getenv(roleEnv) {
	case "middle":
		runMiddle()
	case "child":
		runChild()
	}

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe, "-test.run=^TestParent_ReExec$", marker)
	cmd.Env = append(os.Environ(), roleEnv+"=middle")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("middle process failed: %v\noutput: %s", err, out)
	}

	var got procx.Process
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("unmarshal child output: %v\nraw: %s", err, out)
	}

	wantExe, _ := filepath.EvalSymlinks(exe)
	gotExe, _ := filepath.EvalSymlinks(got.Exe)
	if !strings.EqualFold(gotExe, wantExe) {
		t.Errorf("Exe = %q, want %q", got.Exe, exe)
	}
	if len(got.Args) < 2 || got.Args[len(got.Args)-1] != marker {
		t.Errorf("Args = %q, want the last one to be %q", got.Args, marker)
	}
}

const (
	roleEnv = "GOBUILDD_PROCX_ROLE"
	marker  = "procx-marker with space"
)

// runMiddle starts the child and copies its output, so the child's parent
// has the marker in its argv.
func runMiddle() {
	cmd := exec.Command(os.Args[0], "-test.run=^TestParent_ReExec$")
	cmd.Env = append(os.Environ(), roleEnv+"=child")
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		os.Exit(1)
	}
	os.Exit(0)
}

// runChild calls Parent() and writes the result as JSON to stdout.
func runChild() {
	p, err := procx.Parent()
	if err != nil {
		os.Stderr.WriteString(err.Error())
		os.Exit(1)
	}
	if err := json.NewEncoder(os.Stdout).Encode(p); err != nil {
		os.Stderr.WriteString(err.Error())
		os.Exit(1)
	}
	os.Exit(0)
}

// TestParent_FallbackUnsupported verifies that on unsupported platforms
// Parent returns errors.ErrUnsupported. This test is a no-op on supported
// platforms; the cross-compile check in CI covers the fallback build.
func TestParent_FallbackUnsupported(t *testing.T) {
	if runtime.GOOS == "linux" || runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		t.Skip("fallback only applies to unsupported platforms")
	}
	_, err := procx.Parent()
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("Parent() = %v, want errors.ErrUnsupported", err)
	}
}
