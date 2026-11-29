package native_test

import (
	"bytes"
	"context"
	"net/http/httptest"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/native"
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
