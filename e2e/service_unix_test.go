//go:build linux || darwin

package e2e_test

import (
	"context"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"testing"
)

// Run as the caller so the service can access the suite's private binary
// and temporary cache. Only service management uses sudo.
func serviceFixture(t *testing.T, dir string) (string, []string, string) {
	u, err := user.Current()
	if err != nil {
		t.Fatal(err)
	}
	root := "/var/cache/gobuildd"
	if runtime.GOOS == "darwin" {
		root = "/Library/Caches/gobuildd"
	}
	// A system registration provisions this directory even with a custom cache.
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Fatalf("refusing to touch existing service data at %s", root)
	}
	return serverBin, []string{"--user", u.Username}, filepath.Join(dir, "cache")
}

func serviceCommand(ctx context.Context, bin string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, "sudo", append([]string{"-n", bin, "service"}, args...)...)
}

func serviceDiagnostics(t *testing.T) {
	if runtime.GOOS == "darwin" {
		diagnostic(t, "sudo", "-n", "launchctl", "print", "system/gobuildd-server")
		diagnostic(t, "sudo", "-n", "tail", "-50", "/var/log/gobuildd-server.err.log")
	} else {
		diagnostic(t, "sudo", "-n", "journalctl", "-u", "gobuildd-server", "-n", "50", "--no-pager")
	}
}
