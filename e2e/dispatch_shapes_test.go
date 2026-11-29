package e2e_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Go rewrites the archive's build ID after toolexec exits. Capture the real
// compiler's bytes while Go's work files still exist, including go_asm.h.
type compileSample struct {
	Package string
	Args    []string
	Outputs map[string]executor.Digest
}

func compileOracle(argv []string) error {
	ev := toolexec.Parse(argv, os.Getenv("TOOLEXEC_IMPORTPATH"))
	// The Go driver rejects @file in user-supplied -gcflags. Supply the
	// equivalent argument here, at the actual toolexec boundary.
	if rsp := os.Getenv("GOBUILDD_E2E_RESPONSE_FILE"); rsp != "" && ev.Tool == "compile" && ev.ImportPath == "example.com/big" {
		argv = slices.Insert(argv, 1, "@"+rsp)
		ev = toolexec.Parse(argv, ev.ImportPath)
	}
	local := exec.Command(argv[0], argv[1:]...)
	local.Stdin, local.Stdout, local.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := local.Run(); err != nil {
		return err
	}
	if ev.Tool != "compile" || ev.VersionProbe || !strings.HasPrefix(ev.ImportPath, "example.com/big") {
		return nil
	}
	sample := compileSample{Package: ev.ImportPath, Args: ev.Args, Outputs: map[string]executor.Digest{}}
	paths := map[string]string{}
	for i, flag := range ev.Args {
		var name string
		switch flag {
		case "-o":
			name = "out/pkg.a"
		case "-asmhdr":
			name = "out/asm.h"
		default:
			continue
		}
		paths[name] = ev.Args[i+1]
	}
	for name, path := range paths {
		d, err := fileDigest(path)
		if err != nil {
			return err
		}
		sample.Outputs[name] = d
		if err := os.Remove(path); err != nil {
			return err
		}
	}
	cmd := exec.Command(os.Getenv("GOBUILDD_E2E_CLIENT"), append([]string{"toolexec"}, argv...)...)
	cmd.Env = append(os.Environ(), "GOBUILDD_NODE_TAG="+ev.ActionID)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return err
	}
	for name, path := range paths {
		d, err := fileDigest(path)
		if err != nil || sample.Outputs[name] != d {
			return fmt.Errorf("%s %s: local %v, wrapper %v (%v)", ev.ImportPath, name, sample.Outputs[name], d, err)
		}
	}
	data, err := json.Marshal(sample)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(os.Getenv("GOBUILDD_E2E_COMPILE_ORACLE"), ev.ActionID+".local"), data, 0600)
}

func fileDigest(path string) (executor.Digest, error) {
	f, err := os.Open(path)
	if err != nil {
		return executor.Digest{}, err
	}
	defer f.Close()
	return executor.Copy(io.Discard, f)
}

