package e2e_test

import (
	"context"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/cas"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/execrecord"
	"github.com/yanang007/gobuildd/internal/wire"
)

// tracedDispatch builds the fixture with tracing and dispatch to execURL,
// plus extra environment, and returns the gobuildd.dispatch attribute of
// each compile span by package.
func tracedDispatch(t *testing.T, execURL string, args []string, extra ...string) map[string]string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "trace.jsonl")
	traceEnv := []string{"GOBUILDD_TRACE_BASE_DIR=" + t.TempDir(), "GOBUILDD_TRACE_FILE=" + file}
	tp, _ := gobuilddTrace(t, traceEnv, "begin", "-n", "build")
	env := append(dispatchEnv(execURL, `^example\.com/fixture`), "GOBUILDD_TRACE=1", "TRACEPARENT="+tp, "TRACESTATE=",
		`GOBUILDD_SERIAL_PACKAGES=^example\.com/fixture/greet$`)
	env = append(append(env, traceEnv...), extra...)
	if code, stderr := goWith(t, fixtureDir(), t.TempDir(), args, env...); code != 0 {
		t.Fatalf("go %v: exit %d\n%s", args, code, stderr)
	}
	gobuilddTrace(t, append(traceEnv, "TRACEPARENT="+tp), "end", "--export")
	got := map[string]string{}
	for _, s := range readExported(t, file) {
		if s.Attrs["gobuildd.tool"] == "compile" {
			got[s.Attrs["gobuildd.package"]] = s.Attrs["gobuildd.dispatch"]
			if s.Attrs["gobuildd.package"] == "example.com/fixture/greet" {
				_, waited := s.Attrs["gobuildd.serial.wait_ms"]
				if waited != strings.HasPrefix(s.Attrs["gobuildd.dispatch"], "fallback:") {
					t.Errorf("only local fallbacks should enter the serial group: %v", s.Attrs)
				}
			}
		}
	}
	return got
}

func buildArgs(t *testing.T, flags ...string) []string {
	return append(append([]string{"build"}, flags...), "-o", filepath.Join(t.TempDir(), "out"), ".")
}

func TestDispatchSpanAttribute(t *testing.T) {
	version := clientCompileVersion(t)
	goVersion := strings.TrimPrefix(version, "compile version ")
	executor := startExecutor(t, freshGOCACHE(t))
	noToolchain, _ := runServe(t, freshGOCACHE(t),
		"GOBUILDD_EXEC=1", "GOBUILDD_EXEC_DEFAULT_GOROOTS=0", "GOBUILDD_EXEC_DIR="+t.TempDir())
	tooBig, _ := runServe(t, freshGOCACHE(t),
		"GOBUILDD_EXEC=1", "GOBUILDD_EXEC_GOROOTS="+goroot(t), "GOBUILDD_EXEC_DIR="+t.TempDir(),
		"GOBUILDD_EXEC_RESOURCES=cpu=2", `GOBUILDD_EXEC_DEMAND=^example\.com/fixture/greet$=>cpu=3`)

	cases := []struct {
		name, url string
		args      []string
		want      string // decision for example.com/fixture/greet
	}{
		{"remote", executor, buildArgs(t, "-trimpath"), "remote"},
		{"no toolchain", noToolchain, buildArgs(t, "-trimpath"), "fallback:no_toolchain:" + goVersion},
		{"rejected resources", tooBig, buildArgs(t, "-trimpath"), "fallback:rejected_resources"},
		{"server down", closedURL(t), buildArgs(t, "-trimpath"), "fallback:network"},
		{"unknown flag", executor, buildArgs(t, "-trimpath", "-gcflags=all=-B"), "fallback:unknown_flag:-B"},
		// go passes -trimpath for $WORK only, so the sources are outside it.
		{"no -trimpath", executor, buildArgs(t), "fallback:outside_trimpath"},
	}
	if runtime.GOOS != "windows" {
		cases = append(cases, struct {
			name, url string
			args      []string
			want      string
		}{"killed by a signal", startFakeExecutor(t, "kill"), buildArgs(t, "-trimpath"), "fallback:exec_failed"})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := tracedDispatch(t, c.url, c.args)
			if got["example.com/fixture/greet"] != c.want {
				t.Errorf("greet: gobuildd.dispatch = %q, want %q (all: %v)", got["example.com/fixture/greet"], c.want, got)
			}
			if d := got["fmt"]; d != "" && d != "local" {
				t.Errorf("fmt is not selected: gobuildd.dispatch = %q, want local", d)
			}
		})
	}
}

var dispatchStats = regexp.MustCompile(`dispatch=(\d+) fallback=(\d+)(\(\S+\))?`)

