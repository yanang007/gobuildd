package e2e_test

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// TestNoopToolexecExampleBuildsModule builds examples/noop-toolexec, which
// imports only protocol/toolexec, and uses it as -toolexec for a go build:
// the build must succeed with the same action IDs and binary as without it.
func TestNoopToolexecExampleBuildsModule(t *testing.T) {
	noop := filepath.Join(t.TempDir(), "noop-toolexec")
	if runtime.GOOS == "windows" {
		noop += ".exe"
	}
	build := exec.Command("go", "build", "-o", noop, "github.com/yanang007/gobuildd/examples/noop-toolexec")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building noop-toolexec: %v\n%s", err, out)
	}
	fixture, err := filepath.Abs(filepath.Join("testdata", "fixture"))
	if err != nil {
		t.Fatal(err)
	}
	plain := buildWithGraph(t, fixture)
	// Same quoting as toolexecFlags: one GOFLAGS word holding a quoted path.
	wrapped := buildWithGraph(t, fixture, `GOFLAGS='-toolexec="`+noop+`"'`)
	if diff := diffActionIDs(plain.actionIDs, wrapped.actionIDs); len(diff) > 0 {
		t.Errorf("action IDs differ with noop-toolexec:\n%s", strings.Join(diff, "\n"))
	}
	if !bytes.Equal(wrapped.binary, plain.binary) {
		t.Errorf("binary built through noop-toolexec differs from the plain one")
	}
}
