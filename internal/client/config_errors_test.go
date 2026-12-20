package client

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/diagnostics"
	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/tracectx"
)

func TestToolexecFailsOnAnInvalidTraceSetting(t *testing.T) {
	for _, enabled := range []string{traceEnv + "=1", dispatch.PackagesEnv + "=^example/"} {
		var stderr bytes.Buffer
		code := Toolexec([]string{"gobuildd-no-such-tool"}, ToolexecOptions{
			Stdout: io.Discard,
			Stderr: &stderr,
			Env:    []string{enabled, "GOBUILDD_TRACE_SESSION_DIR=" + t.TempDir(), "GOBUILDD_TRACE_EXPORT_BATCH=0"},
		})
		if code != exitConfig {
			t.Errorf("%s: exit code %d, want %d", enabled, code, exitConfig)
		}
		if got := stderr.String(); !strings.Contains(got, `GOBUILDD_TRACE_EXPORT_BATCH "0"`) {
			t.Errorf("%s: stderr = %q, want it to name GOBUILDD_TRACE_EXPORT_BATCH and its value", enabled, got)
		}
	}
}

func TestToolexecInvalidSettingsWithoutStderr(t *testing.T) {
	opts := ToolexecOptions{Env: []string{traceEnv + "=1", "GOBUILDD_TRACE_EXPORT_BATCH=0"}}
	if code := Toolexec([]string{"gobuildd-no-such-tool"}, opts); code != exitConfig {
		t.Errorf("exit code %d, want %d", code, exitConfig)
	}
}

// goTool returns the go command, which prints its version on stdout, as a
// tool for Toolexec.
func goTool(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("go")
	if err != nil {
		t.Skip("no go command on PATH")
	}
	return p
}

// toolEnv is the test process's environment without any gobuildd or trace
// setting, plus kvs.
func toolEnv(kvs ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GOBUILDD_") && !strings.HasPrefix(kv, tracectx.TraceparentEnv+"=") && !strings.HasPrefix(kv, "GOFLAGS=") {
			env = append(env, kv)
		}
	}
	return append(env, kvs...)
}

func TestToolexecFailsOnAnInvalidDispatchSetting(t *testing.T) {
	go_ := goTool(t)
	for _, kv := range []string{
		"GOBUILDD_DISPATCH_TIMEOUT=bad",
		"GOBUILDD_NODE_TAG=bad tag",
		dispatch.PackagesEnv + "=^example/,![bad",
	} {
		name, value, _ := strings.Cut(kv, "=")
		var stdout, stderr bytes.Buffer
		// Tracing is off: dispatch alone parses its config.
		code := Toolexec([]string{go_, "version"}, ToolexecOptions{
			Stdout: &stdout,
			Stderr: &stderr,
			Env:    toolEnv(dispatch.PackagesEnv+"=^example/", kv),
		})
		if code != exitConfig {
			t.Errorf("%s: exit code %d, want %d", kv, code, exitConfig)
		}
		if stdout.Len() != 0 {
			t.Errorf("%s: stdout = %q, want the tool not to run", kv, stdout.String())
		}
		if want := fmt.Sprintf("%s %q", name, value); !strings.Contains(stderr.String(), want) {
			t.Errorf("%s: stderr = %q, want it to contain %s", kv, stderr.String(), want)
		}
	}
}

func TestToolexecReadsNoConfigWithTracingAndDispatchOff(t *testing.T) {
	go_ := goTool(t)
	for _, v := range []string{"", " ", "none", " , "} {
		var stdout, stderr bytes.Buffer
		code := Toolexec([]string{go_, "version"}, ToolexecOptions{
			Stdout: &stdout,
			Stderr: &stderr,
			Env: toolEnv(dispatch.PackagesEnv+"="+v,
				"GOBUILDD_TRACE_EXPORT_BATCH=0", "GOBUILDD_DISPATCH_TIMEOUT=bad", "GOBUILDD_NODE_TAG=bad tag"),
		})
		if code != 0 || !strings.Contains(stdout.String(), "go version") {
			t.Errorf("packages %q: exit code %d, stdout %q, stderr %q; want the tool to run", v, code, stdout.String(), stderr.String())
		}
	}
}

func TestProgRefusesAnInvalidTraceSetting(t *testing.T) {
	_, _, err := progTrace([]string{"GOBUILDD_TRACE_EXPORT_BATCH=0"})
	if err == nil || !strings.Contains(err.Error(), "GOBUILDD_TRACE_EXPORT_BATCH") {
		t.Errorf("err = %v, want an error naming GOBUILDD_TRACE_EXPORT_BATCH", err)
	}
}

func TestProgMalformedTraceparentOnlyWarns(t *testing.T) {
	var stderr bytes.Buffer
	defer diagnostics.Install(&stderr, "gobuildd prog: ")()
	_, parent, err := progTrace([]string{tracectx.TraceparentEnv + "=garbage"})
	if err != nil {
		t.Errorf("err = %v, want nil", err)
	}
	if parent.IsValid() {
		t.Error("parent is valid, want invalid")
	}
	if !strings.Contains(stderr.String(), "level=WARN") {
		t.Errorf("stderr = %q, want a warning", stderr.String())
	}
}
