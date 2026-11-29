package native_test

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/native"
	"github.com/yanang007/gobuildd/internal/wire"
)

func TestServerCASAndToolSelection(t *testing.T) {
	h, err := native.New(t.TempDir(), filepath.Join(t.TempDir(), "scratch"), []string{runtime.GOROOT()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := remote.New(srv.URL, srv.Client())
	ctx := context.Background()
	d := executor.Digest{Hash: "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad", Size: 3}
	missing, err := c.FindMissing(ctx, []executor.Digest{d})
	if err != nil || len(missing) != 1 || missing[0] != d {
		t.Fatal(missing, err)
	}
	if err := c.Upload(ctx, d, bytes.NewBufferString("abc")); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := c.Download(ctx, d, &out); err != nil || out.String() != "abc" {
		t.Fatal(out.String(), err)
	}
	missing, err = c.FindMissing(ctx, []executor.Digest{d})
	if err != nil || len(missing) != 0 {
		t.Fatal(missing, err)
	}
	for _, tool := range []string{"asm", "compile"} {
		a := executor.Action{Platform: map[string]string{executor.Tool: tool, executor.Version: "compile version go1.25.999", executor.Target: runtime.GOOS + "/" + runtime.GOARCH}, Command: executor.Command{Environment: map[string]string{"GOOS": runtime.GOOS, "GOARCH": runtime.GOARCH}}}
		res, err := c.Execute(ctx, a)
		if err != nil || res.Status != executor.NoToolchain || !res.Fallback {
			t.Fatal(res, err)
		}
	}
}

func TestMissingToolchainWarnsNodeWhichVersionToInstall(t *testing.T) {
	h, err := native.New(t.TempDir(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	const version = "compile version go1.25.999"
	action := executor.Action{Platform: map[string]string{executor.Tool: "compile", executor.Version: version, executor.Target: "linux/amd64"}, Command: executor.Command{Environment: map[string]string{"GOOS": "linux", "GOARCH": "amd64"}}}
	body, err := json.Marshal(executor.ExecuteRequest{Action: action})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/exec/execute", bytes.NewReader(body))
	request.Header.Set(wire.HeaderNodeTag, "worker-17")
	var lines bytes.Buffer
	original := log.Writer()
	log.SetOutput(&lines)
	defer log.SetOutput(original)
	response := httptest.NewRecorder()
	h.ServeHTTP(response, request)
	var result executor.Result
	if err := json.Unmarshal(response.Body.Bytes(), &result); err != nil || result.Status != executor.NoToolchain || !result.Fallback {
		t.Fatalf("response %s, %v", response.Body, err)
	}
	if strings.Count(strings.TrimSpace(lines.String()), "\n") != 0 || !strings.Contains(lines.String(), "WARNING") || !strings.Contains(lines.String(), "node_tag=worker-17") || !strings.Contains(lines.String(), "install") || !strings.Contains(lines.String(), version) {
		t.Errorf("warning: %q", lines.String())
	}
}
