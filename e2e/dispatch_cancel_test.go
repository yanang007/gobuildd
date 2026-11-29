package e2e_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDispatchProcessTermination(t *testing.T) {
	root := t.TempDir()
	name := "compile"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	binDir := filepath.Join(root, "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(binDir, 0700); err != nil {
		t.Fatal(err)
	}
	version, err := exec.Command("go", "tool", "compile", "-V=full").Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "version"), version, 0600); err != nil {
		t.Fatal(err)
	}
	if data, err := exec.Command("go", "build", "-o", filepath.Join(binDir, name), "./testdata/blockcompile").CombinedOutput(); err != nil {
		t.Fatalf("build fixture compiler: %v\n%s", err, data)
	}
	dir := t.TempDir()
	for name, data := range map[string]string{"go.mod": "module example.com/hold\n\ngo 1.25\n", "a.go": "package hold\nconst N = 1\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scratch := t.TempDir()
	base, _ := runServe(t, freshGOCACHE(t), "GOBUILDD_EXECUTOR=1", "GOBUILDD_METRICS_PULL=1", "GOBUILDD_EXEC_DIR="+scratch,
		"GOBUILDD_EXEC_GOROOTS="+root, "GOBUILDD_EXEC_CAPACITY=slots=1", "GOBUILDD_EXEC_DEFAULT_DEMAND=slots=1")
	for i, killGo := range []bool{true, false} {
		wantFailures := i + 1
		t.Run(fmt.Sprintf("kill_go_%t", killGo), func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 40*time.Second)
			defer stop()
			cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOCACHE="+t.TempDir(), "GOCACHEPROG=", "GOWORK=off", "GOFLAGS="+toolexecFlags(), "GOBUILDD_EXEC_URL="+base, "GOBUILDD_DISPATCH_PACKAGES=^example[.]com/hold$", "GOBUILDD_NODE_TAG=")
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			var marker string
			var pid int
			for pid == 0 {
				paths, _ := filepath.Glob(filepath.Join(scratch, "actions", "action-*", "out", "started"))
				if len(paths) == 1 {
					data, _ := os.ReadFile(paths[0])
					pid, _ = strconv.Atoi(string(data))
					marker = paths[0]
				}
				select {
				case err := <-done:
					t.Fatalf("build ended before compiler started: %v %s", err, stderr.String())
				case <-ctx.Done():
					t.Fatal("compiler never started")
				case <-time.After(10 * time.Millisecond):
				}
			}
			if !strings.Contains(executorMetrics(t, base), `gobuildd_exec_resource_in_use{dimension="slots",node_tag=""} 1`) {
				t.Fatal("running compiler did not hold one slot")
			}
			if killGo {
				err = cmd.Process.Kill()
			} else {
				err = terminateCompiler(pid)
			}
			if err != nil {
				t.Fatal(err)
			}
			// Cancellation closes the execute connection. The server's public
			// metrics still expose the outcome and released admission slot.
			for {
				metrics := executorMetrics(t, base)
				if strings.Contains(metrics, fmt.Sprintf("result=\"exec_failed\",tool=\"compile\"} %d", wantFailures)) &&
					strings.Contains(metrics, `gobuildd_exec_resource_in_use{dimension="slots",node_tag=""} 0`) &&
					strings.Contains(metrics, `gobuildd_exec_queue_length{node_tag=""} 0`) {
					break
				}
				select {
				case <-ctx.Done():
					t.Fatal("executor did not report exec_failed and release its slot")
				case <-time.After(10 * time.Millisecond):
				}
			}
			action := filepath.Dir(filepath.Dir(marker))
			if _, err := os.Stat(action); !os.IsNotExist(err) {
				t.Fatalf("action directory remains: %s, %v", action, err)
			}
			err = <-done
			if killGo && err == nil || !killGo && (err != nil || strings.TrimSpace(stderr.String()) != "") {
				t.Fatalf("build: %v %s", err, stderr.String())
			}
		})
	}
}

func executorMetrics(t *testing.T, base string) string {
	t.Helper()
	resp, err := http.Get(base + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics: HTTP %d, %v", resp.StatusCode, err)
	}
	return string(data)
}
