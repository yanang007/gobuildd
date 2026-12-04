package tracing_test

import (
	"os/exec"
	"strings"
	"testing"
)

// TestInterceptorsDoNotImportInternal keeps the public interceptors under
// executor/ usable by other -toolexec programs: neither they nor anything
// they import may be one of gobuildd's internal/ packages (#140, #141).
func TestInterceptorsDoNotImportInternal(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go command not found:", err)
	}
	const module = "github.com/yanang007/gobuildd"
	out, err := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}",
		module+"/executor/tracing", module+"/executor/rusage", module+"/executor/dispatch").Output()
	if err != nil {
		var stderr string
		if exitErr, ok := err.(*exec.ExitError); ok {
			stderr = string(exitErr.Stderr)
		}
		t.Fatalf("go list: %v\n%s", err, stderr)
	}
	var bad []string
	for _, p := range strings.Fields(string(out)) {
		if strings.HasPrefix(p, module+"/internal/") {
			bad = append(bad, p)
		}
	}
	if len(bad) > 0 {
		t.Errorf("executor/tracing, executor/rusage or executor/dispatch depends on internal packages:\n%s", strings.Join(bad, "\n"))
	}
}
