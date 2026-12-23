package toolexec_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// toolDir is a tool directory in the host's path form, so that Parse can
// split it on every OS. The other paths are kept as go printed them.
var toolDir = filepath.Join(string(filepath.Separator)+"go", "pkg", "tool", "goos_goarch") + string(filepath.Separator)

// Argument lists below are copied from `go build -n` output of go1.25.12.

func TestParseCompile(t *testing.T) {
	args := []string{toolDir + "compile.exe",
		"-o", `$WORK\b002\_pkg_.a`, "-trimpath", `$WORK\b002=>`, "-p", "example.com/fixture/greet",
		"-lang=go1.25", "-buildid", "kmVfBRelyfAye65gObxe/kmVfBRelyfAye65gObxe", "-goversion", "go1.25.12",
		"-c=4", "-nolocalimports", "-importcfg", `$WORK\b002\importcfg`, "-pack", `C:\src\greet\greet.go`}
	got := toolexec.Parse(args, "example.com/fixture/greet")
	wantHeader := header{
		Tool:       "compile",
		Known:      true,
		Path:       args[0],
		Args:       args[1:],
		ImportPath: "example.com/fixture/greet",
		Outputs:    []string{`$WORK\b002\_pkg_.a`},
		BuildID:    "kmVfBRelyfAye65gObxe/kmVfBRelyfAye65gObxe",
		ActionID:   "kmVfBRelyfAye65gObxe",
	}
	if h := headerOf(got); !reflect.DeepEqual(h, wantHeader) {
		t.Fatalf("Parse compile header:\n got %+v\nwant %+v", h, wantHeader)
	}
	c, err := got.Compile()
	if err != nil {
		t.Fatal(err)
	}
	want := &toolexec.Compile{
		Pack:      true,
		Package:   "example.com/fixture/greet",
		Lang:      "go1.25",
		GoVersion: "go1.25.12",
		BuildID:   "kmVfBRelyfAye65gObxe/kmVfBRelyfAye65gObxe",
		Output:    `$WORK\b002\_pkg_.a`,
		Importcfg: `$WORK\b002\importcfg`,
		Sources:   []string{`C:\src\greet\greet.go`},
		Trimpath:  []toolexec.TrimpathRule{{Prefix: `$WORK\b002`, Replacement: ""}},
		Flags: []toolexec.CompileFlag{
			{Name: "-o", Value: `$WORK\b002\_pkg_.a`, Kind: toolexec.FlagOutput},
			{Name: "-trimpath", Value: `$WORK\b002=>`, Kind: toolexec.FlagValue},
			{Name: "-p", Value: "example.com/fixture/greet", Kind: toolexec.FlagValue},
			{Name: "-lang", Value: "go1.25", Kind: toolexec.FlagValue},
			{Name: "-buildid", Value: "kmVfBRelyfAye65gObxe/kmVfBRelyfAye65gObxe", Kind: toolexec.FlagValue},
			{Name: "-goversion", Value: "go1.25.12", Kind: toolexec.FlagValue},
			{Name: "-c", Value: "4", Kind: toolexec.FlagValue},
			{Name: "-importcfg", Value: `$WORK\b002\importcfg`, Kind: toolexec.FlagInput},
		},
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("Parse compile view:\n got %+v\nwant %+v", c, want)
	}
}

// header is the part of an Event that Parse sets eagerly.
type header struct {
	Tool         string
	Known        bool
	Path         string
	Args         []string
	ImportPath   string
	Outputs      []string
	BuildID      string
	ActionID     string
	VersionProbe bool
}

func headerOf(ev toolexec.Event) header {
	return header{ev.Tool, ev.Known, ev.Path, ev.Args, ev.ImportPath, ev.Outputs, ev.BuildID, ev.ActionID, ev.VersionProbe}
}

func TestParseCompileOutputsIncludeAsmhdr(t *testing.T) {
	args := []string{toolDir + "compile.exe", "-o", `$WORK\b002\_pkg_.a`, "-trimpath", `$WORK\b002=>`,
		"-p", "internal/abi", "-symabis", `$WORK\b002\symabis`, "-asmhdr", `$WORK\b002\go_asm.h`,
		"-pack", `C:\go\src\internal\abi\abi.go`}
	got := toolexec.Parse(args, "internal/abi")
	if want := []string{`$WORK\b002\_pkg_.a`, `$WORK\b002\go_asm.h`}; !reflect.DeepEqual(got.Outputs, want) {
		t.Errorf("outputs = %q, want %q", got.Outputs, want)
	}
}

