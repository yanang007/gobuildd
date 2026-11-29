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
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yanang007/gobuildd/executor/remote"
)

// dispatchExport asks Go for the cache entry it uses on a subsequent build.
func dispatchExport(t *testing.T, dir, cache, pkg string) (string, string) {
	t.Helper()
	cmd := exec.Command("go", "list", "-trimpath", "-export", "-f", "{{.BuildID}} {{.Export}}", pkg)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOCACHE="+cache, "GOCACHEPROG=", "GOFLAGS=", "GOWORK=off")
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list %s: %v", pkg, err)
	}
	id, path, ok := strings.Cut(strings.TrimSpace(string(data)), " ")
	if !ok || id == "" || path == "" {
		t.Fatalf("go list %s returned %q", pkg, data)
	}
	return id, path
}

func TestDispatchPlainBuild(t *testing.T) {
	const pkg = "example.com/fixture/greet"
	dir := filepath.Join("testdata", "fixture")
	localCache, remoteCache := freshGOCACHE(t), freshGOCACHE(t)
	out := filepath.Join(t.TempDir(), "program")
	build := []string{"build", "-trimpath", "-o", out, "."}
	if code, stderr := goWith(t, dir, localCache, build, "GODEBUG=goindex=0"); code != 0 {
		t.Fatalf("local build: exit %d\n%s", code, stderr)
	}
	localBinary, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	localID, localArchive := dispatchExport(t, dir, localCache, pkg)
	_, depArchive := dispatchExport(t, dir, localCache, "strings")
	depHash := strings.TrimSuffix(filepath.Base(depArchive), "-d")

	// The local build has populated the executor's host cache with the
	// strings archive. Its digest should never appear in an upload.
	target, _ := runServe(t, localCache, "GOBUILDD_EXECUTOR=1",
		"GOBUILDD_EXEC_GOROOTS="+runtime.GOROOT(), "GOBUILDD_EXEC_DIR="+t.TempDir())
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(u)
	var executed, downloaded atomic.Int64
	observed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.Contains(r.URL.Path, depHash) {
			t.Errorf("uploaded strings despite host cache hit: %s", r.URL.Path)
		}
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/exec/blobs/") {
			downloaded.Add(1)
		}
		proxy.ServeHTTP(w, r)
	}))
	proxy.ModifyResponse = func(resp *http.Response) error {
		if resp.Request.URL.Path == "/exec/execute" {
			payload, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				return err
			}
			var result struct{ Status string }
			if err := json.Unmarshal(payload, &result); err != nil || result.Status != "ok" {
				t.Errorf("executor returned %s", payload)
			}
			resp.Body = io.NopCloser(bytes.NewReader(payload))
			executed.Add(1)
		}
		return nil
	}
	defer observed.Close()
	records := t.TempDir()
	env := []string{"GODEBUG=goindex=0", "GOBUILDD_EXEC_DEBUG_RECORD=" + records, "GOFLAGS=" + toolexecFlags(), "GOBUILDD_URL=" + observed.URL,
		"GOBUILDD_EXEC_URL=", "GOBUILDD_DISPATCH_PACKAGES=^example[.]com/fixture/greet$"}
	if code, stderr := goWith(t, dir, remoteCache, build, env...); code != 0 {
		t.Fatalf("dispatched build: exit %d\n%s", code, stderr)
	}
	if executed.Load() != 1 || downloaded.Load() == 0 {
		t.Fatalf("one selected package: got %d executions and %d blob downloads", executed.Load(), downloaded.Load())
	}
	entries, err := os.ReadDir(records)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		t.Fatalf("expected one complete recording, got %v (%v)", entries, err)
	}
	fresh, _ := runServe(t, freshGOCACHE(t), "GOBUILDD_EXECUTOR=1",
		"GOBUILDD_EXEC_GOROOTS="+runtime.GOROOT(), "GOBUILDD_EXEC_DIR="+t.TempDir())
	if err := replayRecording(t.Context(), remote.New(fresh, nil), filepath.Join(records, entries[0].Name())); err != nil {
		t.Fatalf("replay on an empty executor: %v", err)
	}
	remoteBinary, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(localBinary, remoteBinary) {
		t.Error("linked programs differ")
	}
	remoteID, remoteArchive := dispatchExport(t, dir, remoteCache, pkg)
	if remoteID != localID || filepath.Base(remoteArchive) != filepath.Base(localArchive) {
		t.Errorf("cache entry differs: local %s %s; remote %s %s", localID, localArchive, remoteID, remoteArchive)
	}
	local, err := os.ReadFile(localArchive)
	if err != nil {
		t.Fatal(err)
	}
	remote, err := os.ReadFile(remoteArchive)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(local, remote) {
		t.Error("selected package archives differ")
	}
}

