package e2e_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
)

// Start a trace for one Go build; finish exports it once the tools have exited.
func dispatchTrace(t *testing.T) (env []string, finish func() []exportedSpan) {
	t.Helper()
	traceFile := filepath.Join(t.TempDir(), "trace.jsonl")
	env = []string{"GOBUILDD_TRACE_BASE_DIR=" + t.TempDir(), "GOBUILDD_TRACE_FILE=" + traceFile}
	tp, _ := gobuilddTrace(t, env, "begin", "-n", "dispatch")
	env = append(env, "TRACEPARENT="+tp, "GOBUILDD_TRACE=1")
	return env, func() []exportedSpan {
		gobuilddTrace(t, env, "end", "--export")
		return readExported(t, traceFile)
	}
}

func checkDispatchSpan(t *testing.T, spans []exportedSpan, pkg, want string) {
	t.Helper()
	for _, s := range spans {
		if s.Attrs["gobuildd.tool"] == "compile" && s.Attrs["gobuildd.package"] == pkg {
			if got := s.Attrs["gobuildd.dispatch"]; got != want {
				t.Errorf("%s span dispatch = %q, want %q", pkg, got, want)
			}
			return
		}
	}
	t.Errorf("missing compile span for %s", pkg)
}

// Build independent packages in parallel under one real Go command. Exercise
// the executor's fallback decisions and the wrapper's local classifications.
func TestDispatchObservations(t *testing.T) {
	const module = "example.com/decisions"
	dir := t.TempDir()
	write := func(path, data string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(dir, "go.mod"), "module "+module+"\n\ngo 1.25\n")
	want := map[string]string{
		"remote": "remote", "local": "local", "unknown_flag": "fallback:unknown_flag",
		"network_error": "fallback:network_error", "invalid_response": "fallback:invalid_response",
		"no_toolchain": "fallback:no_toolchain", "no_toolchain_again": "fallback:no_toolchain",
		"exec_failed": "fallback:exec_failed", "missing_inputs": "fallback:missing_inputs",
		"rejected_resources": "fallback:rejected_resources", "queue_timeout": "fallback:queue_timeout",
		"internal_error": "fallback:internal_error",
	}
	for pkg := range want {
		pkgDir := filepath.Join(dir, pkg)
		if err := os.Mkdir(pkgDir, 0700); err != nil {
			t.Fatal(err)
		}
		write(filepath.Join(pkgDir, "p.go"), "package p\n")
	}
	target, _ := runServe(t, freshGOCACHE(t), "GOBUILDD_EXECUTOR=1", "GOBUILDD_EXEC_GOROOTS="+runtime.GOROOT(), "GOBUILDD_EXEC_DIR="+t.TempDir())
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/exec/execute" {
			proxy.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		var req executor.ExecuteRequest
		if err := json.Unmarshal(body, &req); err != nil {
			t.Error(err)
			return
		}
		pkg := strings.TrimPrefix(req.Action.ImportPath, module+"/")
		res := executor.Result{Status: pkg, Fallback: true, Stderr: []byte("discarded executor diagnostic")}
		switch pkg {
		case "remote":
			r.Body = io.NopCloser(bytes.NewReader(body))
			proxy.ServeHTTP(w, r)
			return
		case "network_error":
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		case "invalid_response":
			io.WriteString(w, "malformed")
			return
		case "no_toolchain_again":
			res.Status = executor.NoToolchain
		case "missing_inputs":
			for _, d := range req.Action.Inputs {
				res.Missing = []executor.Digest{d}
				break
			}
		}
		json.NewEncoder(w).Encode(res)
	}))
	defer srv.Close()
	traceEnv, finish := dispatchTrace(t)
	env := append([]string{"GOFLAGS=" + toolexecFlags(), "GOBUILDD_TRACE_SKIP=cache.get.hit,cache.get.miss,cache.put",
		"GOBUILDD_EXEC_URL=" + srv.URL, "GOBUILDD_DISPATCH_PACKAGES=!/local$,^example[.]com/decisions/",
		`GOCACHEPROG="` + gobuilddBin + `" prog`, "GOBUILDD_DIR=" + t.TempDir(), "GOBUILDD_URL="}, traceEnv...)
	code, stderr := goWith(t, dir, t.TempDir(), []string{"build", "-trimpath", "-gcflags=" + module + "/unknown_flag=-l", "./..."}, env...)
	if code != 0 || strings.Contains(stderr, "discarded executor diagnostic") {
		t.Fatalf("build exit %d: %s", code, stderr)
	}
	spans := finish()
	for pkg, decision := range want {
		checkDispatchSpan(t, spans, module+"/"+pkg, decision)
	}
	counts := "dispatch=1 fallback=10(exec_failed,internal_error,invalid_response,missing_inputs,network_error,no_toolchain:" + runtime.Version() + "*2,queue_timeout,rejected_resources,unknown_flag)"
	if !strings.Contains(stderr, counts) || !statsLine.MatchString(stderr) {
		t.Errorf("want %s on prog stats line, got %s", counts, stderr)
	}
}