func TestParseWorkDir(t *testing.T) {
	root := t.TempDir()
	work := filepath.Join(root, "go-build12345")
	obj := filepath.Join(work, "b1001")
	header := filepath.Join(obj, "go_asm.h")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"compile", "-o", filepath.Join(obj, "custom.a"), "-unknown"}, work},
		{[]string{"compile", "-asmhdr=" + header}, work},
		{[]string{"compile", "-o", "local.a", "-asmhdr", header}, work},
		{[]string{"compile", "-o", filepath.Join(obj, "_pkg_.a"), "-asmhdr", header}, work},
		{[]string{"asm", "-o", filepath.Join(obj, "symabis")}, work},
		{[]string{"link", "-o", filepath.Join(obj, "exe", "app")}, work},
		{[]string{"cgo", "-objdir", obj}, work},
		{[]string{"compile", "-o", filepath.Join("go-build123", "b001", "out")}, ""},
		{[]string{"compile", "-o", filepath.Join(root, "go-buildXYZ", "b001", "out")}, ""},
		{[]string{"compile", "-o", filepath.Join(work, "b12", "out")}, ""},
		{[]string{"compile", "-o", filepath.Join(work, "b00x", "out")}, ""},
		{[]string{"compile", "-o", filepath.Join(root, "go-build99", "b002", "out"), "-asmhdr", header}, ""},
		{[]string{"compile", "-V=full"}, ""},
	} {
		if got := toolexec.Parse(tc.args, "p").WorkDir; got != tc.want {
			t.Errorf("Parse(%q).WorkDir = %q, want %q", tc.args, got, tc.want)
		}
	}
}

func TestParseCachesTheCompileError(t *testing.T) {
	args := []string{toolDir + "compile.exe", "-o", "x.a", "-trimpath", "a=>b", "-newflag", "a.go"}
	got := toolexec.Parse(args, "p")
	c, err := got.Compile()
	if c != nil {
		t.Errorf("Compile() = %+v for arguments that do not parse, want nil", c)
	}
	if !errors.Is(err, toolexec.ErrUnknownFlag) {
		t.Errorf("Compile() error = %v, want ErrUnknownFlag", err)
	}
	if _, again := got.Compile(); again != err {
		t.Errorf("second Compile() error = %v, want the cached %v", again, err)
	}
}

func TestParseCompileWithoutTrimpathHasNoRules(t *testing.T) {
	got := toolexec.Parse([]string{toolDir + "compile.exe", "-o", "x.a", "-p", "p", "a.go"}, "p")
	c, err := got.Compile()
	if err != nil {
		t.Fatalf("Compile() error = %v; a missing -trimpath is a fact, not an error", err)
	}
	if c == nil || len(c.Trimpath) != 0 || c.Output != "x.a" {
		t.Errorf("Compile() = %+v, want output x.a and no -trimpath rules", c)
	}
}

func TestInvocationEventDoesNotShareTheCompile(t *testing.T) {
	ev := toolexec.Parse([]string{toolDir + "compile.exe", "-o", "x.a", "-trimpath", "a=>b", "a.go"}, "p")
	inv := toolexec.NewInvocation(ev, nil, "", nil, nil, nil)
	ev1 := inv.Event()
	first, _ := ev1.Compile()
	first.Sources[0] = "evil.go"
	first.Trimpath[0].Prefix = "evil"
	first.Flags[0].Value = "evil.a"
	ev2 := inv.Event()
	second, _ := ev2.Compile()
	if second.Sources[0] != "a.go" || second.Trimpath[0].Prefix != "a" || second.Flags[0].Value != "x.a" {
		t.Errorf("a change to one Event copy reached the next: %+v", second)
	}
}

