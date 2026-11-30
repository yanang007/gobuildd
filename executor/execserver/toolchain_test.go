package execserver_test

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor/execserver"
)

// compilePath returns the path of the compile tool of the go on PATH.
func compilePath(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "env", "GOTOOLDIR").Output()
	if err != nil {
		t.Skipf("go env GOTOOLDIR: %v", err)
	}
	name := "compile"
	if runtime.GOOS == "windows" {
		name = "compile.exe"
	}
	return filepath.Join(strings.TrimSpace(string(out)), name)
}

func TestToolchainRegistryVersionProbe(t *testing.T) {
	compile := compilePath(t)
	reg := execserver.NewToolchains()
	if err := reg.Register(compile); err != nil {
		t.Fatalf("Register: %v", err)
	}

	// The match key is the exact `compile -V=full` output.
	out, err := exec.Command(compile, "-V=full").Output()
	if err != nil {
		t.Fatalf("compile -V=full: %v", err)
	}
	key := strings.TrimSpace(string(out))

	got, ok := reg.Lookup(key)
	if !ok {
		t.Fatalf("registry has no toolchain for %q", key)
	}
	if got != compile {
		t.Errorf("Lookup = %q, want %q", got, compile)
	}
}

func TestToolchainRegistryUnknownKeyMisses(t *testing.T) {
	reg := execserver.NewToolchains()
	if _, ok := reg.Lookup("compile version go-does-not-exist"); ok {
		t.Error("unknown key should miss")
	}
}

func TestToolchainRegistryRejectsNonCompile(t *testing.T) {
	// A tool whose base name is not "compile" is refused.
	reg := execserver.NewToolchains()
	if err := reg.Register("go"); err == nil {
		t.Error("Register should reject a tool that is not compile")
	}
}
