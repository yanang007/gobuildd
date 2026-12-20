package tracecmd_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/diagnostics"
	"github.com/yanang007/gobuildd/internal/tracecmd"
)

func TestInvalidSettingExits2(t *testing.T) {
	for _, args := range [][]string{
		{"begin"},
		{"end"},
		{"set", "-a", "k=v"},
		{"export", "--all"},
		{"exec", "--", "go", "version"},
	} {
		var stdout, stderr bytes.Buffer
		code := tracecmd.Run(args, tracecmd.Options{
			Environ: []string{"GOBUILDD_TRACE_BASE_DIR=" + t.TempDir(), "GOBUILDD_TRACE_EXPORT_BATCH=0"},
			Stdout:  &stdout,
			Stderr:  &stderr,
		})
		if code != 2 {
			t.Errorf("%v: exit code %d, want 2", args, code)
		}
		if !strings.Contains(stderr.String(), `GOBUILDD_TRACE_EXPORT_BATCH "0"`) {
			t.Errorf("%v: stderr = %q, want it to name the variable and value", args, stderr.String())
		}
		if stdout.Len() != 0 {
			t.Errorf("%v: stdout = %q, want nothing", args, stdout.String())
		}
	}
}

func TestMalformedTraceparentOnlyWarns(t *testing.T) {
	var stdout, stderr bytes.Buffer
	defer diagnostics.Install(&stderr, "gobuildd trace: ")()
	code := tracecmd.Run([]string{"begin"}, tracecmd.Options{
		Environ: []string{"GOBUILDD_TRACE_BASE_DIR=" + t.TempDir(), "TRACEPARENT=garbage"},
		Stdout:  &stdout,
		Stderr:  &stderr,
	})
	if code != 0 {
		t.Errorf("exit code %d, want 0", code)
	}
	if stdout.String() != "garbage\n" {
		t.Errorf("stdout = %q, want the unchanged TRACEPARENT", stdout.String())
	}
	if !strings.Contains(stderr.String(), "level=WARN") {
		t.Errorf("stderr = %q, want a warning", stderr.String())
	}
}
