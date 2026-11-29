package native

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Use a real compiler in each fake installation so discovery must locate
// the native binary and register the version it reports.
func TestDiscoverToolchainLayouts(t *testing.T) {
	tool := filepath.Join("pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH, "compile")
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	source := filepath.Join(runtime.GOROOT(), tool)
	cmd := exec.Command(source, "-V=full")
	cmd.Env = []string{}
	output, err := cmd.Output()
	want := strings.TrimSpace(string(output))
	if err != nil {
		t.Fatal(err)
	}
	for _, layout := range []string{"mise/installs/go/1.25.12", "sdk/go1.25.12", "mod/golang.org/toolchain@v0.0.1-go1.25.12." + runtime.GOOS + "-" + runtime.GOARCH, "usr/local/go", "custom/release"} {
		t.Run(layout, func(t *testing.T) {
			home := t.TempDir()
			patterns := append([]string{filepath.Join(home, "custom", "*")}, defaultPatterns(home, filepath.Join(home, "mise"), filepath.Join(home, "mod"), filepath.Join(home, "usr", "local", "go"))...)
			binary := filepath.Join(home, filepath.FromSlash(layout), tool)
			installCompiler(t, source, binary)
			registry, err := discover(patterns)
			if err != nil || len(registry) != 1 || registry[want] != binary {
				t.Fatalf("registry = %v, %v; want %q at %q", registry, err, want, binary)
			}
			// A configured installation has priority over a duplicate default.
			preferred := filepath.Join(home, "preferred", tool)
			installCompiler(t, source, preferred)
			registry, err = discover(append([]string{filepath.Join(home, "preferred")}, patterns...))
			if err != nil || registry[want] != preferred {
				t.Fatalf("priority = %v, %v", registry, err)
			}
		})
	}
}

func installCompiler(t *testing.T, src, dst string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
		t.Fatal(err)
	}
	// Windows can keep the GOROOT executable mapped while other packages build,
	// which also prevents deleting any hard link to it during fixture cleanup.
	if runtime.GOOS != "windows" {
		if err := os.Link(src, dst); err == nil {
			return
		}
	}
	in, err := os.Open(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0700)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	if e := out.Close(); e != nil {
		t.Fatal(e)
	}
	if err != nil {
		t.Fatal(err)
	}
}