func TestStatsLineCountsDispatchDecisions(t *testing.T) {
	goVersion := strings.TrimPrefix(clientCompileVersion(t), "compile version ")
	noToolchain, _ := runServe(t, freshGOCACHE(t),
		"GOBUILDD_EXEC=1", "GOBUILDD_EXEC_DEFAULT_GOROOTS=0", "GOBUILDD_EXEC_DIR="+t.TempDir())
	for _, c := range []struct {
		name, url, want string
	}{
		{"remote", startExecutor(t, freshGOCACHE(t)), "dispatch=2 fallback=0"},
		{"fallback", noToolchain, "dispatch=0 fallback=2(no_toolchain:" + goVersion + ")"},
	} {
		t.Run(c.name, func(t *testing.T) {
			env := append(dispatchEnv(c.url, `^example\.com/fixture`),
				"GOCACHEPROG="+gobuilddBin+" prog", "GOBUILDD_DIR="+t.TempDir(), "GOBUILDD_SHARE=", "GOBUILDD_QUIET=")
			code, stderr := goWith(t, fixtureDir(), t.TempDir(), buildArgs(t, "-trimpath"), env...)
			if code != 0 {
				t.Fatalf("build: exit %d\n%s", code, stderr)
			}
			m := dispatchStats.FindString(stderr)
			if m != c.want {
				t.Errorf("stats line has %q, want %q\n%s", m, c.want, stderr)
			}
		})
	}
}