// On build errors Go relays the compiler's output. A marker on the remote
// response lets this test detect a second compile of the same source locally,
// which would otherwise produce the same diagnostic and exit code.
func TestDispatchCompilerError(t *testing.T) {
	dir := t.TempDir()
	for path, contents := range map[string]string{
		"go.mod":    "module example.com/broken\n\ngo 1.25\n",
		"broken.go": "package broken\nfunc f() { missingName() }\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, path), []byte(contents), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	target, _ := runServe(t, freshGOCACHE(t), "GOBUILDD_EXECUTOR=1",
		"GOBUILDD_EXEC_GOROOTS="+runtime.GOROOT(), "GOBUILDD_EXEC_DIR="+t.TempDir())
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	const marker = "diagnostic from remote compiler\n"
	proxy := httputil.NewSingleHostReverseProxy(u)
	proxy.ModifyResponse = func(resp *http.Response) error {
		if resp.Request.URL.Path != "/exec/execute" {
			return nil
		}
		var result map[string]json.RawMessage
		err := json.NewDecoder(resp.Body).Decode(&result)
		resp.Body.Close()
		if err != nil {
			return err
		}
		if string(result["status"]) != `"compile_error"` || string(result["fallback"]) == "true" {
			t.Errorf("expected authoritative compile_error, got %s", result)
		}
		var stderr []byte
		if data := result["stderr"]; data != nil {
			if err := json.Unmarshal(data, &stderr); err != nil {
				return err
			}
		}
		result["stderr"], err = json.Marshal(append(stderr, marker...))
		if err != nil {
			return err
		}
		data, err := json.Marshal(result)
		if err != nil {
			return err
		}
		resp.Body = io.NopCloser(bytes.NewReader(data))
		resp.ContentLength = int64(len(data))
		resp.Header.Del("Content-Length")
		return nil
	}
	observed := httptest.NewServer(proxy)
	defer observed.Close()
	build := []string{"build", "-trimpath", "."}
	wantCode, wantStderr := goWith(t, dir, t.TempDir(), build)
	if wantCode == 0 || !strings.Contains(wantStderr, "undefined: missingName") {
		t.Fatalf("local build: exit %d\n%s", wantCode, wantStderr)
	}
	traceEnv, finish := dispatchTrace(t)
	env := append(traceEnv, "GOFLAGS="+toolexecFlags(), "GOBUILDD_EXEC_URL="+observed.URL, "GOBUILDD_DISPATCH_PACKAGES=^example[.]com/broken$")
	code, stderr := goWith(t, dir, t.TempDir(), build, env...)
	checkDispatchSpan(t, finish(), "example.com/broken", "remote")
	if code != wantCode || !strings.Contains(stderr, marker) || strings.Replace(stderr, marker, "", 1) != wantStderr {
		t.Errorf("remote compiler error: exit %d\n%s\nwant exit %d and local diagnostic plus marker:\n%s", code, stderr, wantCode, wantStderr)
	}
}

func TestDispatchServerDown(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	traceEnv, finish := dispatchTrace(t)
	env := append(traceEnv, "GOFLAGS="+toolexecFlags(), "GOBUILDD_EXEC_URL="+server.URL, "GOBUILDD_DISPATCH_PACKAGES=^example[.]com/fixture/greet$")
	code, stderr := goWith(t, filepath.Join("testdata", "fixture"), t.TempDir(), []string{"build", "-trimpath", "./greet"}, env...)
	checkDispatchSpan(t, finish(), "example.com/fixture/greet", "fallback:network_error")
	if code != 0 || stderr != "" {
		t.Errorf("unavailable executor: exit %d, stderr %q", code, stderr)
	}
}
