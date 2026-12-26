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

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/wire"
)

func TestNoToolchainWarnsOncePerVersionWithNodeTag(t *testing.T) {
	store := testStore(t)
	runner := execserver.NewRunner(store, execserver.NewToolchains(), execserver.RunnerOptions{Root: t.TempDir()})
	var logs bytes.Buffer
	h := execserver.NewHandler(runner, "", execserver.WithLogger(log.New(&logs, "", 0)))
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

func TestUploadRequiresKnownSize(t *testing.T) {
	runner := execserver.NewRunner(testStore(t), execserver.NewToolchains(), execserver.RunnerOptions{})
	h := execserver.NewHandler(runner, "")
	data := []byte("input")
	path := "/exec/blob/" + executor.EncodeDigest(executor.ComputeDigest(data))
	req := httptest.NewRequest(http.MethodPut, path, bytes.NewReader(data))
	req.ContentLength = -1
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusLengthRequired {
		t.Fatalf("unknown length: got %d, want 411", w.Code)
	}
}

func TestUploadVerifiesContentEvenOnCacheHit(t *testing.T) {
	runner := execserver.NewRunner(testStore(t), execserver.NewToolchains(), execserver.RunnerOptions{})
	h := execserver.NewHandler(runner, "")
	for _, tt := range []struct {
		digestOf, body string
		length         int64
		want           int
	}{
		{"", "", 0, http.StatusOK},
		{"input", "input", 4, http.StatusBadRequest},
		{"input", "input", 6, http.StatusBadRequest},
		{"input", "wrong", 5, http.StatusBadRequest},
		{"input", "input", 5, http.StatusOK},
		{"input", "input", 5, http.StatusOK},
		{"input", "wrong", 5, http.StatusBadRequest},
	} {
		path := "/exec/blob/" + executor.EncodeDigest(executor.ComputeDigest([]byte(tt.digestOf)))
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(tt.body))
		req.ContentLength = tt.length
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tt.want {
			t.Errorf("body %q length %d for %q: got %d, want %d", tt.body, tt.length, tt.digestOf, w.Code, tt.want)
		}
	}
}
