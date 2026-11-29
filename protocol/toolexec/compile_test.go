package toolexec_test

import (
	"encoding/json"
	"os"
	"path"
	"slices"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Captured on windows/amd64 with go build -trimpath -x and go test -trimpath -x,
// including -cover and -pgo=GOROOT/src/cmd/compile/default.pgo. Go 1.25.12
// built the fixtures, with additional darwin/arm64 and linux/arm64 cross-builds
// on Go 1.26.11 and Go 1.27.4, respectively.
// The checkout and toolchain directories are shortened to C:\src and C:\go.
// $WORK is the Go driver's own abbreviation for the build directory.
func capturedCompiles(t *testing.T) map[string][]string {
	t.Helper()
	data, err := os.ReadFile("testdata/compile.json")
	if err != nil {
		t.Fatal(err)
	}
	var captures map[string][]string
	if err := json.Unmarshal(data, &captures); err != nil {
		t.Fatal(err)
	}
	return captures
}

func TestPlainCompile(t *testing.T) {
	args := capturedCompiles(t)["plain"]
	inv, err := toolexec.ParseCompile("compile version go1.25.12", args)
	if err != nil {
		t.Fatal(err)
	}
	if got := inv.Argv(); !slices.Equal(got, args) {
		t.Fatalf("rebuilt arguments %q, want %q", got, args)
	}
	wantKinds := []toolexec.ArgKind{
		toolexec.OutputFile, toolexec.FlagValue, toolexec.FlagValue, toolexec.FlagValue,
		toolexec.FlagValue, toolexec.FlagValue, toolexec.FlagValue, toolexec.FlagValue,
		toolexec.FlagValue, toolexec.InputFile, toolexec.FlagValue, toolexec.SourceFile,
	}
	var kinds []toolexec.ArgKind
	for _, a := range inv.Args {
		kinds = append(kinds, a.Kind)
	}
	if !slices.Equal(kinds, wantKinds) {
		t.Errorf("argument kinds %v, want %v", kinds, wantKinds)
	}
	wantRules := []toolexec.TrimpathRule{
		{Prefix: "C:\\src\\pkg", Replacement: "example.org/capture/pkg"},
		{Prefix: "$WORK\\b001"},
	}
	if !slices.Equal(inv.Trimpath, wantRules) {
		t.Errorf("trimpath %v, want %v", inv.Trimpath, wantRules)
	}
}

func TestCapturedCompileFiles(t *testing.T) {
	captures := capturedCompiles(t)
	for _, tc := range []struct {
		name  string
		files []string
	}{
		{"plain", []string{"out:-o=_pkg_.a", "in:-importcfg=importcfg", "plain.go"}},
		{"internalTest", []string{"out:-o=_pkg_.a", "in:-importcfg=importcfg", "plain.go", "inside_test.go"}},
		{"externalTest", []string{"out:-o=_pkg_.a", "in:-importcfg=importcfg", "outside_test.go"}},
		{"cgo", []string{"out:-o=_pkg_.a", "in:-importcfg=importcfg", "_cgo_gotypes.go", "value.cgo1.go", "_cgo_import.go"}},
		{"embed", []string{"out:-o=_pkg_.a", "in:-importcfg=importcfg", "in:-embedcfg=embedcfg", "embed.go"}},
		{"testmain", []string{"out:-o=_pkg_.a", "in:-importcfg=importcfg", "_testmain.go"}},
		{"standard", []string{"out:-o=_pkg_.a", "in:-importcfg=importcfg", "goarch.go", "goarch_amd64.go", "zgoarch_amd64.go"}},
		{"linuxArm64", []string{"out:-o=_pkg_.a", "in:-importcfg=importcfg", "plain.go"}},
		{"darwinArm64", []string{"out:-o=_pkg_.a", "in:-importcfg=importcfg", "plain.go"}},
		{"assembly", []string{"out:-o=_pkg_.a", "in:-symabis=symabis", "in:-importcfg=importcfg", "out:-asmhdr=go_asm.h", "asm.go"}},
		{"coverage", []string{"out:-o=_pkg_.a", "in:-coveragecfg=coveragecfg", "in:-importcfg=importcfg", "covervars.go", "plain.cover.go", "inside_test.go"}},
		{"pgo", []string{"out:-o=_pkg_.a", "in:-pgoprofile=pgo.preprofile", "in:-importcfg=importcfg", "plain.go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := captures[tc.name]
			version := "compile version go1.25.12"
			switch tc.name {
			case "darwinArm64":
				version = "compile version go1.26.11"
			case "linuxArm64":
				version = "compile version go1.27.4"
			}
			inv, err := toolexec.ParseCompile(version, args)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, a := range inv.Args {
				base := path.Base(strings.ReplaceAll(a.Value, "\\", "/"))
				switch a.Kind {
				case toolexec.InputFile:
					got = append(got, "in:"+a.Flag+"="+base)
				case toolexec.OutputFile:
					got = append(got, "out:"+a.Flag+"="+base)
				case toolexec.SourceFile:
					got = append(got, base)
				}
			}
			if !slices.Equal(got, tc.files) {
				t.Errorf("files %q, want %q", got, tc.files)
			}
			if !slices.Equal(inv.Argv(), args) {
				t.Error("argument round trip changed the invocation")
			}
		})
	}
}

func TestUnsupportedCompile(t *testing.T) {
	for _, tc := range []struct {
		reason string
		args   []string
	}{
		{"-future", []string{"-future=1"}}, {"response file", []string{"@args"}},
		{"response file", []string{"-p", "@args"}},
		{"-trimpath", []string{"-o=a", "-importcfg=i", "p.go"}},
		{"-trimpath", []string{"-trimpath=;=>unused", "-o=a", "-importcfg=i", "p.go"}},
		{"-importcfg", []string{"-trimpath=t", "-o=a", "p.go"}},
		{"-o", []string{"-trimpath=t", "-importcfg=i", "p.go"}},
		{"-env", []string{"-env=key=value"}}, {"-d", []string{"-d=checkptr"}},
		{"-I", []string{"-I", "dir"}}, {"-asan", []string{"-asan"}},
		{"-json", []string{"-json=0,dir"}}, {"-cpuprofile", []string{"-cpuprofile=cpu"}},
		{"-o", []string{"-o="}}, {"-o", []string{"-o=a", "-o=b"}},
		{"-embedcfg", []string{"-embedcfg"}}, {"-pack", []string{"-pack=bad"}},
		{"-c", []string{"-c=bad"}}, {"-c", []string{"-c=0"}}, {"-c", []string{"-c=08"}},
		{"source", []string{"-trimpath=t", "-o=a", "-importcfg=i"}},
		{"source", []string{"file.go", "-o=a"}}, {"source", []string{"data.a"}},
	} {
		_, err := toolexec.ParseCompile("compile version go1.25.12", tc.args)
		if err == nil || !strings.Contains(err.Error(), tc.reason) {
			t.Errorf("%q: got %v, want reason containing %q", tc.args, err, tc.reason)
		}
	}
}

func TestCompilerVersion(t *testing.T) {
	args := append([]string{"-race", "-installsuffix", "race"}, capturedCompiles(t)["plain"]...)
	for _, version := range []string{"compile version go1.25.12", "compile version go1.26.11 X:someexperiment\n"} {
		if _, err := toolexec.ParseCompile(version, args); err != nil {
			t.Errorf("%s: %v", version, err)
		}
	}
	for _, version := range []string{"compile version go1.99.0", "compile version devel", "link version go1.25.12", ""} {
		if _, err := toolexec.ParseCompile(version, args); err == nil {
			t.Errorf("accepted %q", version)
		}
	}
}

func TestMatchImportPath(t *testing.T) {
	for in, want := range map[string]string{
		"example.org/p":                           "example.org/p",
		"example.org/p [example.org/p.test]":      "example.org/p",
		"example.org/p_test [example.org/p.test]": "example.org/p_test",
		"example.org/p_test":                      "example.org/p_test",
		"example.org/p.test":                      "example.org/p.test",
		"example.org/p [other]":                   "example.org/p [other]",
	} {
		if got := toolexec.MatchImportPath(in); got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
	}
}

func TestRewriteCompileArguments(t *testing.T) {
	inv, err := toolexec.ParseCompile("compile version go1.27.4", []string{
		"-trimpath", "dir=>name=>logical;cache", "-o", "out.a", "-importcfg=old", "-pack", "b.go", "a.go",
	})
	if err != nil {
		t.Fatal(err)
	}
	wantRules := []toolexec.TrimpathRule{{Prefix: "dir=>name", Replacement: "logical"}, {Prefix: "cache"}}
	if !slices.Equal(inv.Trimpath, wantRules) {
		t.Errorf("trimpath %v, want %v", inv.Trimpath, wantRules)
	}
	for i := range inv.Args {
		a := &inv.Args[i]
		switch {
		case a.Flag == "-trimpath":
			a.Value = "staged=>logical"
		case a.Kind == toolexec.InputFile:
			a.Value = "in/cfg"
		case a.Kind == toolexec.OutputFile:
			a.Value = "out/a"
		case a.Kind == toolexec.SourceFile:
			a.Value = "in/" + a.Value
		}
	}
	want := []string{"-trimpath", "staged=>logical", "-o", "out/a", "-importcfg=in/cfg", "-pack", "in/b.go", "in/a.go"}
	if got := inv.Argv(); !slices.Equal(got, want) {
		t.Errorf("argv %q, want %q", got, want)
	}
}
