package dispatch_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

func TestRecordingFailurePreservesCompilerDiagnostic(t *testing.T) {
	root, records := t.TempDir(), t.TempDir()
	src, cfg := filepath.Join(root, "x.go"), filepath.Join(root, "importcfg")
	if err := os.WriteFile(src, []byte("package x"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, nil, 0600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/exec/find-missing" {
			json.NewEncoder(w).Encode(executor.FindMissingResponse{})
			return
		}
		// Input was available at preparation time and already existed on the
		// server. Losing the local file now only prevents debug recording.
		if err := os.Remove(src); err != nil {
			t.Error(err)
		}
		json.NewEncoder(w).Encode(executor.Result{Status: executor.CompileError, ExitCode: 2, Stderr: []byte("compile diagnostic\n")})
	}))
	defer srv.Close()
	tool := filepath.Join(runtime.GOROOT(), "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH, "compile")
	if runtime.GOOS == "windows" {
		tool += ".exe"
	}
	ev := toolexec.Parse([]string{tool, "-o", filepath.Join(root, "x.a"), "-importcfg", cfg, "-trimpath", root + "=>example.org/x", src}, "example.org/x")
	var stdout, stderr bytes.Buffer
	code, err := dispatch.Try(t.Context(), ev, []string{"GOBUILDD_URL=" + srv.URL, "GOBUILDD_EXEC_DEBUG_RECORD=" + records}, &stdout, &stderr)
	if err != nil || code != 2 || stdout.Len() != 0 || stderr.String() != "compile diagnostic\n" {
		t.Fatalf("exit %d, err %v, stdout %q, stderr %q", code, err, stdout.String(), stderr.String())
	}
	files, err := os.ReadDir(records)
	if err != nil || len(files) != 1 || files[0].Name() != "warnings.log" {
		t.Fatalf("recording directory: %v, %v", files, err)
	}
	warning, err := os.ReadFile(filepath.Join(records, "warnings.log"))
	if err != nil || !bytes.Contains(warning, []byte("example.org/x")) {
		t.Fatalf("recording warning: %q, %v", warning, err)
	}
}
