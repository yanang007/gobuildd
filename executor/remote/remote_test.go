package remote_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/legacycache"
	"github.com/yanang007/gobuildd/internal/legacycache/disk"
)

const token = "s3cret"

func TestDownloadQueriesPerOutput(t *testing.T) {
	id := func(body string) string { return executor.EncodeDigest(executor.ComputeDigest([]byte(body))) }
	downloads := map[string]string{
		"/exec/blob/" + id("archive") + "?ref=cache%3Aabc&a+%26=a%2Bb%2520%23%3D&ref=": "archive",
		"/exec/blob/" + id("plain"): "plain",
		"/exec/blob/" + id("empty"): "empty",
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/exec/execute" {
			fmt.Fprintf(w, `{"outputs":[
				{"path":"archive","digest":"%s","queries":[{"key":"ref","value":"cache:abc"},{"key":"a &","value":"a+b%%20#="},{"key":"ref","value":""}]},
				{"path":"plain","digest":"%s"},
				{"path":"empty","digest":"%s","queries":[]}
			]}`, id("archive"), id("plain"), id("empty"))
			return
		}
		body, ok := downloads[r.RequestURI]
		if !ok {
			t.Errorf("unexpected download %s", r.RequestURI)
			http.NotFound(w, r)
			return
		}
		io.WriteString(w, body)
	}))
	defer srv.Close()
	res, err := remote.New(srv.URL, "", nil).Execute(t.Context(), executor.Action{})
	if err != nil || len(res.Outputs) != 3 {
		t.Fatalf("outputs = %v, err = %v", res.Outputs, err)
	}
}

func TestDownloadRejectsWrongDigest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/exec/execute" {
			fmt.Fprintf(w, `{"outputs":[{"path":"p.a","digest":"%s","queries":[{"key":"ref","value":"opaque"}]}]}`,
				executor.EncodeDigest(executor.ComputeDigest([]byte("good"))))
			return
		}
		io.WriteString(w, "oops")
	}))
	defer srv.Close()
	_, err := remote.New(srv.URL, "", nil).Execute(t.Context(), executor.Action{})
	if err == nil || !strings.Contains(err.Error(), "output digest") {
		t.Fatalf("expected digest error, got %v", err)
	}
}

type fixture struct {
	client  *remote.Client
	url     string
	version string
	cas     *executor.CAS
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	local, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return startFixture(t, local)
}

func startFixture(t *testing.T, local cache.Backend, opts ...execserver.HandlerOption) fixture {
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
	blobs, err := execserver.NewBlobs(local, cas)
	if err != nil {
		t.Fatal(err)
	}
	runner := execserver.NewRunner(blobs, tools, execserver.RunnerOptions{Root: t.TempDir()})
	srv := httptest.NewServer(execserver.NewHandler(runner, blobs, token, opts...))
	t.Cleanup(srv.Close)
	return fixture{client: remote.New(srv.URL, token, nil), url: srv.URL, version: version, cas: cas}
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

const placeholderID = "ABCDEFGHIJKLMNOPQRST/ABCDEFGHIJKLMNOPQRST"

func (f fixture) archiveAction(t *testing.T) executor.Action {
	t.Helper()
	// A contiguous run longer than two 64 KiB windows exercises matches
	// across read boundaries regardless of the compiler's header size.
	src := []byte("package p\nvar Repeated = \"" + strings.Repeat(placeholderID, 3300) + "\"\n")
	input := executor.File{Path: "p.go", Digest: executor.ComputeDigest(src), Size: int64(len(src))}
	if err := f.client.Upload(t.Context(), input.Digest, bytes.NewReader(src)); err != nil {
		t.Fatal(err)
	}
	a := compileAction(f.version, []executor.File{input})
	a.Command = []string{"-o", "_pkg_.a", "-p", "p", "-trimpath", executor.InputRootPlaceholder + "=>p", "-complete", "-pack", "-buildid", placeholderID, "p.go"}
	return a
}

func TestStandaloneArchivePolicy(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		local                     cache.Backend
		disable, skip, incomplete bool
	}{
		{name: "local backend"},
		{name: "unset host pointer", local: (*disk.Cache)(nil)},
		{name: "client opt out", disable: true},
		{name: "server excludes archives", skip: true},
		{name: "incomplete package", incomplete: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GOBUILDD_DIR", t.TempDir())
			t.Setenv("GOBUILDD_SHARE", "")
			f := startFixture(t, tc.local, execserver.WithSkipArchives(tc.skip))
			f.client.DisableCacheRefs = tc.disable
			a := f.archiveAction(t)
			if tc.incomplete {
				a.Command = slices.DeleteFunc(a.Command, func(arg string) bool { return arg == "-complete" })
			}
			res, err := f.client.Execute(t.Context(), a)
			raw := res.Outputs["_pkg_.a"]
			if err != nil || !bytes.Contains(raw, []byte(placeholderID)) {
				t.Fatalf("expected original archive: %v %s %s", err, res.Status, res.Stderr)
			}
			if got, want := f.cas.Has(executor.ComputeDigest(raw)), tc.disable || tc.skip || tc.incomplete; got != want {
				t.Fatalf("original archive in scratch = %t, want %t", got, want)
			}
		})
	}
}

