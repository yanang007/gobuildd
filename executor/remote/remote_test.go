package remote_test

import (
	"bytes"
	"context"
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

	"github.com/yanang007/gobuildd/cache"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/cas"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/executor/remote"
)

const token = "s3cret"

func TestUploadSendsFileLength(t *testing.T) {
	for _, data := range []string{"package p\n", ""} {
		t.Run(fmt.Sprintf("%d bytes", len(data)), func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "input")
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			file, err := os.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			defer file.Close()
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if got := r.Header.Get("Content-Length"); got != fmt.Sprint(len(data)) {
					t.Errorf("Content-Length = %q, want %d", got, len(data))
				}
				body, err := io.ReadAll(r.Body)
				if err != nil || string(body) != data {
					t.Errorf("upload body = %q, err = %v", body, err)
				}
			}))
			defer srv.Close()
			client := remote.New(srv.URL, "", nil)
			if err := client.Upload(t.Context(), executor.ComputeDigest([]byte(data)), int64(len(data)), file); err != nil {
				t.Fatal(err)
			}
		})
	}
}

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
}

func newDisk(t *testing.T) *disk.Backend {
	t.Helper()
	local, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return local
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	return startFixture(t, cas.NewCacheAdapter(newDisk(t)))
}

func startFixture(t *testing.T, store cas.CAS, opts ...execserver.HandlerOption) fixture {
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
	runner := execserver.NewRunner(store, tools, execserver.RunnerOptions{Root: t.TempDir()})
	srv := httptest.NewServer(execserver.NewHandler(runner, token, opts...))
	t.Cleanup(srv.Close)
	return fixture{client: remote.New(srv.URL, token, nil), url: srv.URL, version: version}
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
		if err := f.client.Upload(ctx, inputs[i].Digest, inputs[i].Size, bytes.NewReader(body)); err != nil {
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
	if err := f.client.Upload(context.Background(), dg, 1, strings.NewReader("b")); err == nil {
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
	if err := f.client.Upload(t.Context(), input.Digest, input.Size, bytes.NewReader(src)); err != nil {
		t.Fatal(err)
	}
	a := compileAction(f.version, []executor.File{input})
	a.Command = []string{"-o", "_pkg_.a", "-p", "p", "-trimpath", executor.InputRootPlaceholder + "=>p", "-complete", "-pack", "-buildid", placeholderID, "p.go"}
	return a
}

func TestStandaloneArchivePolicy(t *testing.T) {
	for _, tc := range []struct {
		name                      string
		disable, skip, incomplete bool
	}{
		{name: "local backend"},
		{name: "client opt out", disable: true},
		{name: "server excludes archives", skip: true},
		{name: "incomplete package", incomplete: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := startFixture(t, cas.NewCacheAdapter(newDisk(t)), execserver.WithSkipArchives(tc.skip))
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
			missing, err := f.client.Missing(t.Context(), []executor.Digest{executor.ComputeDigest(raw)})
			if got, want := len(missing) == 0, tc.disable || tc.skip || tc.incomplete; err != nil || got != want {
				t.Fatalf("original archive stored = %t, want %t, err = %v", got, want, err)
			}
		})
	}
}

func TestFinalArchiveIsReusedButDownloadIsOriginal(t *testing.T) {
	local := newDisk(t)
	scratch := cas.NewCacheAdapter(newDisk(t))
	f := startFixture(t, cas.NewRouter(cas.NewCacheAdapter(local), scratch, nil))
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
	path := local.OutputFile(cache.OutputID(output))
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, want) {
		t.Fatalf("final archive mismatch: %v", err)
	}
	rawDigest := executor.ComputeDigest(raw)
	if missing, err := scratch.Missing(t.Context(), []executor.Digest{rawDigest, output}, cas.Output); err != nil || len(missing) != 2 {
		t.Fatalf("archive duplicated in scratch CAS: missing %x, err = %v", missing, err)
	}
	// No action ID is available until the client's cache put.
	if entries, err := filepath.Glob(filepath.Join(local.Dir(), "*", "*-a")); err != nil || len(entries) != 0 {
		t.Fatalf("unexpected action entries %v, err = %v", entries, err)
	}
	// The later cache put can bind the action without sending the body again.
	key := cache.ActionID{1}
	digest := cache.Digest{OutputID: cache.OutputID(output), Size: int64(len(want))}
	if errs, err := local.Put(t.Context(), []cache.PutItem{cache.BindAction(key, digest)}); err != nil || errs[0] != nil {
		t.Fatalf("bind action: %v, %v", errs, err)
	}
	// A corrupt final build ID would be hidden by restoring the placeholder.
	// The output ID in the reference must still describe the stored bytes.
	buildID, err := exec.Command("go", "tool", "buildid", file).Output()
	if err != nil {
		t.Fatal(err)
	}
	id := bytes.TrimSpace(buildID)
	bad := bytes.ReplaceAll(want, id, []byte("ABCDEFGHIJKLMNOPQRST/abcdefghijklmnopqrst"))
	if err := os.WriteFile(path, bad, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.client.Execute(t.Context(), a); err == nil {
		t.Fatal("download accepted a corrupted archive under its former output ID")
	}
	// A truncated existing file must not produce a dangling reference.
	if err := os.Truncate(path, 1); err != nil {
		t.Fatal(err)
	}
	retry, err := f.client.Execute(t.Context(), a)
	if err != nil || !bytes.Equal(retry.Outputs["_pkg_.a"], raw) {
		t.Fatalf("bad cache target did not fall back to scratch: %v", err)
	}
	if missing, err := scratch.Missing(t.Context(), []executor.Digest{rawDigest}, cas.Output); err != nil || len(missing) != 0 {
		t.Fatalf("expected raw archive in scratch: missing %x, err = %v", missing, err)
	}
	// Never silently fall through to a plain blob when the ref is invalid.
	checkRef := func(ref string, status int) {
		t.Helper()
		req, err := http.NewRequest(http.MethodGet, f.url+"/exec/blob/"+executor.EncodeDigest(rawDigest)+"?ref="+ref, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != status {
			t.Errorf("ref %q: %s, want %d", ref, resp.Status, status)
		}
	}
	ref := "cache:" + executor.EncodeDigest(output)
	for _, malformed := range []string{"", "%zz", "cache:bad", "unsupported:abc", ref + "&ref=bad"} {
		checkRef(malformed, http.StatusBadRequest)
	}
	checkRef("cache:"+executor.EncodeDigest(rawDigest), http.StatusNotFound)
	checkRef("cache:"+executor.EncodeDigest(a.Inputs[0].Digest), http.StatusNotFound)
	checkRef(ref, http.StatusNotFound) // truncated
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	checkRef(ref, http.StatusNotFound) // trimmed
}
