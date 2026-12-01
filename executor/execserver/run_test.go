package execserver_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
)

// stageAction describes one staged action for the runner test.
func newRunner(t *testing.T) (*execserver.Runner, *execserver.Toolchains, *executor.CAS) {
	t.Helper()
	reg := execserver.NewToolchains()
	if err := reg.Register(compilePath(t)); err != nil {
		t.Fatalf("Register: %v", err)
	}
	cas, err := executor.OpenCAS(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	blobs := execserver.NewBlobs(nil, cas)
	runner := execserver.NewRunner(blobs, reg, execserver.RunnerOptions{Root: t.TempDir()})
	return runner, reg, cas
}

// versionFull returns the compile -V=full key of the go on PATH.
func versionFull(t *testing.T) string {
	t.Helper()
	reg := execserver.NewToolchains()
	if err := reg.Register(compilePath(t)); err != nil {
		t.Fatal(err)
	}
	for k := range reg.Keys() {
		return k
	}
	t.Fatal("no toolchain registered")
	return ""
}

func TestRunnerRejectsUnknownToolchain(t *testing.T) {
	runner, _, _ := newRunner(t)
	res, err := runner.Run(context.Background(), executor.Action{
		Command:   []string{"-o", "out.a", "main.go"},
		Toolchain: "compile version go-not-registered",
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	// An unregistered -V=full is no_toolchain, with fallback allowed.
	if res.Status != executor.StatusNoToolchain {
		t.Fatalf("status = %q, want %q", res.Status, executor.StatusNoToolchain)
	}
	if !res.Fallback {
		t.Error("no_toolchain must allow fallback")
	}
}

func TestRunnerReportsMissingInputs(t *testing.T) {
	runner, _, _ := newRunner(t)
	missingDigest := executor.ComputeDigest([]byte("never uploaded"))
	res, err := runner.Run(context.Background(), executor.Action{
		Command:   []string{"-o", "out.a", "main.go"},
		Toolchain: versionFull(t),
		Inputs: []executor.File{
			{Path: "main.go", Digest: missingDigest, Size: 12},
		},
		Outputs: []string{"out.a"},
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Status != executor.StatusMissingInputs {
		t.Fatalf("status = %q, want %q", res.Status, executor.StatusMissingInputs)
	}
}

func TestRunnerTimesStagingWhenActionDirectoryCannotBeCreated(t *testing.T) {
	runner, _, _ := newRunner(t)
	if err := os.Remove(runner.Root()); err != nil {
		t.Fatal(err)
	}
	res, tm, err := runner.RunTimed(t.Context(), executor.Action{
		Toolchain: versionFull(t), Command: []string{"-o", "out.a", "p.go"}, Outputs: []string{"out.a"},
	})
	if err != nil || res.Status != executor.StatusInternalError || !tm.Staged || tm.Ran {
		t.Errorf("failed staging: result %+v, timing %+v, err %v", res, tm, err)
	}
}

func TestRunnerCompilesAndTrimpathSubstitution(t *testing.T) {
	runner, _, cas := newRunner(t)

	// A one-file package.
	src := []byte("package p\n\nvar X = 1\n")
	srcDigest := executor.ComputeDigest(src)
	if err := cas.Put(srcDigest, bytes.NewReader(src)); err != nil {
		t.Fatal(err)
	}

	importcfg := []byte("# import config\n")
	impDigest := executor.ComputeDigest(importcfg)
	if err := cas.Put(impDigest, bytes.NewReader(importcfg)); err != nil {
		t.Fatal(err)
	}

	action := executor.Action{
		Command: []string{
			"-o", "_pkg_.a",
			"-trimpath", "${INPUT_ROOT}=>p",
			"-p", "p",
			"-importcfg", "importcfg",
			"-nolocalimports", "-complete", "-pack",
			"p.go",
		},
		Toolchain: versionFull(t),
		Inputs: []executor.File{
			{Path: "p.go", Digest: srcDigest, Size: int64(len(src))},
			{Path: "importcfg", Digest: impDigest, Size: int64(len(importcfg))},
		},
		Outputs: []string{"_pkg_.a"},
	}
	res, err := runner.Run(context.Background(), action)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if res.Status != "" || res.ExitCode != 0 {
		t.Fatalf("status %q exit %d stderr=%s", res.Status, res.ExitCode, res.Stderr)
	}
	out, ok := res.Outputs["_pkg_.a"]
	if !ok {
		t.Fatalf("no _pkg_.a output; got %v", keys(res.Outputs))
	}
	if len(out) == 0 {
		t.Fatal("empty output archive")
	}
	// The input root absolute path must not leak into the archive: the
	// -trimpath ${INPUT_ROOT} prefix is trimmed to "p".
	if bytes.Contains(out, []byte(runner.Root())) {
		t.Error("archive contains the input root path; -trimpath not applied")
	}
}

func TestRunnerTrimsForeignLineDirectivesLikeNativeOnes(t *testing.T) {
	runner, _, cas := newRunner(t)
	version := versionFull(t)
	compile := func(prefix, sep string) []byte {
		t.Helper()
		dir := prefix + sep + "sub" + sep
		src := []byte("package p\r\n//line " + dir + "original.go:21:3\r\nfunc F() int { return 42 }\r\n")
		if runtime.GOOS == "windows" {
			src = append(src, []byte("//line "+dir+"Original.go:1\nfunc G() int { return 1 }\n"+
				"//line "+dir+"gen;2.go:1\nfunc H() int { return 2 }\n")...)
		}
		dg := executor.ComputeDigest(src)
		if err := cas.Put(dg, bytes.NewReader(src)); err != nil {
			t.Fatal(err)
		}
		trim := "${INPUT_ROOT}/src=>generated;" + prefix + "=>example.com/p"
		res, err := runner.Run(t.Context(), executor.Action{
			Toolchain: version,
			Command:   []string{"-trimpath=" + trim, "-p", "p", "-pack", "-o", "out.a", "src/generated.go"},
			Inputs:    []executor.File{{Path: "src/generated.go", Digest: dg, Size: int64(len(src))}},
			Outputs:   []string{"out.a"},
		})
		if err != nil || res.Status != "" || len(res.Outputs["out.a"]) == 0 {
			t.Fatalf("compile: %v, %s %s %s", err, res.Status, res.Message, res.Stderr)
		}
		return res.Outputs["out.a"]
	}
	native := compile(t.TempDir(), string(filepath.Separator))
	prefix, sep := `D:\client\pkg`, `\`
	if runtime.GOOS == "windows" {
		prefix, sep = "/client/pkg", "/"
	}
	if foreign := compile(prefix, sep); !bytes.Equal(native, foreign) {
		t.Fatal("archive differs from a compile with native line directives")
	}
}

func TestRunnerDoesNotExpandPlaceholderOutsideTrimpath(t *testing.T) {
	runner, _, cas := newRunner(t)
	// A source file whose name contains the literal placeholder would be a
	// path under the input root; here we assert the runner only substitutes
	// inside -trimpath by giving a -p value with the placeholder and checking
	// it is passed through unexpanded. compile will fail, but the staged
	// command is what we check.
	src := []byte("package p\n")
	srcDigest := executor.ComputeDigest(src)
	if err := cas.Put(srcDigest, bytes.NewReader(src)); err != nil {
		t.Fatal(err)
	}
	staged, err := runner.StageCommand(executor.Action{
		Command: []string{
			"-trimpath", "${INPUT_ROOT}=>p",
			"-p", "${INPUT_ROOT}/weird",
			"p.go",
		},
		Toolchain: versionFull(t),
		Inputs:    []executor.File{{Path: "p.go", Digest: srcDigest, Size: int64(len(src))}},
	}, "C:\\staged\\root")
	if err != nil {
		t.Fatal(err)
	}
	var trimVal, pVal string
	for i, a := range staged {
		if a == "-trimpath" && i+1 < len(staged) {
			trimVal = staged[i+1]
		}
		if a == "-p" && i+1 < len(staged) {
			pVal = staged[i+1]
		}
	}
	if !strings.Contains(trimVal, "C:\\staged\\root") && !strings.Contains(trimVal, "C:/staged/root") {
		t.Errorf("-trimpath value %q did not get the input root", trimVal)
	}
	if pVal != "${INPUT_ROOT}/weird" {
		t.Errorf("-p value was expanded to %q; placeholder must survive outside -trimpath", pVal)
	}
}

func keys(m map[string][]byte) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	return ks
}

var _ = filepath.Join
var _ = os.ReadFile

func TestRunnerRefusesPathsOutsideInputRoot(t *testing.T) {
	runner, _, cas := newRunner(t)
	src := []byte("package p\n")
	dg := executor.ComputeDigest(src)
	if err := cas.Put(dg, bytes.NewReader(src)); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"../escape.go", "/abs.go", "a/../../b.go", `a\b.go`} {
		res, err := runner.Run(context.Background(), executor.Action{
			Command:   []string{"-o", "out.a", "p.go"},
			Toolchain: versionFull(t),
			Inputs:    []executor.File{{Path: bad, Digest: dg, Size: int64(len(src))}},
			Outputs:   []string{"out.a"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(res.Message, "outside the input root") {
			t.Errorf("input %q: got status %q message %q", bad, res.Status, res.Message)
		}
	}
}