func TestParseLink(t *testing.T) {
	args := []string{toolDir + "link.exe", "-o", `$WORK\b001\exe\a.out.exe`, "-importcfg", `$WORK\b001\importcfg.link`,
		"-buildmode=pie", "-buildid=SzsPLmFPFTjTx0e9soTg/0oiIlD0rCy9_ZOIMG8bf/0oiIlD0rCy9_ZOIMG8bf/SzsPLmFPFTjTx0e9soTg",
		"-extld=gcc", `$WORK\b001\_pkg_.a`}
	got := toolexec.Parse(args, "example.com/fixture")
	if got.Tool != "link" || !got.Known {
		t.Fatalf("tool = %q known=%v, want link known", got.Tool, got.Known)
	}
	if c, err := got.Compile(); c != nil || err != nil {
		t.Errorf("link has a compile view: %+v, %v", c, err)
	}
	if want := []string{`$WORK\b001\exe\a.out.exe`}; !reflect.DeepEqual(got.Outputs, want) {
		t.Errorf("outputs = %q, want %q", got.Outputs, want)
	}
	if got.BuildID != "SzsPLmFPFTjTx0e9soTg/0oiIlD0rCy9_ZOIMG8bf/0oiIlD0rCy9_ZOIMG8bf/SzsPLmFPFTjTx0e9soTg" {
		t.Errorf("buildid = %q", got.BuildID)
	}
	if got.ActionID != "SzsPLmFPFTjTx0e9soTg" {
		t.Errorf("action id = %q, want SzsPLmFPFTjTx0e9soTg", got.ActionID)
	}
}

func TestParseAsm(t *testing.T) {
	args := []string{toolDir + "asm.exe", "-p", "internal/abi", "-trimpath", `$WORK\b002=>`, "-I", `$WORK\b002\`,
		"-D", "GOOS_windows", "-gensymabis", "-o", `$WORK\b002\symabis`, `C:\go\src\internal\abi\stub.s`}
	got := toolexec.Parse(args, "internal/abi")
	if got.Tool != "asm" || !got.Known || got.ImportPath != "internal/abi" {
		t.Fatalf("got %+v", got)
	}
	if want := []string{`$WORK\b002\symabis`}; !reflect.DeepEqual(got.Outputs, want) {
		t.Errorf("outputs = %q, want %q", got.Outputs, want)
	}
	if got.BuildID != "" || got.ActionID != "" {
		t.Errorf("asm has no -buildid, got %q / %q", got.BuildID, got.ActionID)
	}
}

func TestParseCgoStopsAtCompilerFlags(t *testing.T) {
	args := []string{toolDir + "cgo.exe", "-objdir", `$WORK\b001\`, "-importpath", "cg", `-ldflags="-O2" "-g"`,
		"--", "-I", `$WORK\b001\`, "-O2", "-o", "not-an-output", `C:\cg\m.go`}
	got := toolexec.Parse(args, "cg")
	if got.Tool != "cgo" || !got.Known {
		t.Fatalf("got %+v", got)
	}
	if want := []string{`$WORK\b001\`}; !reflect.DeepEqual(got.Outputs, want) {
		t.Errorf("outputs = %q, want %q (flags after -- belong to the C compiler)", got.Outputs, want)
	}
}

func TestParseCgoDynimport(t *testing.T) {
	args := []string{toolDir + "cgo.exe", "-dynpackage", "main", "-dynimport", `$WORK\b001\_cgo_.o`,
		"-dynout", `$WORK\b001\_cgo_import.go`}
	got := toolexec.Parse(args, "cg")
	if want := []string{`$WORK\b001\_cgo_import.go`}; !reflect.DeepEqual(got.Outputs, want) {
		t.Errorf("outputs = %q, want %q", got.Outputs, want)
	}
}

func TestParseVet(t *testing.T) {
	args := []string{toolDir + "vet.exe", "-atomic", "-bool", `$WORK\b001\vet.cfg`}
	got := toolexec.Parse(args, "example.com/fixture")
	if got.Tool != "vet" || !got.Known || got.ImportPath != "example.com/fixture" {
		t.Fatalf("got %+v", got)
	}
	if !reflect.DeepEqual(got.Args, args[1:]) {
		t.Errorf("args = %q, want %q", got.Args, args[1:])
	}
}

func TestParseUnknownToolIsGeneric(t *testing.T) {
	args := []string{"/usr/local/go/pkg/tool/linux_amd64/cover", "-mode=set", "-o", "out.go", "in.go"}
	got := toolexec.Parse(args, "example.com/p")
	want := toolexec.Event{Tool: "cover", Path: args[0], Args: args[1:], ImportPath: "example.com/p"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse cover:\n got %+v\nwant %+v", got, want)
	}
}

func TestParseVersionProbe(t *testing.T) {
	got := toolexec.Parse([]string{toolDir + "compile.exe", "-V=full"}, "")
	want := toolexec.Event{Tool: "compile", Known: true, Path: toolDir + "compile.exe", Args: []string{"-V=full"}, VersionProbe: true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Parse -V=full:\n got %+v\nwant %+v", got, want)
	}
}
