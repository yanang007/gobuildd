package e2e_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func serviceFixture(t *testing.T, dir string) (string, []string, string) {
	// Redirect the installer's ProgramData so its ACL changes only affect
	// this test. SCM launches the service with absolute paths.
	t.Setenv("ProgramData", dir)
	bin := filepath.Join(dir, "gobuildd-server.exe")
	data, err := os.ReadFile(serverBin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, data, 0700); err != nil {
		t.Fatal(err)
	}
	// LocalService must be able to execute the private copy.
	if out, err := exec.Command("icacls", bin, "/grant", "*S-1-5-19:RX").CombinedOutput(); err != nil {
		t.Fatalf("icacls: %v: %s", err, out)
	}
	return bin, nil, filepath.Join(dir, "gobuildd", "cache")
}

func serviceCommand(ctx context.Context, bin string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, bin, append([]string{"service"}, args...)...)
}

func serviceDiagnostics(t *testing.T) {
	diagnostic(t, "sc.exe", "queryex", "gobuildd-server")
	diagnostic(t, "wevtutil", "qe", "Application", "/q:*[System[Provider[@Name='gobuildd-server']]]", "/rd:true", "/c:10", "/f:text")
}