func TestDispatchCompileShapes(t *testing.T) {
	const pkg = "example.com/big"
	cache := freshGOCACHE(t)
	target, _ := runServe(t, freshGOCACHE(t), "GOBUILDD_EXECUTOR=1",
		"GOBUILDD_EXEC_GOROOTS="+runtime.GOROOT(), "GOBUILDD_EXEC_DIR="+t.TempDir())
	u, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	// Each subtest shares its fixture, wrapper and assertions with replay CI.
	run := func(t *testing.T, args []string, selection string, want map[string][]string, localDecision string, env ...string) {
		t.Helper()
		records := t.TempDir()
		// Only the compile-shape wrappers should write to the CI artifact.
		debugDir := os.Getenv("GOBUILDD_E2E_RECORD_DIR")
		if debugDir == "" {
			debugDir = os.Getenv("GOBUILDD_EXEC_DEBUG_RECORD")
		}
		if debugDir == "" {
			debugDir = t.TempDir()
		}
		before, err := recordedActions(debugDir)
		if err != nil {
			t.Fatal(err)
		}
		traceEnv, finish := dispatchTrace(t)
		env = append(env, traceEnv...)
		env = append(env, "GOBUILDD_EXEC_DEBUG_RECORD="+debugDir)
		proxy := httputil.NewSingleHostReverseProxy(u)
		proxy.ModifyResponse = func(resp *http.Response) error {
			if resp.Request.URL.Path != "/exec/execute" {
				return nil
			}
			payload, err := io.ReadAll(resp.Body)
			resp.Body.Close()
			if err != nil {
				return err
			}
			resp.Body = io.NopCloser(bytes.NewReader(payload))
			id := resp.Request.Header.Get(wire.HeaderNodeTag)
			return os.WriteFile(filepath.Join(records, id+".remote"), payload, 0600)
		}
		observed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if len(want) == 0 {
				t.Errorf("local compile contacted executor at %s", r.URL.Path)
			}
			proxy.ServeHTTP(w, r)
		}))
		defer observed.Close()
		env = append(env, "GOBUILDD_E2E_CLIENT="+gobuilddBin, "GOBUILDD_E2E_COMPILE_ORACLE="+records,
			"GOBUILDD_EXEC_URL="+observed.URL, "GOBUILDD_DISPATCH_PACKAGES="+selection)
		// Give this run fresh package actions while reusing standard-library builds.
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(filepath.Join("testdata", "dispatch"))); err != nil {
			t.Fatal(err)
		}
		// Native separators exercise Windows line directives in cross-host replay.
		variant := fmt.Sprintf(`package big
//line %s:1
func FixtureRun() string { return %q }
//line generated/relative.go:2
func RelativeLine() int { return 2 }
//line /generated/../../other.go:3
func RootedLine() int { return 3 }
`, filepath.Join(dir, "generated", "variant.go"), t.Name())
		err = os.WriteFile(filepath.Join(dir, "variant.go"), []byte(variant), 0600)
		if err != nil {
			t.Fatal(err)
		}
		args = slices.Insert(args, 1, "-toolexec=\""+exe+"\"")
		if code, stderr := goWith(t, dir, cache, args, env...); code != 0 {
			t.Fatalf("go %v: exit %d\n%s", args, code, stderr)
		}
		decisions := map[string]string{}
		for _, s := range finish() {
			if s.Attrs["gobuildd.tool"] == "compile" {
				decisions[s.Attrs["gobuildd.action_id"]] = s.Attrs["gobuildd.dispatch"]
			}
		}
		local, err := filepath.Glob(filepath.Join(records, "*.local"))
		if err != nil || len(local) == 0 {
			t.Fatalf("no fixture compiles recorded (%v)", err)
		}
		seen := map[string]bool{}
		dispatched := 0
		for _, path := range local {
			var sample compileSample
			readJSON(t, path, &sample)
			flags, selected := want[sample.Package]
			remotePath := strings.TrimSuffix(path, ".local") + ".remote"
			id := strings.TrimSuffix(filepath.Base(path), ".local")
			_, err := os.Stat(remotePath)
			if os.IsNotExist(err) && !selected {
				if got := decisions[id]; got != localDecision {
					t.Errorf("%s: span dispatch = %q, want %q", sample.Package, got, localDecision)
				}
				continue
			}
			var result executor.Result
			if err != nil {
				t.Fatalf("%s: missing execution for %q (%v)", sample.Package, sample.Args, err)
			}
			readJSON(t, remotePath, &result)
			if decisions[id] != "remote" {
				t.Errorf("%s: span dispatch = %q, want remote", sample.Package, decisions[id])
			}
			if !selected || result.Status != executor.OK || !maps.Equal(sample.Outputs, result.Outputs) {
				t.Fatalf("%s: expected selected=%v and outputs %v, executor returned %+v", sample.Package, selected, sample.Outputs, result)
			}
			for _, flag := range flags {
				if !slices.ContainsFunc(sample.Args, func(a string) bool { return a == flag || strings.HasPrefix(a, flag+"=") }) {
					t.Errorf("%s: missing %s in %q", sample.Package, flag, sample.Args)
				}
			}
			seen[sample.Package] = true
			dispatched++
		}
		for pkg := range want {
			if !seen[pkg] {
				t.Errorf("no successful remote compile of %q", pkg)
			}
		}
		if os.Getenv("GOBUILDD_E2E_RECORD_DIR") != "" && dispatched > 0 {
			after, err := recordedActions(debugDir)
			if err != nil || len(after)-len(before) != dispatched {
				t.Errorf("expected %d new recordings in %s, got %d (%v)", dispatched, debugDir, len(after)-len(before), err)
			}
		}
	}
	const exact = "^example[.]com/big$"
	t.Run("embed", func(t *testing.T) {
		run(t, []string{"build", "-trimpath", "./assets"}, "^example[.]com/big/assets$", map[string][]string{pkg + "/assets": {"-embedcfg"}}, "local")
	})
	t.Run("assembly", func(t *testing.T) {
		run(t, []string{"build", "-trimpath", "./asm"}, "^example[.]com/big/asm$", map[string][]string{pkg + "/asm": {"-asmhdr", "-symabis"}}, "local")
	})
	t.Run("build", func(t *testing.T) {
		run(t, []string{"build", "-trimpath", "-o", filepath.Join(t.TempDir(), "program"), "./cmd/program"}, exact,
			map[string][]string{pkg: nil}, "local")
	})
	internal := pkg + " [" + pkg + ".test]"
	external := pkg + "_test [" + pkg + ".test]"
	t.Run("internal-test", func(t *testing.T) {
		run(t, []string{"test", "-trimpath", "."}, exact, map[string][]string{internal: nil}, "local")
	})
	t.Run("external-test", func(t *testing.T) {
		run(t, []string{"test", "-trimpath", "."}, "^example[.]com/big(_test)?$", map[string][]string{internal: nil, external: nil}, "local")
	})
	t.Run("testmain", func(t *testing.T) {
		run(t, []string{"test", "-trimpath", "."}, "^example[.]com/big[.]test$", map[string][]string{pkg + ".test": nil}, "local")
	})
	t.Run("race", func(t *testing.T) {
		cc, err := exec.Command("go", "env", "CC").Output()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := exec.LookPath(strings.TrimSpace(string(cc))); err != nil {
			t.Skipf("C compiler unavailable: %v", err)
		}
		run(t, []string{"test", "-race", "-trimpath", "."}, exact, map[string][]string{internal: {"-race", "-installsuffix"}}, "local", "CGO_ENABLED=1")
	})
	t.Run("coverage", func(t *testing.T) {
		run(t, []string{"test", "-cover", "-trimpath", "."}, exact, map[string][]string{internal: {"-coveragecfg"}}, "local")
	})
	t.Run("cgo", func(t *testing.T) {
		cc, err := exec.Command("go", "env", "CC").Output()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := exec.LookPath(strings.TrimSpace(string(cc))); err != nil {
			t.Skipf("C compiler unavailable: %v", err)
		}
		run(t, []string{"build", "-trimpath", "./cgopkg"}, "^example[.]com/big/cgopkg$", map[string][]string{pkg + "/cgopkg": nil}, "local", "CGO_ENABLED=1")
	})
	t.Run("pgo", func(t *testing.T) {
		run(t, []string{"build", "-trimpath", "-o", filepath.Join(t.TempDir(), "pgo"), "./cmd/pgo"}, "^example[.]com/big/cmd/pgo$", map[string][]string{pkg + "/cmd/pgo": {"-pgoprofile"}}, "local")
	})
	for _, target := range []string{"linux/amd64", "windows/amd64", "darwin/arm64"} {
		if target == runtime.GOOS+"/"+runtime.GOARCH {
			continue
		}
		t.Run(target, func(t *testing.T) {
			goos, goarch, _ := strings.Cut(target, "/")
			run(t, []string{"build", "-trimpath", "-o", filepath.Join(t.TempDir(), "program"), "./cmd/program"}, exact, map[string][]string{pkg: nil}, "local", "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		})
	}
	t.Run("unknown-flag", func(t *testing.T) {
		run(t, []string{"build", "-trimpath", "-gcflags=-l", "."}, exact, nil, "fallback:unknown_flag")
	})
	t.Run("response-file", func(t *testing.T) {
		rsp := filepath.Join(t.TempDir(), "args")
		if err := os.WriteFile(rsp, []byte("-l\n"), 0600); err != nil {
			t.Fatal(err)
		}
		run(t, []string{"build", "-trimpath", "."}, exact, nil, "fallback:response_file", "GOBUILDD_E2E_RESPONSE_FILE="+rsp)
	})
	t.Run("without-trimpath", func(t *testing.T) {
		run(t, []string{"test", "."}, "^example[.]com/big", nil, "fallback:no_trimpath")
	})
}

func readJSON(t *testing.T, path string, dst any) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, dst); err != nil {
		t.Fatal(err)
	}
}
