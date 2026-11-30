package e2e_test

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// fakeGOROOT builds the fake compile into a GOROOT layout for this host and
// sets its mode (see executor/execserver/testdata/fakecompile).
func fakeGOROOT(t *testing.T, mode string) string {
	t.Helper()
	root := t.TempDir()
	tools := filepath.Join(root, "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH)
	compile := filepath.Join(tools, "compile")
	if runtime.GOOS == "windows" {
		compile += ".exe"
	}
	build := exec.Command("go", "build", "-o", compile, "../executor/execserver/testdata/fakecompile")
	build.Env = append(os.Environ(), "GOFLAGS=", "GOWORK=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build fake compile: %v\n%s", err, out)
	}
	if err := os.WriteFile(compile+".mode", []byte(mode), 0o666); err != nil {
		t.Fatal(err)
	}
	return root
}

// clientCompileVersion is what the client's compile prints for -V=full.
func clientCompileVersion(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("go", "tool", "compile", "-V=full").Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// startFakeExecutor runs an executor whose only toolchain is the fake
// compile in mode, registered under the client's -V=full.
func startFakeExecutor(t *testing.T, mode string) string {
	t.Helper()
	url, _ := runServe(t, freshGOCACHE(t),
		"GOBUILDD_EXEC=1",
		"GOBUILDD_EXEC_DEFAULT_GOROOTS=0",
		"GOBUILDD_EXEC_GOROOTS="+fakeGOROOT(t, mode),
		"GOBUILDD_EXEC_DIR="+t.TempDir(),
		"GOBUILDD_EXEC_RESOURCES=cpu=4",
		"FAKECOMPILE_VERSION="+clientCompileVersion(t),
	)
	return url
}

type execStatus struct {
	InUse   map[string]int64
	Queue   int
	Actions int
}

func getStatus(t *testing.T, url string) execStatus {
	t.Helper()
	resp, err := http.Get(url + "/exec/status")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var st execStatus
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

func waitStatus(t *testing.T, url, what string, ok func(execStatus) bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		st := getStatus(t, url)
		if ok(st) {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("server never reached %s: %+v", what, st)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestKillingGoDuringDispatchFreesTheServer(t *testing.T) {
	url := startFakeExecutor(t, "sleep")
	cmd := exec.Command("go", "build", "-trimpath", "-o", filepath.Join(t.TempDir(), "out"), ".")
	cmd.Dir = fixtureDir()
	cmd.Env = append(os.Environ(), append([]string{"GOCACHE=" + t.TempDir(), "GOCACHEPROG=", "GOWORK=off", "GOBUILDD_TRACE="},
		dispatchEnv(url, `^example\.com/fixture/greet$`)...)...)
	if err := startTree(cmd); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); close(done) }()

	waitStatus(t, url, "a running compile", func(st execStatus) bool { return st.InUse["cpu"] > 0 && st.Actions == 1 })
	if err := killTree(cmd); err != nil {
		t.Fatalf("kill go: %v", err)
	}
	<-done
	waitStatus(t, url, "no resources in use and no action directory", func(st execStatus) bool {
		return st.InUse["cpu"] == 0 && st.Queue == 0 && st.Actions == 0
	})
}

func TestSignalKilledRemoteCompileFallsBackToLocal(t *testing.T) {
	mode := "kill"
	if runtime.GOOS == "windows" {
		mode = "crash" // no signals: a killed or crashed compile exits without output
	}
	proxy := newExecProxy(t, startFakeExecutor(t, mode))
	local := buildWithGraph(t, fixtureDir(), "GOFLAGS="+toolexecFlags())
	remote := buildWithGraph(t, fixtureDir(), dispatchEnv(proxy.url, `^example\.com/fixture/greet$`)...)
	if _, statuses := proxy.snapshot(); len(statuses) != 1 || statuses[0] != "exec_failed" {
		t.Fatalf("want one exec_failed, got %q", statuses)
	}
	if string(local.binary) != string(remote.binary) {
		t.Error("the local fallback compile should give the local output")
	}
}
