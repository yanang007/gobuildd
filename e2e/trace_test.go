package e2e_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// gobuilddTrace runs `gobuildd trace args...` with env added to a clean
// trace environment and returns stdout (trimmed) and stderr. It fails the
// test unless the command exits 0.
func gobuilddTrace(t *testing.T, env []string, args ...string) (string, string) {
	t.Helper()
	cmd := exec.Command(gobuilddBin, append([]string{"trace"}, args...)...)
	cmd.Env = append(os.Environ(), "TRACEPARENT=", "TRACESTATE=", "GOBUILDD_TRACE_KEY=", "GOBUILDD_TRACE_SESSION_DIR=",
		"OTEL_EXPORTER_OTLP_ENDPOINT=", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=", "OTEL_SERVICE_NAME=", "GOBUILDD_TRACE_ATTRS=", "GOBUILDD_NODE_TAG=")
	cmd.Env = append(cmd.Env, env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("gobuildd trace %v: %v\n%s", args, err, stderr.String())
	}
	return strings.TrimSpace(stdout.String()), stderr.String()
}

func TestTraceBeginEndExportToFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "trace.jsonl")
	base := []string{"GOBUILDD_TRACE_BASE_DIR=" + t.TempDir(), "GOBUILDD_TRACE_FILE=" + file}
	tp, stderr := gobuilddTrace(t, base, "begin", "-n", "build")
	if len(tp) != 55 || stderr != "" {
		t.Fatalf("begin printed %q, stderr %q", tp, stderr)
	}
	parent, stderr := gobuilddTrace(t, append(base, "TRACEPARENT="+tp), "end", "--export")
	if want := "gobuildd trace: exported 1 spans of trace " + tp[3:35] + "\n"; parent != "" || stderr != want {
		t.Fatalf("end --export printed %q, stderr %q; want stderr %q", parent, stderr, want)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"name":"build"`) || !strings.Contains(string(data), `"traceId":"`+tp[3:35]+`"`) {
		t.Errorf("trace file lacks the span:\n%s", data)
	}
}

func TestTraceExecReturnsTheExitCodeAndExports(t *testing.T) {
	file := filepath.Join(t.TempDir(), "trace.jsonl")
	// `gobuildd` without arguments prints usage and exits 2.
	cmd := exec.Command(gobuilddBin, "trace", "exec", "-n", "build", "--", gobuilddBin)
	cmd.Env = append(os.Environ(), "TRACEPARENT=", "GOBUILDD_TRACE_KEY=", "GOBUILDD_TRACE_SESSION_DIR=",
		"OTEL_EXPORTER_OTLP_ENDPOINT=", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=",
		"GOBUILDD_TRACE_BASE_DIR="+t.TempDir(), "GOBUILDD_TRACE_FILE="+file)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if code := cmd.ProcessState.ExitCode(); code != 2 || !strings.Contains(stderr.String(), "usage: gobuildd") {
		t.Fatalf("trace exec: exit %d (%v), stderr %q; want the command's 2 and its usage", code, err, stderr.String())
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"name":"build"`) || !strings.Contains(string(data), `"code":2`) {
		t.Errorf("trace file lacks the failed span:\n%s", data)
	}
}

func TestTraceBadTraceparentFailsOpen(t *testing.T) {
	out, stderr := gobuilddTrace(t, []string{"GOBUILDD_TRACE_BASE_DIR=" + t.TempDir(), "TRACEPARENT=bogus"}, "begin", "-n", "x")
	if out != "bogus" || !strings.Contains(stderr, "gobuildd trace: level=WARN") {
		t.Errorf("printed %q, stderr %q; want the unchanged TRACEPARENT and a warning", out, stderr)
	}
}
