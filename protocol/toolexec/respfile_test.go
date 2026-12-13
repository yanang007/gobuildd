package toolexec

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// formats lists both formats, for tests that run against each.
var formats = []Format{LineFormat, GCCFormat}

// writeRespFile writes content to dir/name and returns the path.
func writeRespFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestForGoVersion(t *testing.T) {
	tests := []struct {
		v    string
		want Format
	}{
		{"go1.21.0", LineFormat},
		{"go1.25.12", LineFormat},
		{"go1.26", LineFormat},
		{"go1.26.3", LineFormat},
		{"go1.26rc2", LineFormat},
		{"go1.27rc1", GCCFormat},
		{"go1.27beta1", GCCFormat},
		{"go1.27", GCCFormat},
		{"go1.27.5", GCCFormat},
		{"go1.27.5 X:jsonv2,greenteagc", GCCFormat},
		{"  go1.27.5  ", GCCFormat},
		{"go1.28.0", GCCFormat},
		{"go2", GCCFormat},
		{"devel go1.28-0123abcd Mon Dec 7 10:00:00 2026 +0000", GCCFormat},
		{"devel go1.26-0123abcd Mon Dec 7 10:00:00 2026 +0000", LineFormat},
		{"devel +0123abcd Mon Dec 7 10:00:00 2026 +0000", GCCFormat},
		{"devel", GCCFormat},
	}
	for _, tt := range tests {
		got, err := ForGoVersion(tt.v)
		if err != nil {
			t.Errorf("ForGoVersion(%q): %v", tt.v, err)
			continue
		}
		if got != tt.want {
			t.Errorf("ForGoVersion(%q) = %s, want %s", tt.v, got.Name(), tt.want.Name())
		}
	}
	for _, v := range []string{"", " ", "1.27", "go", "gox", "go1.x", "go1.27foo", "golang1.27", "unknown", "devel nonsense", "go1.26 go1.27"} {
		if f, err := ForGoVersion(v); err == nil {
			t.Errorf("ForGoVersion(%q) = %s, want an error", v, f.Name())
		}
	}
}

