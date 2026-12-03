package toolexec_test

import (
	"os/exec"
	"strings"
	"testing"
)

// toolexecPkg is the import path of the package under test.
const toolexecPkg = "github.com/yanang007/gobuildd/protocol/toolexec"

// TestDependsOnlyOnStandardLibrary keeps protocol/toolexec importable by
// any -toolexec program without pulling in gobuildd or third-party modules.
func TestDependsOnlyOnStandardLibrary(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go command not found:", err)
	}
	out, err := exec.Command("go", "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", toolexecPkg).Output()
	if err != nil {
		var stderr string
		if exitErr, ok := err.(*exec.ExitError); ok {
			stderr = string(exitErr.Stderr)
		}
		t.Fatalf("go list: %v\n%s", err, stderr)
	}
	var bad []string
	for _, p := range strings.Fields(string(out)) {
		if p != toolexecPkg {
			bad = append(bad, p)
		}
	}
	if len(bad) > 0 {
		t.Errorf("%s depends on non-standard packages:\n%s", toolexecPkg, strings.Join(bad, "\n"))
	}
}
