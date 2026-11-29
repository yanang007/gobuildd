package server_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/yanang007/gobuildd/executor"
	execremote "github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/native"
	"github.com/yanang007/gobuildd/internal/server"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

func TestExecutorMetrics(t *testing.T) {
	reg := prometheus.NewRegistry()
	host := t.TempDir()
	const holdVersion = "compile version go1.25.888"
	holdRoot := blockingCompiler(t, holdVersion)
	h, err := native.New(host, t.TempDir(), []string{runtime.GOROOT(), holdRoot}, native.WithMetrics(reg), native.WithAdmission("cpu=2,mem=4", "cpu=1,mem=3", ""))
	if err != nil {
		t.Fatal(err)
	}
	gateway, pushes := fakeGateway(t, http.StatusOK)
	api, stop := server.StartMetrics(server.MetricsConfig{Registry: reg, Pull: true, Pushgateway: gateway.URL, PushInterval: time.Hour, Instance: "executor"}, h)
	defer stop()
	srv := httptest.NewServer(api)
	defer srv.Close()
	c := execremote.New(srv.URL, &http.Client{Transport: headerRT{wire.HeaderNodeTag, "worker-1"}})
	a := executor.Action{
		Platform: map[string]string{executor.Tool: "compile", executor.Version: "compile version go1.25.999", executor.Target: "linux/amd64"},
		Command:  executor.Command{Environment: map[string]string{"GOOS": "linux", "GOARCH": "amd64"}},
	}
	for _, probe := range []string{"go1.25.999", "go1.25.999 X:boringcrypto", "go1.bad", "go1.2." + strings.Repeat("9", 64), "go1.25.999-custom"} {
		a.Platform[executor.Version] = "compile version " + probe
		res, err := c.Execute(t.Context(), a)
		if err != nil || res.Status != executor.NoToolchain {
			t.Fatalf("execute: %+v, %v", res, err)
		}
	}
	probe, err := exec.Command("go", "tool", "compile", "-V=full").Output()
	if err != nil {
		t.Fatal(err)
	}
	a.Platform[executor.Version] = strings.TrimSpace(string(probe))
	a.Command.Arguments = []string{"-o", "out/pkg.a", "-trimpath", "${INPUT_ROOT}=>p", "-importcfg", "cfg/importcfg", "src/0/p.go"}
	a.Outputs = []string{"out/pkg.a"}
	const config = "#\n"
	cacheDir, err := gocache.Open(host)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(config))
	if err := cacheDir.Put(actionID("cfg"), sum[:], int64(len(config)), strings.NewReader(config)); err != nil {
		t.Fatal(err)
	}
	a.Inputs = map[string]executor.Digest{"cfg/importcfg": {Hash: sumHex(config), Size: int64(len(config))}}
	for _, tc := range []struct{ source, status string }{
		{"package p\n", executor.OK},
		{"package p\nvar x = y\n", executor.CompileError},
	} {
		d := executor.Digest{Hash: sumHex(tc.source), Size: int64(len(tc.source))}
		if err := c.Upload(t.Context(), d, strings.NewReader(tc.source)); err != nil {
			t.Fatal(err)
		}
		a.Inputs["src/0/p.go"] = d
		res, err := c.Execute(t.Context(), a)
		if err != nil || res.Status != tc.status {
			t.Fatalf("execute: %+v, %v", res, err)
		}
		if tc.status == executor.OK {
			// The second dispatch reuses both inputs without another upload.
			res, err := c.Execute(t.Context(), a)
			if err != nil || res.Status != executor.OK {
				t.Fatalf("repeat dispatch: %+v, %v", res, err)
			}
		}
	}
	_, body := do(t, "GET", srv.URL+"/metrics", nil, "")
	release := strings.Fields(string(probe))[2]
	want := []string{
		`gobuildd_exec_actions_total{go_version="go1.25.999",goarch="amd64",goos="linux",node_tag="worker-1",result="no_toolchain",tool="compile"} 2`,
		`gobuildd_exec_actions_total{go_version="invalid",goarch="amd64",goos="linux",node_tag="worker-1",result="no_toolchain",tool="compile"} 3`,
		fmt.Sprintf(`gobuildd_exec_actions_total{go_version="%s",goarch="amd64",goos="linux",node_tag="worker-1",result="ok",tool="compile"} 2`, release),
		fmt.Sprintf(`gobuildd_exec_actions_total{go_version="%s",goarch="amd64",goos="linux",node_tag="worker-1",result="compile_error",tool="compile"} 1`, release),
		`gobuildd_exec_input_bytes_total{node_tag="worker-1",source="gocache"} 6`,
		`gobuildd_exec_input_bytes_total{node_tag="worker-1",source="cas"} 40`,
		`gobuildd_exec_input_bytes_total{node_tag="worker-1",source="upload"} 30`,
		`gobuildd_exec_resource_capacity{dimension="cpu",node_tag=""} 2`,
		`gobuildd_exec_resource_capacity{dimension="mem",node_tag=""} 4`,
		`gobuildd_exec_resource_in_use{dimension="cpu",node_tag=""} 0`,
		`gobuildd_exec_resource_in_use{dimension="mem",node_tag=""} 0`,
		`gobuildd_exec_queue_length{node_tag=""} 0`,
	}
	for _, phase := range []string{"queue", "stage", "run"} {
		want = append(want, fmt.Sprintf(`gobuildd_exec_duration_seconds_count{go_version="%s",node_tag="worker-1",phase="%s",tool="compile"} 3`, release, phase))
	}
	assertMetricLines(t, body, want)

	// Hold an admitted compile and queue a request from a second node.
	a.Platform[executor.Version] = holdVersion
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go c.Execute(ctx, a)
	waitForResources(t, h, 3, 0)
	queued := execremote.New(srv.URL, &http.Client{Transport: headerRT{wire.HeaderNodeTag, "worker-2"}})
	go queued.Execute(ctx, a)
	waitForResources(t, h, 3, 1)
	_, body = do(t, "GET", srv.URL+"/metrics", nil, "")
	assertMetricLines(t, body, []string{
		`gobuildd_exec_resource_in_use{dimension="cpu",node_tag="worker-1"} 1`,
		`gobuildd_exec_resource_in_use{dimension="mem",node_tag="worker-1"} 3`,
		`gobuildd_exec_queue_length{node_tag="worker-2"} 1`,
	})
	cancel()
	waitForResources(t, h, 0, 0)
	stop()
	pushed := drain(t, pushes)
	assertContains(t, pushed.body, []string{"gobuildd_exec_actions_total", "gobuildd_exec_duration_seconds", "gobuildd_exec_input_bytes_total", "gobuildd_exec_resource_capacity", "gobuildd_exec_resource_in_use", "gobuildd_exec_queue_length"})
}

func assertMetricLines(t *testing.T, body string, want []string) {
	t.Helper()
	for _, line := range want {
		if !strings.Contains(body, "\n"+line+"\n") {
			t.Errorf("missing metric line %s", line)
		}
	}
}

func waitForResources(t *testing.T, h *native.Handler, mem int64, queued int) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		s := h.Resources()
		if s.InUse["mem"] == mem && s.Queued == queued {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("resources = %+v, want mem=%d queued=%d", s, mem, queued)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func blockingCompiler(t *testing.T, version string) string {
	t.Helper()
	root := t.TempDir()
	dir := filepath.Join(root, "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	name := "compile"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", filepath.Join(dir, name), "../../e2e/testdata/blockcompile").CombinedOutput(); err != nil {
		t.Fatalf("build fixture compiler: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "version"), []byte(version), 0600); err != nil {
		t.Fatal(err)
	}
	return root
}
