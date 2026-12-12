package e2e_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// shapesDir is the shared fixture module of every compile shape. The
// cross-platform replay (#75) reuses it.
func shapesDir() string { return filepath.Join("testdata", "shapes") }

// shapeBuild is one go command over the shapes fixture.
type shapeBuild struct {
	name string
	// args are the go arguments; "OUT" is replaced by an output path.
	args []string
	// rule is GOBUILDD_DISPATCH_PACKAGES.
	rule string
	// env is extra environment for both the local and the dispatched run.
	env []string
	// executes is how many compiles must run remotely.
	executes int
	// entriesVary marks a build whose cache entries differ between two
	// local runs, so only its outputs are compared.
	entriesVary bool
}

// buildOutput is what one go command produced.
type buildOutput struct {
	binary  []byte
	entries []string // GOCACHE action and output file names
	stderr  string
}

// runShape runs b in shapesDir with a fresh GOCACHE and env.
func runShape(t *testing.T, b shapeBuild, env ...string) buildOutput {
	t.Helper()
	out := filepath.Join(t.TempDir(), "out")
	args := make([]string, len(b.args))
	for i, a := range b.args {
		args[i] = strings.ReplaceAll(a, "OUT", out)
	}
	gocache := t.TempDir()
	code, stderr := goWith(t, shapesDir(), gocache, args, append(append([]string(nil), b.env...), env...)...)
	if code != 0 {
		t.Fatalf("go %v: exit %d\n%s", args, code, stderr)
	}
	binary, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	return buildOutput{binary: binary, entries: cacheEntries(t, gocache), stderr: stderr}
}

