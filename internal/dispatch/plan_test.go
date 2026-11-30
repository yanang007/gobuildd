package dispatch

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor"
)

// layout writes a fake package dir and work dir like go's, and returns the
// compile arguments go would pass for it.
func layout(t *testing.T) (args []string, src, work string) {
	t.Helper()
	root := t.TempDir()
	src = filepath.Join(root, "src", "p")
	work = filepath.Join(root, "work", "b001")
	dep := filepath.Join(root, "work", "b002", "_pkg_.a")
	for _, d := range []string{src, work, filepath.Dir(dep)} {
		if err := os.MkdirAll(d, 0o777); err != nil {
			t.Fatal(err)
		}
	}
	write := func(p, s string) {
		if err := os.WriteFile(p, []byte(s), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(src, "a.go"), "package p\n")
	write(filepath.Join(src, "b.go"), "package p\n")
	write(dep, "dep archive")
	write(filepath.Join(work, "importcfg"), "# import config\npackagefile example.com/dep="+dep+"\n")
	args = []string{
		"-o", filepath.Join(work, "_pkg_.a"),
		"-trimpath", src + "=>example.com/p;" + work + "=>",
		"-p", "example.com/p", "-lang=go1.25", "-complete",
		"-buildid", "abc/abc", "-goversion", "go1.25.12", "-c=4", "-nolocalimports",
		"-importcfg", filepath.Join(work, "importcfg"), "-pack",
		filepath.Join(src, "a.go"), filepath.Join(src, "b.go"),
	}
	return args, src, work
}

func TestPlanRewritesPathsUnderInputRoot(t *testing.T) {
	args, src, _ := layout(t)
	p, err := plan(args)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	cmd := strings.Join(p.action.Command, " ")
	if strings.Contains(cmd, src) || strings.Contains(cmd, `\`) {
		t.Errorf("command still has local paths: %s", cmd)
	}
	wantTrim := "${INPUT_ROOT}/src/0=>example.com/p;${INPUT_ROOT}/src/1=>"
	if !strings.Contains(cmd, "-trimpath "+wantTrim) {
		t.Errorf("trimpath not rewritten; command %s", cmd)
	}
	for _, rel := range []string{"src/0/a.go", "src/0/b.go", "importcfg"} {
		if !strings.Contains(cmd, rel) {
			t.Errorf("command lacks %s: %s", rel, cmd)
		}
	}

	paths := map[string]bool{}
	for _, in := range p.action.Inputs {
		paths[in.Path] = true
		if len(in.Digest) != executor.DigestLen {
			t.Errorf("%s: bad digest", in.Path)
		}
	}
	for _, want := range []string{"src/0/a.go", "src/0/b.go", "importcfg", "deps/0/_pkg_.a"} {
		if !paths[want] {
			t.Errorf("inputs lack %s; got %v", want, paths)
		}
	}
	if got := string(p.blobs[digestKey(p.inputByPath("importcfg").Digest)].data); !strings.Contains(got, "packagefile example.com/dep=deps/0/_pkg_.a") {
		t.Errorf("importcfg not rewritten:\n%s", got)
	}
	if len(p.action.Outputs) != 1 || p.action.Outputs[0] != "out/_pkg_.a" {
		t.Errorf("outputs = %v", p.action.Outputs)
	}
}

func TestPlanRejectsSourceOutsideTrimpath(t *testing.T) {
	args, _, _ := layout(t)
	other := filepath.Join(t.TempDir(), "c.go")
	if err := os.WriteFile(other, []byte("package p\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	args = append(args, other)
	if _, err := plan(args); err == nil || !strings.Contains(err.Error(), "outside -trimpath") {
		t.Fatalf("err = %v, want a source outside -trimpath", err)
	}
}

func TestPlanRejectsUnsupportedInput(t *testing.T) {
	args, _, work := layout(t)
	cfg := filepath.Join(work, "embedcfg")
	if err := os.WriteFile(cfg, []byte(`{"Patterns":{},"Files":{}}`), 0o666); err != nil {
		t.Fatal(err)
	}
	args = append([]string{"-embedcfg", cfg}, args...)
	if _, err := plan(args); err == nil || !strings.Contains(err.Error(), "-embedcfg") {
		t.Fatalf("err = %v, want unsupported -embedcfg", err)
	}
}

func TestPlanRejectsMissingTrimpath(t *testing.T) {
	if _, err := plan([]string{"-o", "x.a", "-p", "p", "a.go"}); err == nil {
		t.Fatal("want an error without -trimpath")
	}
}

func TestMapOutputRestoresLocalSourcePaths(t *testing.T) {
	args, src, _ := layout(t)
	p, err := plan(args)
	if err != nil {
		t.Fatal(err)
	}
	got := string(p.mapOutput([]byte("src/0/a.go:3:12: undefined: x\n")))
	want := filepath.Join(src, "a.go") + ":3:12: undefined: x\n"
	if got != want {
		t.Fatalf("mapOutput = %q, want %q", got, want)
	}
}
