package e2e_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// Even without tracing, concurrent wrappers must keep warnings away from
// both streams of a failing compile. The dispatch attempt lacks -trimpath,
// and the serial invocation has no Go work directory.
func TestToolWarningsWithoutTracing(t *testing.T) {
	dir := t.TempDir()
	session := "GOBUILDD_TRACE_SESSION_DIR=" + filepath.Join(dir, "session")
	compile := filepath.Join(goToolDir(t), "compile")
	if runtime.GOOS == "windows" {
		compile += ".exe"
	}
	src := filepath.Join(dir, "missing.go")
	var stdout, stderr bytes.Buffer
	plain := exec.Command(compile, src)
	plain.Stdout, plain.Stderr = &stdout, &stderr
	if err := plain.Run(); err == nil || plain.ProcessState == nil {
		t.Fatalf("expected a compiler error, got %v", err)
	}
	const copies = 4
	var wg sync.WaitGroup
	for _, settings := range [][]string{
		{"GOBUILDD_SERIAL_PACKAGES=.*", "GOBUILDD_DISPATCH_PACKAGES=", "GOBUILDD_TRACE_EXPORT_BATCH=0"},
		{"GOBUILDD_DISPATCH_PACKAGES=.*", "GOBUILDD_SERIAL_PACKAGES=", "GOBUILDD_EXEC_URL=http://127.0.0.1:1"},
	} {
		for range copies {
			wg.Go(func() {
				cmd := exec.Command(gobuilddBin, "toolexec", compile, src)
				cmd.Env = append(os.Environ(), session, "TOOLEXEC_IMPORTPATH=example/p", "GOBUILDD_TRACE=")
				cmd.Env = append(cmd.Env, settings...)
				var out, errb bytes.Buffer
				cmd.Stdout, cmd.Stderr = &out, &errb
				err := cmd.Run()
				if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != plain.ProcessState.ExitCode() || out.String() != stdout.String() || errb.String() != stderr.String() {
					t.Errorf("wrapped compile %v: %v, stdout %q, stderr %q; plain: %v, stdout %q, stderr %q", settings, err, out.String(), errb.String(), plain.ProcessState, stdout.String(), stderr.String())
				}
			})
		}
	}
	wg.Wait()
	out, warnings := gobuilddTrace(t, []string{session}, "export")
	if out != "" || strings.Count(warnings, "gobuildd toolexec: level=WARN") != 2*copies || strings.Count(warnings, "\n") != 2*copies || strings.Count(warnings, "work directory") != copies || strings.Count(warnings, "decision=fallback:no_trimpath") != copies {
		t.Fatalf("want one warning per invocation, got stdout %q, stderr %q", out, warnings)
	}
	if out, stderr := gobuilddTrace(t, []string{session}, "export"); out != "" || stderr != "" {
		t.Errorf("export replayed warnings: %q, %q", out, stderr)
	}
}

func TestQuietProgWarnsOnlyOnStderr(t *testing.T) {
	cmd := exec.Command(gobuilddBin, "prog")
	cmd.Env = append(os.Environ(), "GOBUILDD_DIR="+t.TempDir(), "GOBUILDD_SHARE=", "GOBUILDD_QUIET=1", "GOBUILDD_TRACE=1", "TRACEPARENT=bad")
	cmd.Stdin = strings.NewReader("{\"ID\":1,\"Command\":\"close\"}\n")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil || !strings.Contains(stderr.String(), "gobuildd prog: level=WARN") || !strings.Contains(stderr.String(), "TRACEPARENT") || strings.Count(stderr.String(), "\n") != 1 {
		t.Fatalf("prog: %v, stderr %q", err, stderr.String())
	}
	var hello struct{ KnownCommands []string }
	var closeResponse struct{ ID int }
	dec := json.NewDecoder(bytes.NewReader(out))
	if dec.Decode(&hello) != nil || len(hello.KnownCommands) == 0 || dec.Decode(&closeResponse) != nil || closeResponse.ID != 1 || dec.More() {
		t.Errorf("unexpected protocol output %q", out)
	}
}