// cacheEntries lists the action and output files of a GOCACHE dir. go names
// them by action ID and by content hash, so equal lists mean equal entries.
func cacheEntries(t *testing.T, gocache string) []string {
	t.Helper()
	var names []string
	err := filepath.WalkDir(gocache, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() && (strings.HasSuffix(p, "-a") || strings.HasSuffix(p, "-d")) {
			names = append(names, d.Name())
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(names)
	return names
}

// assertSameAsLocal builds b locally and dispatched to proxy, and checks
// that the outputs and cache entries are equal and that b.executes
// compiles ran remotely.
func assertSameAsLocal(t *testing.T, proxy *execProxy, b shapeBuild) {
	t.Helper()
	local := runShape(t, b, "GOFLAGS="+toolexecFlags())
	_, before := proxy.snapshot()
	remote := runShape(t, b, dispatchEnv(proxy.url, b.rule)...)
	_, after := proxy.snapshot()
	statuses := after[len(before):]

	if len(statuses) != b.executes {
		t.Errorf("%d remote compiles, want %d (statuses %q)", len(statuses), b.executes, statuses)
	}
	for _, s := range statuses {
		if s != "" {
			t.Errorf("remote compile failed with status %q", s)
		}
	}
	if !bytes.Equal(local.binary, remote.binary) {
		t.Error("output differs from the local build")
	}
	if !b.entriesVary && strings.Join(local.entries, " ") != strings.Join(remote.entries, " ") {
		t.Errorf("cache entries differ: local %d, dispatched %d", len(local.entries), len(remote.entries))
	}
}

func TestDispatchEveryCompileShape(t *testing.T) {
	proxy := newExecProxy(t, startExecutor(t, freshGOCACHE(t)))
	builds := []shapeBuild{
		{
			name: "build with embed, asm and PGO",
			args: []string{"build", "-trimpath", "-o", "OUT", "./cmd/app"},
			rule: `^example\.com/big(/cmd/app)?$`, executes: 2,
		},
		{
			name: "internal test package only",
			args: []string{"test", "-trimpath", "-c", "-o", "OUT", "."},
			rule: `^example\.com/big$`, executes: 1,
		},
		{
			name: "internal and external test packages",
			args: []string{"test", "-trimpath", "-c", "-o", "OUT", "."},
			rule: `^example\.com/big(_test)?$`, executes: 2,
		},
		{
			name: "testmain",
			args: []string{"test", "-trimpath", "-c", "-o", "OUT", "."},
			rule: `^example\.com/big(_test|\.test)?$`, executes: 3,
		},
		{
			name: "cover",
			args: []string{"test", "-trimpath", "-cover", "-c", "-o", "OUT", "."},
			rule: `^example\.com/big(_test|\.test)?$`, executes: 3,
			// go test -cover caches the cover-instrumented testmain with a
			// //line comment naming the random $WORK dir, so even two local
			// runs store different entries.
			entriesVary: true,
		},
	}
	if cc := cCompiler(); cc == "" {
		t.Log("cgo shape skipped: no C compiler found")
	} else {
		builds = append(builds, shapeBuild{
			name: "cgo",
			args: []string{"build", "-trimpath", "-o", "OUT", "./cmd/cgoapp"},
			env:  []string{"CGO_ENABLED=1"},
			rule: `^example\.com/big/cgo$`, executes: 1,
		})
	}
	for _, target := range []string{"linux/amd64", "windows/amd64", "darwin/arm64"} {
		goos, goarch, _ := strings.Cut(target, "/")
		if goos == runtime.GOOS && goarch == runtime.GOARCH {
			continue
		}
		builds = append(builds, shapeBuild{
			name: "cross " + target,
			args: []string{"build", "-trimpath", "-o", "OUT", "./cmd/app"},
			env:  []string{"GOOS=" + goos, "GOARCH=" + goarch, "CGO_ENABLED=0"},
			rule: `^example\.com/big(/cmd/app)?$`, executes: 2,
		})
	}
	for _, b := range builds {
		t.Run(b.name, func(t *testing.T) { assertSameAsLocal(t, proxy, b) })
	}
}

// cCompiler returns the C compiler go would use for cgo, or "" when it is
// not installed.
func cCompiler() string {
	out, err := exec.Command("go", "env", "CC").Output()
	if err != nil {
		return ""
	}
	cc := strings.Fields(strings.TrimSpace(string(out)))
	if len(cc) == 0 {
		return ""
	}
	if _, err := exec.LookPath(cc[0]); err != nil {
		return ""
	}
	return cc[0]
}

func TestDispatchFallsBackOnUndispatchableCompile(t *testing.T) {
	proxy := newExecProxy(t, startExecutor(t, freshGOCACHE(t)))
	rule := `^example\.com/big(/cmd/app)?$`
	for _, b := range []shapeBuild{
		// -B is a real compile flag the dispatch flag table does not know.
		{name: "unknown flag", args: []string{"build", "-trimpath", "-gcflags=all=-B", "-o", "OUT", "./cmd/app"}},
		{name: "no -trimpath", args: []string{"build", "-o", "OUT", "./cmd/app"}},
	} {
		b.rule, b.executes = rule, 0
		t.Run(b.name, func(t *testing.T) {
			before, _ := proxy.snapshot()
			assertSameAsLocal(t, proxy, b)
			if after, _ := proxy.snapshot(); after != before {
				t.Errorf("%d blobs uploaded for compiles that fall back", after-before)
			}
		})
	}
}

// gobuildd toolexec expands "@file" arguments before parsing the invocation,
// so a compile whose flags arrive in a response file is parsed and
// dispatched like an inline one. go refuses "@" in -gcflags, so the test
// runs toolexec directly on a compile command line. The response file's
// first argument is a flag, not a file, so its format cannot be detected
// (#159); the test sets GOBUILDD_GO_VERSION as trace exec would, and
// GOOS and GOARCH as go build would, without which dispatch refuses the
// compile (no_platform).
func TestDispatchExpandsIncomingResponseFile(t *testing.T) {
	proxy := newExecProxy(t, startExecutor(t, freshGOCACHE(t)))
	dir := t.TempDir()
	src := filepath.Join(dir, "p.go")
	rsp := filepath.Join(dir, "flags.rsp")
	for name, body := range map[string]string{src: "package p\n\nvar X = 1\n", rsp: "-N\n"} {
		if err := os.WriteFile(name, []byte(body), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	compile := filepath.Join(goToolDir(t), "compile")
	if runtime.GOOS == "windows" {
		compile += ".exe"
	}
	goVersion := goEnv(t, "GOVERSION")
	platform := []string{"GOOS=" + goEnv(t, "GOOS"), "GOARCH=" + goEnv(t, "GOARCH")}
	run := func(out string, env ...string) []byte {
		args := []string{"toolexec", compile, "-o", out, "-p", "example.com/p", "-trimpath", dir + "=>example.com/p", "-pack", "@" + rsp, src}
		cmd := exec.Command(gobuilddBin, args...)
		cmd.Env = append(os.Environ(), append([]string{"GOBUILDD_TRACE=", "TOOLEXEC_IMPORTPATH=example.com/p", "GOBUILDD_GO_VERSION=" + goVersion}, append(platform, env...)...)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("toolexec compile: %v\n%s", err, b)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	local := run(filepath.Join(dir, "local.a"))
	remote := run(filepath.Join(dir, "remote.a"), dispatchEnv(proxy.url, `^example\.com/p$`)[1:]...)
	if !bytes.Equal(local, remote) {
		t.Error("output differs from the local compile")
	}
	if _, statuses := proxy.snapshot(); len(statuses) != 1 || statuses[0] != "" {
		t.Errorf("want one successful remote compile of the expanded command line, got execute statuses %q", statuses)
	}
}

func goToolDir(t *testing.T) string {
	t.Helper()
	return goEnv(t, "GOTOOLDIR")
}

// goEnv returns the value of one "go env" variable.
func goEnv(t *testing.T, name string) string {
	t.Helper()
	out, err := exec.Command("go", "env", name).Output()
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}
