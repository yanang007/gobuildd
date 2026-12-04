//go:build unix

package e2e_test

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Ctrl+C sends SIGINT to the terminal's foreground process group. Here only
// `trace exec` gets it, so the command stops only if exec forwards it; exec
// survives to export the span and exits 128+SIGINT like a shell.
func TestTraceExecForwardsInterruptToTheCommand(t *testing.T) {
	file := filepath.Join(t.TempDir(), "trace.jsonl")
	cmd := exec.Command(gobuilddBin, "trace", "exec", "-n", "build", "--", "sh", "-c", "echo ready; exec sleep 60")
	cmd.Env = append(os.Environ(), "TRACEPARENT=", "GOBUILDD_TRACE_KEY=", "GOBUILDD_TRACE_SESSION_DIR=",
		"OTEL_EXPORTER_OTLP_ENDPOINT=", "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT=",
		"GOBUILDD_TRACE_BASE_DIR="+t.TempDir(), "GOBUILDD_TRACE_FILE="+file)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if _, err := bufio.NewReader(stdout).ReadString('\n'); err != nil {
		cmd.Process.Kill()
		t.Fatal(err)
	}
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	timer := time.AfterFunc(30*time.Second, func() { cmd.Process.Kill() })
	defer timer.Stop()
	cmd.Wait()
	if code := cmd.ProcessState.ExitCode(); code != 130 {
		t.Fatalf("trace exec exited %d, want 130", code)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"name":"build"`) || !strings.Contains(string(data), `"code":2`) {
		t.Errorf("trace file lacks the failed span:\n%s", data)
	}
}
