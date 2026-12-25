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
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
)

// goroot returns the GOROOT of the go on PATH.
func goroot(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "env", "GOROOT").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// startExecutor runs gobuildd-server with the executor on, over the host
// GOCACHE dir hostCache, with the go on PATH registered.
func startExecutor(t *testing.T, hostCache string) string {
	t.Helper()
	url, _ := runServe(t, hostCache,
		"GOBUILDD_EXEC=1",
		"GOBUILDD_EXEC_GOROOTS="+goroot(t),
		"GOBUILDD_EXEC_DIR="+t.TempDir(),
	)
	return url
}

// execProxy forwards to an executor and records what the client asked for.
type execProxy struct {
	url      string
	mu       sync.Mutex
	uploads  int
	statuses []string // status of each execute response
}

func newExecProxy(t *testing.T, upstream string) *execProxy {
	t.Helper()
	target, err := url.Parse(upstream)
	if err != nil {
		t.Fatal(err)
	}
	p := &execProxy{}
	rp := httputil.NewSingleHostReverseProxy(target)
	rp.ModifyResponse = func(resp *http.Response) error {
		if resp.Request.URL.Path != "/exec/execute" {
			return nil
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		resp.Body = io.NopCloser(bytes.NewReader(body))
		var r struct{ Status string }
		json.Unmarshal(body, &r)
		p.mu.Lock()
		p.statuses = append(p.statuses, r.Status)
		p.mu.Unlock()
		return nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/exec/blob/") {
			p.mu.Lock()
			p.uploads++
			p.mu.Unlock()
		}
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	p.url = srv.URL
	return p
}

func (p *execProxy) snapshot() (uploads int, statuses []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.uploads, append([]string(nil), p.statuses...)
}

// dispatchEnv is the client environment that dispatches packages matching
// rule to execURL.
func dispatchEnv(execURL, rule string) []string {
	return []string{
		"GOFLAGS=" + toolexecFlags(),
		"GOBUILDD_DISPATCH_PACKAGES=" + rule,
		"GOBUILDD_EXEC_URL=" + execURL,
		"GOBUILDD_URL=",
		"GOBUILDD_TOKEN=",
		"GOBUILDD_EXEC_DEBUG_RECORD=" + recordDir,
	}
}

func fixtureDir() string { return filepath.Join("testdata", "fixture") }

func TestDispatchedPackageIsByteIdenticalToLocal(t *testing.T) {
	proxy := newExecProxy(t, startExecutor(t, freshGOCACHE(t)))
	local := buildWithGraph(t, fixtureDir(), "GOFLAGS="+toolexecFlags())
	remote := buildWithGraph(t, fixtureDir(), dispatchEnv(proxy.url, `^example\.com/fixture/greet$`)...)

	if _, statuses := proxy.snapshot(); len(statuses) != 1 || statuses[0] != "" {
		t.Fatalf("want one successful remote compile, got execute statuses %q", statuses)
	}
	if !bytes.Equal(local.binary, remote.binary) {
		t.Error("binary with a dispatched package differs from the local build")
	}
	if diff := diffActionIDs(local.actionIDs, remote.actionIDs); len(diff) > 0 {
		t.Errorf("action IDs differ:\n%s", strings.Join(diff, "\n"))
	}

	// The cache entries: every action and output file name, which go names
	// by action ID and by content hash.
	entries := func(env ...string) []string {
		gocache := t.TempDir()
		args := []string{"build", "-trimpath", "-o", filepath.Join(t.TempDir(), "out"), "."}
		if code, stderr := goWith(t, fixtureDir(), gocache, args, env...); code != 0 {
			t.Fatalf("go build: exit %d\n%s", code, stderr)
		}
		var names []string
		filepath.WalkDir(gocache, func(p string, d os.DirEntry, err error) error {
			if err == nil && !d.IsDir() && (strings.HasSuffix(p, "-a") || strings.HasSuffix(p, "-d")) {
				names = append(names, d.Name())
			}
			return nil
		})
		sort.Strings(names)
		return names
	}
	if l, r := entries("GOFLAGS="+toolexecFlags()), entries(dispatchEnv(proxy.url, `^example\.com/fixture/greet$`)...); strings.Join(l, " ") != strings.Join(r, " ") {
		t.Errorf("cache entries differ: local %d, dispatched %d", len(l), len(r))
	}

	// The archive itself, built on its own.
	archive := func(env ...string) []byte {
		out := filepath.Join(t.TempDir(), "greet.a")
		args := []string{"build", "-trimpath", "-o", out, "./greet"}
		if code, stderr := goWith(t, fixtureDir(), t.TempDir(), args, env...); code != 0 {
			t.Fatalf("go build ./greet: exit %d\n%s", code, stderr)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if !bytes.Equal(archive("GOFLAGS="+toolexecFlags()), archive(dispatchEnv(proxy.url, `^example\.com/fixture/greet$`)...)) {
		t.Error("dispatched greet archive differs from the local one")
	}
}

// brokenFixture returns a copy of the fixture whose greet package does not
// compile.
func brokenFixture(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS(fixtureDir())); err != nil {
		t.Fatal(err)
	}
	bad := "package greet\n\nfunc Hello(name string) string { return undefinedName }\n"
	if err := os.WriteFile(filepath.Join(dir, "greet", "greet.go"), []byte(bad), 0o666); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestDispatchedCompileErrorFailsLikeLocal(t *testing.T) {
	proxy := newExecProxy(t, startExecutor(t, freshGOCACHE(t)))
	dir := brokenFixture(t)
	args := []string{"build", "-trimpath", "-o", filepath.Join(t.TempDir(), "out"), "."}

	localCode, localErr := goWith(t, dir, t.TempDir(), args, "GOFLAGS="+toolexecFlags())
	remoteCode, remoteErr := goWith(t, dir, t.TempDir(), args, dispatchEnv(proxy.url, `^example\.com/fixture/greet$`)...)

	if localCode == 0 || remoteCode != localCode {
		t.Fatalf("exit codes: local %d, dispatched %d", localCode, remoteCode)
	}
	if remoteErr != localErr {
		t.Errorf("stderr differs\nlocal:\n%s\ndispatched:\n%s", localErr, remoteErr)
	}
	if n := strings.Count(remoteErr, "undefinedName"); n != 1 {
		t.Errorf("error reported %d times, want once (no local compile after the remote one)", n)
	}
	if _, statuses := proxy.snapshot(); len(statuses) != 1 || statuses[0] != "compile_error" {
		t.Errorf("want one compile_error from the executor, got %q", statuses)
	}
}

func standaloneBlobs(t *testing.T, cas *executor.CAS) *execserver.Blobs {
	t.Helper()
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	blobs, err := execserver.NewBlobs(nil, cas)
	if err != nil {
		t.Fatal(err)
	}
	return blobs
}

func TestDispatchFallsBackWhenQueueTimesOut(t *testing.T) {
	tools := execserver.NewToolchains()
	toolDir, err := exec.Command("go", "env", "GOTOOLDIR").Output()
	if err != nil {
		t.Fatal(err)
	}
	compile := filepath.Join(strings.TrimSpace(string(toolDir)), "compile")
	if runtime.GOOS == "windows" {
		compile += ".exe"
	}
	if err := tools.Register(compile); err != nil {
		t.Fatal(err)
	}
	cas, err := executor.OpenCAS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blobs := standaloneBlobs(t, cas)
	cpu := execserver.Resources{"cpu": 1}
	adm := execserver.NewAdmission(cpu)
	hold, err := adm.Acquire(t.Context(), cpu)
	if err != nil {
		t.Fatal(err)
	}
	defer hold()
	runner := execserver.NewRunner(blobs, tools, execserver.RunnerOptions{
		Root: t.TempDir(), Admission: adm, Demand: execserver.NewDemand(nil, cpu),
	})
	// A missing queue limit would hit this HTTP deadline first.
	handler := http.TimeoutHandler(execserver.NewHandler(runner, blobs, ""), 5*time.Second, "request timed out")
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	proxy := newExecProxy(t, srv.URL)
	env := append(dispatchEnv(proxy.url, "^example[.]com/fixture/greet$"),
		"GOBUILDD_DISPATCH_TIMEOUT=1m", "GOBUILDD_DISPATCH_QUEUE_TIMEOUT=10ms")
	args := []string{"build", "-trimpath", "-o", filepath.Join(t.TempDir(), "greet.a"), "./greet"}
	code, stderr := goWith(t, fixtureDir(), t.TempDir(), args, env...)
	if code != 0 {
		t.Fatalf("local fallback failed: exit %d\n%s", code, stderr)
	}
	if _, statuses := proxy.snapshot(); len(statuses) != 1 || statuses[0] != executor.StatusQueueTimeout {
		t.Fatalf("execute statuses %q, want one queue_timeout", statuses)
	}
}

func TestDispatchFallsBackWhenServerIsDown(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	args := []string{"build", "-trimpath", "-o", out, "."}
	code, stderr := goWith(t, fixtureDir(), t.TempDir(), args, dispatchEnv(closedURL(t), `^example\.com/fixture`)...)
	if code != 0 {
		t.Fatalf("build failed through fallback: exit %d\n%s", code, stderr)
	}
	if strings.Contains(strings.ToLower(stderr), "gobuildd") {
		t.Errorf("tool stderr mentions gobuildd:\n%s", stderr)
	}
}

func TestDispatchDoesNotUploadArchivesInHostGOCACHE(t *testing.T) {
	host := freshGOCACHE(t)
	// Warm the server's host GOCACHE with the same build, as gobuildd prog
	// uploads or a host go build would.
	plainGoBuild(t, host, filepath.Join(t.TempDir(), "out"), "-trimpath")

	proxy := newExecProxy(t, startExecutor(t, host))
	remote := buildWithGraph(t, fixtureDir(), dispatchEnv(proxy.url, `^example\.com/fixture$`)...)
	if len(remote.binary) == 0 {
		t.Fatal("no binary")
	}
	uploads, statuses := proxy.snapshot()
	if len(statuses) != 1 || statuses[0] != "" {
		t.Fatalf("want one successful remote compile, got %q", statuses)
	}
	// Only the main package's source and its rewritten importcfg are new;
	// greet's archive and the standard library are already in the host
	// GOCACHE.
	if uploads != 2 {
		t.Errorf("uploaded %d blobs, want 2 (main.go and importcfg)", uploads)
	}
}

func TestExecutorListsToolchainsAtStartup(t *testing.T) {
	_, log := runServe(t, freshGOCACHE(t),
		"GOBUILDD_EXEC=1", "GOBUILDD_EXEC_GOROOTS="+goroot(t), "GOBUILDD_EXEC_DIR="+t.TempDir())
	out, err := exec.Command("go", "env", "GOVERSION").Output()
	if err != nil {
		t.Fatal(err)
	}
	want := "executor toolchain compile version " + strings.TrimSpace(string(out))
	if !strings.Contains(log, want) {
		t.Errorf("startup log lacks %q:\n%s", want, log)
	}
}

func TestDispatchFallsBackWithoutMatchingToolchain(t *testing.T) {
	url, log := runServe(t, freshGOCACHE(t),
		"GOBUILDD_EXEC=1", "GOBUILDD_EXEC_DEFAULT_GOROOTS=0", "GOBUILDD_EXEC_GOROOTS=", "GOBUILDD_EXEC_DIR="+t.TempDir())
	if !strings.Contains(log, "found no toolchains") {
		t.Fatalf("startup log should warn about no toolchains:\n%s", log)
	}
	proxy := newExecProxy(t, url)
	out := filepath.Join(t.TempDir(), "out")
	code, stderr := goWith(t, fixtureDir(), t.TempDir(), []string{"build", "-trimpath", "-o", out, "."},
		dispatchEnv(proxy.url, `^example\.com/fixture`)...)
	if code != 0 {
		t.Fatalf("build failed: exit %d\n%s", code, stderr)
	}
	_, statuses := proxy.snapshot()
	if len(statuses) == 0 {
		t.Fatal("no compile reached the executor")
	}
	for _, s := range statuses {
		if s != "no_toolchain" {
			t.Errorf("status %q, want no_toolchain", s)
		}
	}
}
