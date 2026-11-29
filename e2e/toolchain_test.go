package e2e_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/native"
)

func TestDispatchFallsBackForUnregisteredCompiler(t *testing.T) {
	handler, err := native.New(freshGOCACHE(t), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var fallbacks atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/exec/execute" {
			handler.ServeHTTP(w, r)
			return
		}
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, r)
		var result executor.Result
		if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Status != executor.NoToolchain || !result.Fallback {
			t.Errorf("executor response: %s, %v", response.Body, err)
		} else {
			fallbacks.Add(1)
		}
		w.WriteHeader(response.Code)
		w.Write(response.Body.Bytes())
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
	if code != 0 || fallbacks.Load() != 1 {
		t.Fatalf("go build exit %d after %d no_toolchain responses: %s", code, fallbacks.Load(), stderr)
	}
	if fi, err := os.Stat(out); err != nil || fi.Size() == 0 {
		t.Fatalf("local archive: %v, %v", fi, err)
	}
}