func TestExecutorMetrics(t *testing.T) {
	host := freshGOCACHE(t)
	plainGoBuild(t, host, filepath.Join(t.TempDir(), "out"), "-trimpath") // the std archives come from the host GOCACHE
	url, _ := runServe(t, host,
		"GOBUILDD_EXEC=1", "GOBUILDD_EXEC_GOROOTS="+goroot(t), "GOBUILDD_EXEC_DIR="+t.TempDir(),
		"GOBUILDD_METRICS_PULL=1", "GOBUILDD_EXEC_RESOURCES=cpu=4,mem=8",
		`GOBUILDD_EXEC_DEMAND=^example\.com/fixture$=>cpu=5`)
	tag := []string{"GOBUILDD_NODE_TAG=e2e/metrics"}
	args := buildArgs(t, "-trimpath")
	// greet runs remotely; the main package is rejected and falls back.
	if code, stderr := goWith(t, fixtureDir(), t.TempDir(), args, append(dispatchEnv(url, `^example\.com/fixture`), tag...)...); code != 0 {
		t.Fatalf("build: exit %d\n%s", code, stderr)
	}
	// A compile error.
	if code, _ := goWith(t, brokenFixture(t), t.TempDir(), args, append(dispatchEnv(url, `^example\.com/fixture/greet$`), tag...)...); code == 0 {
		t.Fatal("broken fixture built")
	}

	resp, err := http.Get(url + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	metrics := string(body)
	goVersion := strings.TrimPrefix(clientCompileVersion(t), "compile version ")
	// Prometheus sorts label names: go_version < goarch < goos.
	target := `go_version="` + goVersion + `",goarch="` + runtime.GOARCH + `",goos="` + runtime.GOOS + `"`
	for _, want := range []string{
		`gobuildd_exec_actions_total{` + target + `,node_tag="e2e/metrics",result="ok",tool="compile"} 1`,
		`gobuildd_exec_actions_total{` + target + `,node_tag="e2e/metrics",result="rejected_resources",tool="compile"} 1`,
		`gobuildd_exec_actions_total{` + target + `,node_tag="e2e/metrics",result="compile_error",tool="compile"} 1`,
		`gobuildd_exec_duration_seconds_count{go_version="` + goVersion + `",node_tag="e2e/metrics",phase="queue",tool="compile"}`,
		`gobuildd_exec_duration_seconds_count{go_version="` + goVersion + `",node_tag="e2e/metrics",phase="stage",tool="compile"}`,
		`gobuildd_exec_duration_seconds_count{go_version="` + goVersion + `",node_tag="e2e/metrics",phase="run",tool="compile"}`,
		`gobuildd_exec_input_bytes_total{node_tag="e2e/metrics",source="upload"}`,
		`gobuildd_exec_input_bytes_total{node_tag="e2e/metrics",source="cas"}`,
		`gobuildd_exec_input_bytes_total{node_tag="e2e/metrics",source="gocache"}`,
		`gobuildd_exec_resource_capacity{dimension="cpu"} 4`,
		`gobuildd_exec_resource_capacity{dimension="mem"} 8`,
		`gobuildd_exec_resource_in_use{dimension="cpu"} 0`,
		`gobuildd_exec_queue_length 0`,
	} {
		if !strings.Contains(metrics, want) {
			t.Errorf("metrics lack %s", want)
		}
	}
	if t.Failed() {
		for _, line := range strings.Split(metrics, "\n") {
			if strings.HasPrefix(line, "gobuildd_exec") && !strings.Contains(line, "_bucket") {
				t.Log(line)
			}
		}
	}
}

func TestRecordedActionReplaysOnAnEmptyServer(t *testing.T) {
	dir := t.TempDir()
	env := dispatchEnv(startExecutor(t, freshGOCACHE(t)), `^example\.com/fixture`)
	env = append(env, "GOBUILDD_EXEC_DEBUG_RECORD="+dir)
	if code, stderr := goWith(t, fixtureDir(), t.TempDir(), buildArgs(t, "-trimpath"), env...); code != 0 {
		t.Fatalf("build: exit %d\n%s", code, stderr)
	}
	recs, err := execrecord.Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 2 {
		t.Fatalf("recorded %d actions, want 2", len(recs))
	}

	// A fresh server: empty scratch CAS and an empty host GOCACHE.
	empty := startExecutor(t, freshGOCACHE(t))
	client := remote.New(empty, "", nil)
	for _, rec := range recs {
		got, err := execrecord.Replay(context.Background(), client, dir, rec)
		if err != nil {
			t.Fatalf("replay %s: %v", rec.Action.Package, err)
		}
		if got.Status != rec.Result.Status || !sameOutputs(got, rec.Result) {
			t.Errorf("replay %s: got %+v, recorded %+v", rec.Action.Package, got, rec.Result)
		}
	}
}

func sameOutputs(a, b execrecord.Result) bool {
	if len(a.Outputs) != len(b.Outputs) {
		return false
	}
	for i := range a.Outputs {
		if a.Outputs[i] != b.Outputs[i] {
			return false
		}
	}
	return true
}

func TestRecordingFailureGoesToTheWarningsLog(t *testing.T) {
	notADir := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(notADir, []byte("x"), 0o666); err != nil {
		t.Fatal(err)
	}
	session := t.TempDir()
	env := append(dispatchEnv(startExecutor(t, freshGOCACHE(t)), `^example\.com/fixture/greet$`),
		"GOBUILDD_EXEC_DEBUG_RECORD="+notADir, "GOBUILDD_TRACE_SESSION_DIR="+session)
	code, stderr := goWith(t, fixtureDir(), t.TempDir(), buildArgs(t, "-trimpath"), env...)
	if code != 0 {
		t.Fatalf("build: exit %d\n%s", code, stderr)
	}
	if strings.Contains(strings.ToLower(stderr), "gobuildd") {
		t.Errorf("recording failure reached the tool's stderr:\n%s", stderr)
	}
	warnings, err := os.ReadFile(filepath.Join(session, "warnings.log"))
	if err != nil || !strings.Contains(string(warnings), "record action") {
		t.Errorf("warnings.log should name the recording failure: %q, %v", warnings, err)
	}
}

func TestExecutorCountsUploadAndStagingBytesOnceByNode(t *testing.T) {
	host := freshGOCACHE(t)
	local, err := disk.New(host)
	if err != nil {
		t.Fatal(err)
	}
	const cached, uploaded = "package p\n", "package p\nvar X int\n"
	p, q := executor.ComputeDigest([]byte(cached)), executor.ComputeDigest([]byte(uploaded))
	if err := cas.NewCacheAdapter(local).Put(t.Context(), p, int64(len(cached)), strings.NewReader(cached), cas.CacheArtifact); err != nil {
		t.Fatal(err)
	}
	url, _ := runServe(t, host, "GOBUILDD_EXEC=1", "GOBUILDD_EXEC_GOROOTS="+goroot(t), "GOBUILDD_EXEC_DIR="+t.TempDir(), "GOBUILDD_METRICS_PULL=1")
	client := func(tag string) *remote.Client {
		return remote.New(url, "", &http.Client{Transport: wire.NodeTagTransport(tag, nil)})
	}
	for range 2 {
		if err := client("sender").Upload(t.Context(), q, int64(len(uploaded)), strings.NewReader(uploaded)); err != nil {
			t.Fatal(err)
		}
	}
	res, err := client("builder").Execute(t.Context(), executor.Action{
		Command:   []string{"-pack", "-p", "p", "-o", "out.a", "p.go", "q.go"},
		Toolchain: clientCompileVersion(t),
		Platform:  map[string]string{executor.PropTool: executor.ToolCompile},
		Inputs:    []executor.File{{Path: "p.go", Digest: p, Size: int64(len(cached))}, {Path: "q.go", Digest: q, Size: int64(len(uploaded))}},
		Outputs:   []string{"out.a"},
	})
	if err != nil || res.Status != "" {
		t.Fatalf("execute: %s %s, %v", res.Status, res.Stderr, err)
	}
	resp, err := http.Get(url + "/metrics")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`gobuildd_exec_input_bytes_total{node_tag="sender",source="upload"} 40`,
		`gobuildd_exec_input_bytes_total{node_tag="builder",source="cas"} 20`,
		`gobuildd_exec_input_bytes_total{node_tag="builder",source="gocache"} 10`,
	} {
		if !strings.Contains(string(data), want+"\n") {
			t.Errorf("metrics lack %s", want)
		}
	}
}