func TestFinalArchiveIsReusedButDownloadIsOriginal(t *testing.T) {
	local, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := startFixture(t, local)
	a := f.archiveAction(t)
	res, err := f.client.Execute(t.Context(), a)
	if err != nil || res.Status != "" {
		t.Fatalf("execute: %v %s %s", err, res.Status, res.Stderr)
	}
	raw := res.Outputs["_pkg_.a"]
	if !bytes.Contains(raw, []byte(strings.Repeat(placeholderID, 3300))) {
		t.Fatal("missing original build IDs")
	}
	// Compile again without any archive rewriting to check the raw download.
	plain := newFixture(t)
	plain.client.DisableCacheRefs = true
	original, err := plain.client.Execute(t.Context(), plain.archiveAction(t))
	if err != nil || !bytes.Equal(raw, original.Outputs["_pkg_.a"]) {
		t.Fatalf("referenced download differs from compiler output: %v %s", err, original.Stderr)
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
	output := executor.ComputeDigest(want)
	got, err := os.ReadFile(local.OutputFile(output))
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("final archive mismatch: %v", err)
	}
	if f.cas.Has(executor.ComputeDigest(raw)) {
		t.Fatal("raw archive duplicated in scratch CAS")
	}
	// The standard backend can retrieve the finalized object before Go
	// commits the real action ID. A reference to a different object must fail.
	key := sha256.Sum256(append([]byte("gobuildd/exec/archive/v1:"), output...))
	obj, _, err := local.GetFile(t.Context(), key[:])
	if err != nil || !bytes.Equal(obj.OutputID, output) {
		t.Fatalf("archive lookup = %x, %v", obj.OutputID, err)
	}
	// A truncated existing file must not produce a dangling reference.
	if err := os.Truncate(local.OutputFile(output), 1); err != nil {
		t.Fatal(err)
	}
	retry, err := f.client.Execute(t.Context(), a)
	if err != nil || !bytes.Equal(retry.Outputs["_pkg_.a"], raw) || !f.cas.Has(executor.ComputeDigest(raw)) {
		t.Fatalf("bad cache target did not fall back to scratch: %v", err)
	}
	// Never silently fall through to a plain blob when the ref is invalid.
	// Simulate a stale private entry pointing at unrelated content.
	other := []byte("unrelated")
	if err := local.PutReader(t.Context(), key[:], cache.Object{OutputID: executor.ComputeDigest(other), Size: int64(len(other))}, bytes.NewReader(other)); err != nil {
		t.Fatal(err)
	}
	for ref, status := range map[string]int{
		"cache:bad":       http.StatusBadRequest,
		"unsupported:abc": http.StatusBadRequest,
		"cache:" + executor.EncodeDigest(a.Inputs[0].Digest): http.StatusNotFound,
		"cache:" + executor.EncodeDigest(output):             http.StatusNotFound,
	} {
		req, _ := http.NewRequest(http.MethodGet, f.url+"/exec/blob/"+executor.EncodeDigest(executor.ComputeDigest(raw))+"?ref="+ref, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != status {
			t.Errorf("bad ref %s: %s", ref, resp.Status)
		}
	}
}
