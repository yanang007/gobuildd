//go:build windows || darwin || linux

package native

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestCompilerWriteAccess(t *testing.T) {
	const probe = "GOBUILDD_TEST_RESTRICTED_OUTPUT"
	if out := os.Getenv(probe); out != "" {
		if err := os.WriteFile(filepath.Join(out, "pkg.a"), []byte("output"), 0600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(out), "input.go"), []byte("changed"), 0600); !errors.Is(err, fs.ErrPermission) {
			fmt.Fprintf(os.Stderr, "input write: got %v, want permission denied\n", err)
			os.Exit(1)
		}
		if err := os.WriteFile(filepath.Join(filepath.Dir(filepath.Dir(out)), "other-action", "pkg.a"), []byte("output"), 0600); !errors.Is(err, fs.ErrPermission) {
			fmt.Fprintf(os.Stderr, "sibling action write: got %v, want permission denied\n", err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	action := filepath.Join(root, "action")
	out := filepath.Join(action, "out")
	for _, dir := range []string{out, filepath.Join(root, "other-action")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(action, "input.go"), []byte("package fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCompilerWriteAccess$")
	cmd.Dir = action
	cmd.Env = []string{probe + "=" + out}
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := runCompiler(context.Background(), cmd, out); err != nil {
		t.Fatal(err)
	}
}
