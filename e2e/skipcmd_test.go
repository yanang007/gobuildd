package e2e_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// TestGoBuildReachesRemoteByDefault checks that a `go build` is not affected
// by the default GOBUILDD_SKIP_COMMANDS: its parent command is "go build",
// which matches neither the negative nor the positive default rule, so
// uploads reach the server as before.
func TestGoBuildReachesRemoteByDefault(t *testing.T) {
	url := startServer(t)
	out := filepath.Join(t.TempDir(), "out")

	s := parseStats(t, goBuild(t, t.TempDir(), out, "GOBUILDD_URL="+url))
	if s["upload_ok"] == 0 {
		t.Fatalf("go build should upload with the default skip rules, got %v", s)
	}
}

// TestSkipCommandsNoneKeepsRemote checks that GOBUILDD_SKIP_COMMANDS=none
// leaves a go build's uploads reaching the server, same as the default.
func TestSkipCommandsNoneKeepsRemote(t *testing.T) {
	url := startServer(t)
	out := filepath.Join(t.TempDir(), "out")

	s := parseStats(t, goBuild(t, t.TempDir(), out, "GOBUILDD_URL="+url, "GOBUILDD_SKIP_COMMANDS=none"))
	if s["upload_ok"] == 0 {
		t.Fatalf("GOBUILDD_SKIP_COMMANDS=none should still upload, got %v", s)
	}
}

// TestSkipCommandsMatchingRuleBypassesRemote checks that a rule matching
// "go build" makes the session bypass the remote: nothing is uploaded and
// nothing is fetched remotely, while the build still succeeds.
func TestSkipCommandsMatchingRuleBypassesRemote(t *testing.T) {
	url := startServer(t)
	dir := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")

	first := parseStats(t, goBuild(t, dir, out, "GOBUILDD_URL="+url, `GOBUILDD_SKIP_COMMANDS=^go build( |$)`))
	if first["hit_remote"] != 0 || first["upload_ok"] != 0 || first["upload_fail"] != 0 {
		t.Fatalf("a matching rule should bypass the remote, got %v", first)
	}

	// A second build on the same cache dir hits locally, proving the bypass
	// kept local disk active rather than disabling the cache.
	second := parseStats(t, goBuild(t, dir, out, "GOBUILDD_URL="+url, `GOBUILDD_SKIP_COMMANDS=^go build( |$)`))
	if second["hit_local"] == 0 || second["hit_remote"] != 0 || second["miss"] != 0 {
		t.Fatalf("second build should hit locally only, got %v", second)
	}
}

// TestSkipCommandsRejectsABadRule checks that an invalid regex fails prog at
// startup and names the variable, rather than silently skipping nothing.
func TestSkipCommandsRejectsABadRule(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	stderr := goBuildMayFail(t, t.TempDir(), out, "GOBUILDD_SKIP_COMMANDS=[bad")
	if !strings.Contains(stderr, "GOBUILDD_SKIP_COMMANDS") {
		t.Errorf("error should name GOBUILDD_SKIP_COMMANDS, got:\n%s", stderr)
	}
}