// These settings fail before an execution response is available.
func TestDispatchClientFallback(t *testing.T) {
	for _, tc := range []struct{ reason, setting string }{
		{"invalid_config", "GOBUILDD_EXEC_URL=invalid"},
		{"timeout", "GOBUILDD_DISPATCH_TIMEOUT=1ns"},
		{"unsupported_invocation", "GODEBUG=asyncpreemptoff=1"},
	} {
		t.Run(tc.reason, func(t *testing.T) {
			dir := t.TempDir()
			for file, data := range map[string]string{
				"go.mod": "module example.com/client\n\ngo 1.25\n", "client.go": "package client\n",
			} {
				if err := os.WriteFile(filepath.Join(dir, file), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			traceEnv, finish := dispatchTrace(t)
			env := append([]string{"GOFLAGS=" + toolexecFlags(), "GOBUILDD_EXEC_URL=http://127.0.0.1:1",
				"GOBUILDD_DISPATCH_PACKAGES=^example[.]com/client$", tc.setting}, traceEnv...)
			if code, stderr := goWith(t, dir, t.TempDir(), []string{"build", "-trimpath", "."}, env...); code != 0 || stderr != "" {
				t.Fatalf("build: exit %d, stderr %s", code, stderr)
			}
			checkDispatchSpan(t, finish(), "example.com/client", "fallback:"+tc.reason)
		})
	}
}

func TestExecutorCanDenyLocalRetry(t *testing.T) {
	for _, status := range []string{executor.NoToolchain, executor.MissingInputs, executor.ExecFailed,
		executor.InternalError, executor.RejectedResources, executor.QueueTimeout} {
		t.Run(status, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/exec/find-missing" {
					json.NewEncoder(w).Encode(executor.FindMissingResponse{})
					return
				}
				json.NewEncoder(w).Encode(executor.Result{Status: status, Fallback: false, Message: "executor detail"})
			}))
			defer server.Close()
			dir := t.TempDir()
			for name, data := range map[string]string{"go.mod": "module example.com/denied\n\ngo 1.25\n", "ok.go": "package ok\n"} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
					t.Fatal(err)
				}
			}
			traceEnv, finish := dispatchTrace(t)
			env := append(traceEnv, "GOFLAGS="+toolexecFlags(), "GOBUILDD_EXEC_URL="+server.URL, "GOBUILDD_DISPATCH_PACKAGES=^example[.]com/denied$")
			code, stderr := goWith(t, dir, t.TempDir(), []string{"build", "-trimpath", "."}, env...)
			if code == 0 || strings.Contains(stderr, "executor detail") {
				t.Fatalf("build exit %d, stderr %q", code, stderr)
			}
			checkDispatchSpan(t, finish(), "example.com/denied", "remote")
		})
	}
}
