package remote_test

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/executor/remote"
)

const token = "s3cret"

type fixture struct {
	client  *remote.Client
	url     string
	version string
	cache   *disk.Cache
	cas     *executor.CAS
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	out, err := exec.Command("go", "env", "GOTOOLDIR").Output()
	if err != nil {
		t.Skipf("go env GOTOOLDIR: %v", err)
	}
	compile := filepath.Join(strings.TrimSpace(string(out)), "compile")
	if runtime.GOOS == "windows" {
		compile += ".exe"
	}
	tools := execserver.NewToolchains()
	if err := tools.Register(compile); err != nil {
		t.Fatal(err)
	}
	var version string
	for k := range tools.Keys() {
		version = k
	}
	cas, err := executor.OpenCAS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cache, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blobs := execserver.NewBlobs(cache, cas)
	runner := execserver.NewRunner(blobs, tools, execserver.RunnerOptions{Root: t.TempDir()})
	srv := httptest.NewServer(execserver.NewHandler(runner, blobs, token))
	t.Cleanup(srv.Close)
	return fixture{client: remote.New(srv.URL, token, nil), url: srv.URL, version: version, cache: cache, cas: cas}
}

func compileAction(version string, inputs []executor.File) executor.Action {
	return executor.Action{
		Command: []string{
			"-o", "_pkg_.a", "-trimpath", executor.InputRootPlaceholder + "=>p", "-p", "p",
			"-importcfg", "importcfg", "-pack", "p.go",
		},
		Inputs:    inputs,
		Outputs:   []string{"_pkg_.a"},
		Toolchain: version,
		Platform:  map[string]string{executor.PropTool: executor.ToolCompile},
	}
}

func TestMissingUploadExecuteDownload(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	src := []byte("package p\n\nvar X = 1\n")
	imp := []byte("# import config\n")
	inputs := []executor.File{
		{Path: "p.go", Digest: executor.ComputeDigest(src), Size: int64(len(src))},
		{Path: "importcfg", Digest: executor.ComputeDigest(imp), Size: int64(len(imp))},
	}

	missing, err := f.client.Missing(ctx, []executor.Digest{inputs[0].Digest, inputs[1].Digest})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 2 {
		t.Fatalf("missing = %d, want 2", len(missing))
	}
	for i, body := range [][]byte{src, imp} {
		if err := f.client.Upload(ctx, inputs[i].Digest, bytes.NewReader(body)); err != nil {
			t.Fatal(err)
		}
	}
	if missing, _ := f.client.Missing(ctx, []executor.Digest{inputs[0].Digest}); len(missing) != 0 {
		t.Fatalf("after upload, missing = %d, want 0", len(missing))
	}

	res, err := f.client.Execute(ctx, compileAction(f.version, inputs))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != "" || res.ExitCode != 0 {
		t.Fatalf("status %q exit %d stderr %s", res.Status, res.ExitCode, res.Stderr)
	}
	if len(res.Outputs["_pkg_.a"]) == 0 {
		t.Fatal("no archive downloaded")
	}
}

func TestUploadRejectsWrongDigest(t *testing.T) {
	f := newFixture(t)
	dg := executor.ComputeDigest([]byte("a"))
	if err := f.client.Upload(context.Background(), dg, strings.NewReader("b")); err == nil {
		t.Fatal("upload with a mismatched digest should fail")
	}
}

func TestExecuteRejectsOtherTool(t *testing.T) {
	f := newFixture(t)
	a := compileAction(f.version, nil)
	a.Platform[executor.PropTool] = "link"
	if _, err := f.client.Execute(context.Background(), a); err == nil {
		t.Fatal("a tool other than compile should be rejected")
	}
}

func TestExecuteUnregisteredVersionIsNoToolchain(t *testing.T) {
	f := newFixture(t)
	res, err := f.client.Execute(context.Background(), compileAction("compile version go0.0.0", nil))
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != executor.StatusNoToolchain || !res.Fallback {
		t.Fatalf("got status %q fallback %v, want no_toolchain with fallback", res.Status, res.Fallback)
	}
}

func TestWrongTokenFails(t *testing.T) {
	f := newFixture(t)
	bad := remote.New(f.url, "wrong", nil)
	if _, err := bad.Missing(context.Background(), nil); err == nil {
		t.Fatal("a wrong token should be refused")
	}
}

func TestFinalArchiveIsReusedButDownloadIsOriginal(t *testing.T) {
	f := newFixture(t)
	const id = "ABCDEFGHIJKLMNOPQRST/ABCDEFGHIJKLMNOPQRST"
	src := []byte("package p\nconst Repeated = \"" + id + "\"\nvar Pad=\"" + strings.Repeat("z", 70000) + "\"\n")
	input := executor.File{Path: "p.go", Digest: executor.ComputeDigest(src), Size: int64(len(src))}
	if err := f.client.Upload(t.Context(), input.Digest, bytes.NewReader(src)); err != nil {
		t.Fatal(err)
	}
	a := compileAction(f.version, []executor.File{input})
	a.Command = []string{"-o", "_pkg_.a", "-p", "p", "-trimpath", executor.InputRootPlaceholder + "=>p", "-complete", "-pack", "-buildid", id, "p.go"}
	res, err := f.client.Execute(t.Context(), a)
	if err != nil || res.Status != "" {
		t.Fatalf("execute: %v %s %s", err, res.Status, res.Stderr)
	}
	raw := res.Outputs["_pkg_.a"]
	if bytes.Count(raw, []byte(id)) < 2 {
		t.Fatal("missing original build IDs")
	}
	// Use the local Go tool as an independent oracle for the cache bytes.
	file := filepath.Join(t.TempDir(), "check.a")
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "tool", "buildid", "-w", file).CombinedOutput(); err != nil {
		t.Fatalf("buildid: %v %s", err, out)
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(f.cache.OutputFile(executor.ComputeDigest(want)))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("final archive mismatch: %v", err)
	}
	if f.cas.Has(executor.ComputeDigest(raw)) {
		t.Fatal("raw archive duplicated in scratch CAS")
	}
	// A truncated existing file must not produce a dangling reference.
	if err := os.Truncate(f.cache.OutputFile(executor.ComputeDigest(want)), 1); err != nil {
		t.Fatal(err)
	}
	retry, err := f.client.Execute(t.Context(), a)
	if err != nil || !bytes.Equal(retry.Outputs["_pkg_.a"], raw) || !f.cas.Has(executor.ComputeDigest(raw)) {
		t.Fatalf("bad cache target did not fall back to scratch: %v", err)
	}
	// Never silently fall through to a plain blob when the ref is invalid.
	for _, ref := range []string{"cache:bad", "unsupported:abc"} {
		req, _ := http.NewRequest(http.MethodGet, f.url+"/exec/blob/"+executor.EncodeDigest(input.Digest)+"?ref="+ref, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Errorf("bad ref %s: %s", ref, resp.Status)
		}
	}
}
