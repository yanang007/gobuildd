package execserver_test

import (
	"bytes"
	"context"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/wire"
)

func TestInvalidExecuteRequestsRecordOnlyTheAttempt(t *testing.T) {
	record := tracetest.NewSpanRecorder()
	provider := trace.NewTracerProvider(trace.WithSpanProcessor(record), trace.WithSampler(trace.AlwaysSample()))
	handler := execserver.NewHandler(nil, nil, "token", execserver.WithTracer(provider.Tracer("test")))
	for i, tc := range []struct{ body, name string }{
		{`{`, "remote compile"},
		{`{"platform":{"gobuildd.tool":"asm","gobuildd.package":"example.com/pkg"}}`, "remote compile example.com/pkg"},
		{`{"platform":{"gobuildd.tool":"compile","gobuildd.package":"example.com/pkg"},"inputs":[{"digest":"bad"}]}`, "remote compile example.com/pkg"},
	} {
		req := httptest.NewRequest(http.MethodPost, "/exec/execute", strings.NewReader(tc.body))
		req.Header.Set("Authorization", "Bearer token")
		req.Header.Set("traceparent", "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01")
		resp := httptest.NewRecorder()
		handler.ServeHTTP(resp, req)
		spans := record.Ended()
		if resp.Code != http.StatusBadRequest || len(spans) != i+1 {
			t.Fatalf("request %s: HTTP %d, %d ended spans", tc.body, resp.Code, len(spans))
		}
		s := spans[i]
		if s.Name() != tc.name || s.Parent().SpanID().String() != "00f067aa0ba902b7" {
			t.Errorf("name %q, parent %v", s.Name(), s.Parent())
		}
		var result string
		for _, a := range s.Attributes() {
			if a.Key == "gobuildd.exec.result" {
				result = a.Value.AsString()
			}
			if strings.HasSuffix(string(a.Key), "_ns") {
				t.Errorf("invalid request recorded phase %q", a.Key)
			}
		}
		if result != "invalid_request" {
			t.Errorf("request %s: result %q", tc.body, result)
		}
	}
}

func TestNoToolchainWarnsOncePerVersionWithNodeTag(t *testing.T) {
	cas, err := executor.OpenCAS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blobs := execserver.NewBlobs(nil, cas)
	runner := execserver.NewRunner(blobs, execserver.NewToolchains(), execserver.RunnerOptions{Root: t.TempDir()})
	var logs bytes.Buffer
	h := execserver.NewHandler(runner, blobs, "", execserver.WithLogger(log.New(&logs, "", 0)))
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	hc := &http.Client{Transport: wire.NodeTagTransport("ci-linux/big", nil)}
	client := remote.New(srv.URL, "", hc)

	action := executor.Action{
		Command:   []string{"-o", "out/_pkg_.a", "p.go"},
		Outputs:   []string{"out/_pkg_.a"},
		Toolchain: "compile version go1.99.1",
		Platform:  map[string]string{executor.PropTool: executor.ToolCompile},
	}
	for range 2 {
		res, err := client.Execute(context.Background(), action)
		if err != nil {
			t.Fatal(err)
		}
		if res.Status != executor.StatusNoToolchain || !res.Fallback {
			t.Fatalf("got %q fallback %v, want no_toolchain with fallback", res.Status, res.Fallback)
		}
	}
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	if len(lines) != 1 {
		t.Fatalf("want one warning line, got %d:\n%s", len(lines), logs.String())
	}
	for _, want := range []string{"go1.99.1", "node_tag=ci-linux/big", "install"} {
		if !strings.Contains(lines[0], want) {
			t.Errorf("warning %q lacks %q", lines[0], want)
		}
	}
}

func TestCleanActionsRemovesLeftovers(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"action-1/src/0", "action-2"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o777); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "action-1", "src", "0", "a.go"), []byte("x"), 0o666); err != nil {
		t.Fatal(err)
	}
	n, err := execserver.CleanActions(root)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Errorf("removed %d, want 2", n)
	}
	if entries, _ := os.ReadDir(root); len(entries) != 0 {
		t.Errorf("left %d entries", len(entries))
	}
}

func TestGoVersionLabel(t *testing.T) {
	for in, want := range map[string]string{
		"compile version go1.25.12":                            "go1.25.12",
		"compile version go1.26.0 X:jsonv2,greenteagc":         "go1.26.0 X:jsonv2,greenteagc",
		"compile version devel go1.27-abc +x":                  "invalid",
		"compile version go1.25.12" + strings.Repeat("x", 100): "invalid",
		"rm -rf /": "invalid",
	} {
		if got := executor.GoVersion(in); got != want {
			t.Errorf("GoVersion(%q) = %q, want %q", in, got, want)
		}
	}
}
