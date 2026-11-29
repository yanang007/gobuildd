package e2e_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/native"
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
	h, err := native.New(t.TempDir(), scratch, []string{root}, native.WithAdmission("slots=1", "slots=1", ""))
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan executor.Result, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/exec/execute" {
			h.ServeHTTP(w, r)
			return
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		var result executor.Result
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Error(err)
		}
		results <- result
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
	}))
	defer srv.Close()
	for _, killGo := range []bool{true, false} {
		t.Run(fmt.Sprintf("kill_go_%t", killGo), func(t *testing.T) {
			ctx, stop := context.WithTimeout(t.Context(), 40*time.Second)
			defer stop()
			cmd := exec.CommandContext(ctx, "go", "build", "-trimpath", ".")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOCACHE="+t.TempDir(), "GOCACHEPROG=", "GOWORK=off", "GOFLAGS="+toolexecFlags(), "GOBUILDD_EXEC_URL="+srv.URL, "GOBUILDD_DISPATCH_PACKAGES=^example[.]com/hold$")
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
				// #72 places action directories under scratch/actions.
				for _, parent := range []string{scratch, filepath.Join(scratch, "actions")} {
					paths, _ := filepath.Glob(filepath.Join(parent, "action-*", "out", "started"))
					if len(paths) == 1 {
						data, _ := os.ReadFile(paths[0])
						pid, _ = strconv.Atoi(string(data))
						marker = paths[0]
					}
				}
				select {
				case err := <-done:
					t.Fatalf("build ended before compiler started: %v %s", err, stderr.String())
				case <-ctx.Done():
					t.Fatal("compiler never started")
				case <-time.After(10 * time.Millisecond):
				}
			}
			if s := h.Resources(); s.InUse["slots"] != 1 {
				t.Fatal(s)
			}
			if killGo {
				err = cmd.Process.Kill()
			} else {
				err = terminateCompiler(pid)
			}
			if err != nil {
				t.Fatal(err)
			}
			var result executor.Result
			select {
			case result = <-results:
			case <-ctx.Done():
				t.Fatal("remote action did not release after kill")
			}
			if result.Status != executor.ExecFailed || !result.Fallback {
				t.Fatalf("termination result %+v", result)
			}
			if s := h.Resources(); s.InUse["slots"] != 0 || s.Queued != 0 {
				t.Fatal(s)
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