func TestLineEncodeDecodeArg(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"", ""},
		{"plain -o out.a", "plain -o out.a"},
		{`a\b`, `a\\b`},
		{"a\nb", `a\nb`},
		{"a\r\nb", "a\r" + `\nb`},
		{`héllo\`, `héllo\\`},
	} {
		if got := lineEncodeArg(tt.in); got != tt.want {
			t.Errorf("lineEncodeArg(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
	for _, tt := range []struct {
		in, want string
		wantErr  bool
	}{
		{"plain", "plain", false},
		{`a\\b`, `a\b`, false},
		{`a\nb`, "a\nb", false},
		{`trailing\`, "trailing", false}, // objabi drops a lone trailing backslash
		{`a\tb`, "", true},
		{`\x`, "", true},
	} {
		got, err := lineDecodeArg(tt.in)
		if (err != nil) != tt.wantErr || !tt.wantErr && got != tt.want {
			t.Errorf("lineDecodeArg(%q) = %q, %v; want %q, error %v", tt.in, got, err, tt.want, tt.wantErr)
		}
	}
}

func TestGCCEncodeArg(t *testing.T) {
	for _, tt := range []struct{ in, want string }{
		{"", `""`},
		{"plain-arg.go", "plain-arg.go"},
		{"with space", `"with space"`},
		{`C:\work\a.go`, `"C:\\work\\a.go"`},
		{`q"d`, `"q\"d"`},
		{"$x`y`", "\"\\$x\\`y\\`\""},
		{"it's", `"it's"`},
		{"a\nb", "\"a\nb\""},
	} {
		if got := gccEncodeArg(tt.in); got != tt.want {
			t.Errorf("gccEncodeArg(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestGCCDecode(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want []string
	}{
		{"", nil},
		{" \r\n\t", nil},
		{"a b\tc\r\nd\n", []string{"a", "b", "c", "d"}},
		{`"" ''`, []string{"", ""}},
		{`'a \b "c'`, []string{`a \b "c`}},
		{`"a \\ \" \$ \x"`, []string{`a \ " $ \x`}},
		{`C:\\work\\a.go`, []string{`C:\work\a.go`}},
		{"a\\\nb \"c\\\r\nd\"", []string{"ab", "cd"}},
		{`trailing\`, []string{"trailing"}},
	} {
		got, err := GCCFormat.Decode([]byte(tt.in))
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("GCCFormat.Decode(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
}

func TestExpandArgsLine(t *testing.T) {
	dir := t.TempDir()
	inner := writeRespFile(t, dir, "inner", `x\\y`+"\nz\n")
	crlf := writeRespFile(t, dir, "crlf", "-a\r\n"+`-b\nc`+"\r\n\r\n")
	outer := writeRespFile(t, dir, "outer", "first\n"+lineEncodeArg("@"+inner)+"\nlast\n")
	empty := writeRespFile(t, dir, "empty", "")
	spaces := writeRespFile(t, dir, "spaces", "  a  \n  b  \n")
	for _, tt := range []struct{ in, want []string }{
		{[]string{"compile", "-o", "x"}, []string{"compile", "-o", "x"}},
		{[]string{"@" + inner, "mid", "@" + crlf}, []string{`x\y`, "z", "mid", "-a", "-b\nc"}},
		{[]string{"tool", "@" + outer}, []string{"tool", "first", `x\y`, "z", "last"}},
		{[]string{"tool", "@" + empty}, []string{"tool", ""}},
		{[]string{"tool", "@" + spaces}, []string{"tool", "a  ", "  b"}},
	} {
		got, err := ExpandArgs(LineFormat, tt.in)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("ExpandArgs(line, %q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
}

func TestExpandArgsGCC(t *testing.T) {
	dir := t.TempDir()
	inner := writeRespFile(t, dir, "inner", `"x y" 'z'`+"\n")
	outer := writeRespFile(t, dir, "outer", "first "+gccEncodeArg("@"+inner)+" last\n")
	empty := writeRespFile(t, dir, "empty", "")
	for _, tt := range []struct{ in, want []string }{
		{[]string{"tool", "@" + inner}, []string{"tool", "x y", "z"}},
		{[]string{"tool", "@" + outer}, []string{"tool", "first", "x y", "z", "last"}},
		{[]string{"tool", "@" + empty, "end"}, []string{"tool", "end"}},
	} {
		got, err := ExpandArgs(GCCFormat, tt.in)
		if err != nil || !slices.Equal(got, tt.want) {
			t.Errorf("ExpandArgs(gcc, %q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
}

func TestExpandArgsRequiresFormat(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := writeRespFile(t, t.TempDir(), "args", string(LineFormat.Encode([]string{exe, "-V=full"})))
	if _, err := ExpandArgs(nil, []string{"@" + path}); err == nil || !strings.Contains(err.Error(), "format") {
		t.Errorf("ExpandArgs without a format: %v, want a format error", err)
	}
}

func TestExpandArgsRelative(t *testing.T) {
	dir := t.TempDir()
	writeRespFile(t, dir, "rel", "-p\nmain\n")
	t.Chdir(dir)
	for _, f := range formats {
		got, err := ExpandArgs(f, []string{"compile", "@rel"})
		if want := []string{"compile", "-p", "main"}; err != nil || !slices.Equal(got, want) {
			t.Errorf("ExpandArgs(%s) = %q, %v; want %q", f.Name(), got, err, want)
		}
	}
}

func TestExpandArgsErrors(t *testing.T) {
	dir := t.TempDir()
	bad := writeRespFile(t, dir, "bad", "ok\n"+`bad\tescape`+"\n")
	nestedBad := writeRespFile(t, dir, "nestedbad", "a\n"+lineEncodeArg("@"+bad)+"\n")
	lineSelf := filepath.Join(dir, "lineself")
	writeRespFile(t, dir, "lineself", lineEncodeArg("@"+lineSelf)+"\n")
	gccSelf := filepath.Join(dir, "gccself")
	writeRespFile(t, dir, "gccself", gccEncodeArg("@"+gccSelf)+"\n")

	for _, tt := range []struct {
		f       Format
		in      []string
		contain string
		is      error
	}{
		{LineFormat, []string{"tool", "@" + filepath.Join(dir, "missing")}, "read response file", fs.ErrNotExist},
		{GCCFormat, []string{"tool", "@" + filepath.Join(dir, "missing")}, "read response file", fs.ErrNotExist},
		{GCCFormat, []string{"tool", "@"}, "read response file", nil},
		{LineFormat, []string{"tool", "@" + bad}, "malformed escape", nil},
		{LineFormat, []string{"tool", "@" + nestedBad}, "malformed escape", nil},
		{LineFormat, []string{"tool", "@" + lineSelf}, "nested more than", nil},
		{GCCFormat, []string{"tool", "@" + gccSelf}, "nested more than", nil},
	} {
		got, err := ExpandArgs(tt.f, tt.in)
		if err == nil {
			t.Errorf("ExpandArgs(%s, %q) = %q, want error", tt.f.Name(), tt.in, got)
			continue
		}
		if !strings.Contains(err.Error(), tt.contain) || tt.is != nil && !errors.Is(err, tt.is) {
			t.Errorf("ExpandArgs(%s, %q) error %v, want one containing %q", tt.f.Name(), tt.in, err, tt.contain)
		}
	}
}

func TestNeedsResponseFile(t *testing.T) {
	limit := strings.Repeat("x", ExecArgLengthLimit)
	half := limit[:ExecArgLengthLimit/2]
	compile := filepath.Join("pkg", "tool", "linux_amd64", "compile")
	over := []string{"", limit, "y"}
	for _, tt := range []struct {
		name       string
		path       string
		args       []string
		line, gccW bool
	}{
		{"short", compile, []string{compile, "-o", "x"}, false, false},
		{"exactly at limit", compile, []string{"", limit}, false, false},
		{"over limit", compile, over, true, true},
		{"argv0 counted", compile, []string{"c", limit}, true, true},
		{"no separators counted", compile, []string{"", half, half}, false, false},
		{"exe suffix removed", compile + ".exe", over, true, true},
		{"EXE suffix kept, as in cmd/go", compile + ".EXE", over, false, false},
		{"link", "link", over, true, true},
		{"cgo", "cgo", over, true, true},
		{"asm", "asm", over, true, true},
		{"cover", "cover", over, true, true},
		{"pack only in gcc", "pack", over, false, true},
		{"vet", "vet", over, false, false},
		{"name prefix only", "compiler", over, false, false},
	} {
		if got := NeedsResponseFile(LineFormat, tt.path, tt.args); got != tt.line {
			t.Errorf("%s: NeedsResponseFile(line, %q) = %v, want %v", tt.name, tt.path, got, tt.line)
		}
		if got := NeedsResponseFile(GCCFormat, tt.path, tt.args); got != tt.gccW {
			t.Errorf("%s: NeedsResponseFile(gcc, %q) = %v, want %v", tt.name, tt.path, got, tt.gccW)
		}
	}
}

func TestWriteResponseFileFormat(t *testing.T) {
	args := []string{"compile", `a\b`, "c\nd", "", "e f"}
	for f, want := range map[Format]string{
		LineFormat: `a\\b` + "\n" + `c\nd` + "\n\ne f\n",
		GCCFormat:  `"a\\b"` + "\n\"c\nd\"\n\"\"\n\"e f\"\n",
	} {
		newArgs, cleanup, err := WriteResponseFile(f, args)
		if err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(strings.TrimPrefix(newArgs[1], "@"))
		cleanup()
		if err != nil || string(data) != want {
			t.Errorf("%s file content = %q, %v; want %q", f.Name(), data, err, want)
		}
		if _, _, err := WriteResponseFile(f, nil); err == nil {
			t.Errorf("WriteResponseFile(%s, nil) succeeded, want error", f.Name())
		}
	}
}

func TestResponseFileRoundTrip(t *testing.T) {
	long := []string{"compile"}
	for i := 0; len(strings.Join(long, "")) <= ExecArgLengthLimit; i++ {
		long = append(long, filepath.Join("C:", "work dir", strings.Repeat("f", i%50)+".go"))
	}
	both := [][]string{
		{"compile", "-o", "out.a", "-p", "main", "a.go"},
		{"compile", `C:\work\b001\_pkg_.a`, `\\server\share`, `trailing\`},
		{"compile", "-ldflags=-X main.v=a\nb", "x\ny"},
		{"compile", `a\r\nb`, `\n`, `\\`},
		{"compile", "-a", "", "", "-b"},
		{"compile", "héllo", `日本\語`, `"quoted path\x"`},
		long,
	}
	// Only the GCC format keeps whitespace at the ends and empty last args.
	gccOnly := [][]string{
		{"compile", " lead", "trail ", ""},
		{"compile", "it's", "$HOME", "`cmd`", "tab\there", "cr\r"},
		{"compile"},
	}
	check := func(t *testing.T, f Format, args []string) {
		t.Helper()
		newArgs, cleanup, err := WriteResponseFile(f, args)
		if err != nil {
			t.Fatal(err)
		}
		if len(newArgs) != 2 || newArgs[0] != args[0] || !strings.HasPrefix(filepath.Base(newArgs[1]), "@gobuildd-args") && !strings.HasPrefix(filepath.Base(newArgs[1][1:]), "gobuildd-args") {
			t.Fatalf("newArgs = %q, want [%q @.../gobuildd-args...]", newArgs, args[0])
		}
		got, err := ExpandArgs(f, newArgs)
		if err != nil || !slices.Equal(got, args) {
			t.Errorf("%s round trip = %q, %v; want %q", f.Name(), got, err, args)
		}
		name := newArgs[1][1:]
		if err := cleanup(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(name); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("after cleanup, Stat(%q) error = %v, want not exist", name, err)
		}
	}
	for _, args := range both {
		for _, f := range formats {
			check(t, f, args)
		}
	}
	for _, args := range gccOnly {
		check(t, GCCFormat, args)
	}
}
