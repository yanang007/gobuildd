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
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
)

func TestDispatchFallsBackForUnregisteredCompiler(t *testing.T) {
	base, _ := runServe(t, freshGOCACHE(t), "GOBUILDD_EXECUTOR=1", "GOBUILDD_METRICS_PULL=1", "GOBUILDD_EXEC_DIR="+t.TempDir())
	target, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	proxy := httputil.NewSingleHostReverseProxy(target)
	// Request a compiler version absent from every real server installation.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/exec/execute" {
			var req executor.ExecuteRequest
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
				return
			}
			req.Action.Platform[executor.Version] = "compile version go1.25.999"
			data, err := json.Marshal(req)
			if err != nil {
				t.Error(err)
				return
			}
			r.Body.Close()
			r.Body = io.NopCloser(bytes.NewReader(data))
			r.ContentLength = int64(len(data))
		}
		proxy.ServeHTTP(w, r)
	}))
	defer srv.Close()
	dir := t.TempDir()
	for name, body := range map[string]string{"go.mod": "module example.org/small\n\ngo 1.25\n", "small.go": "package small\nconst Answer = 42\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(dir, "small.a")
	code, stderr := goWith(t, dir, t.TempDir(), []string{"build", "-trimpath", "-o", out, "."}, "GOFLAGS="+toolexecFlags(), "GOBUILDD_EXEC_URL="+srv.URL, "GOBUILDD_DISPATCH_PACKAGES=^example[.]org/small$")
	if code != 0 || !strings.Contains(executorMetrics(t, base), `result="no_toolchain",tool="compile"} 1`) {
		t.Fatalf("go build exit %d, expected one no_toolchain response: %s", code, stderr)
	}
	if fi, err := os.Stat(out); err != nil || fi.Size() == 0 {
		t.Fatalf("local archive: %v, %v", fi, err)
	}
}
