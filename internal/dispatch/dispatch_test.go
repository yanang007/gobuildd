package dispatch_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

func TestCompileErrorAfterMissingInputRetry(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "x.go")
	cfg := filepath.Join(root, "importcfg")
	if err := os.WriteFile(src, []byte("package x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, nil, 0600); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(runtime.GOROOT(), "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH, "compile")
	if runtime.GOOS == "windows" {
		binary += ".exe"
	}
	if _, err := exec.LookPath(binary); err != nil {
		t.Fatal(err)
	}
	var execs, uploads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/exec/find-missing":
			io.WriteString(w, `{"missing":[]}`)
		case r.URL.Path == "/exec/execute":
			var req struct {
				Action struct{ Inputs map[string]json.RawMessage }
			}
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
			if execs.Add(1) == 1 {
				json.NewEncoder(w).Encode(map[string]any{"status": "missing_inputs", "fallback": true, "missing": []json.RawMessage{req.Action.Inputs["src/0/x.go"]}})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"status": "compile_error", "exitCode": 2, "fallback": false, "stdout": []byte("src/0/x.go:1: syntax error\n"), "stderr": []byte("detail\n\tsrc\\0\\x.go:7: previous declaration\n")})
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/exec/blobs/"):
			uploads.Add(1)
			data, _ := io.ReadAll(r.Body)
			if string(data) != "package x" {
				t.Errorf("upload %q", data)
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL)
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ev := toolexec.Parse([]string{binary, "-importcfg", cfg, "-o", filepath.Join(root, "x.a"), "-trimpath", root + "=>example.org/x", src}, "example.org/x")
	var stdout, stderr bytes.Buffer
	code, err := dispatch.Try(context.Background(), ev, []string{"GOBUILDD_URL=" + srv.URL}, &stdout, &stderr)
	if err != nil || code != 2 || execs.Load() != 2 || uploads.Load() != 1 || stdout.String() != src+":1: syntax error\n" || stderr.String() != "detail\n\t"+src+":7: previous declaration\n" {
		t.Fatalf("code %d error %v, requests %d/%d, output %q %q", code, err, execs.Load(), uploads.Load(), stdout.String(), stderr.String())
	}
}
