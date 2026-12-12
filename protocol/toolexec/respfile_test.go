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

// writeRespFile writes content to dir/name and returns the path.
func writeRespFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEncodeArg(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"plain -o out.a", "plain -o out.a"},
		{`a\b`, `a\\b`},
		{"a\nb", `a\nb`},
		{"a\r\nb", "a\r" + `\nb`},
		{`\` + "\n" + `\`, `\\\n\\`},
		{`héllo\`, `héllo\\`},
	}
	for _, tt := range tests {
		if got := encodeArg(tt.in); got != tt.want {
			t.Errorf("encodeArg(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestDecodeArg(t *testing.T) {
	tests := []struct {
		in, want string
		wantErr  bool
	}{
		{"", "", false},
		{"plain", "plain", false},
		{`a\\b`, `a\b`, false},
		{`a\nb`, "a\nb", false},
		{`\\\n\\`, `\` + "\n" + `\`, false},
		// objabi drops a lone trailing backslash.
		{`trailing\`, "trailing", false},
		{`a\tb`, "", true},
		{`a\rb`, "", true},
		{`\x`, "", true},
	}
	for _, tt := range tests {
		got, err := decodeArg(tt.in)
		if (err != nil) != tt.wantErr {
			t.Errorf("decodeArg(%q) error = %v, wantErr %v", tt.in, err, tt.wantErr)
			continue
		}
		if !tt.wantErr && got != tt.want {
			t.Errorf("decodeArg(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestWriteResponseFileFormat(t *testing.T) {
	args := []string{"compile", `a\b`, "c\nd", "", "e"}
	newArgs, cleanup, err := WriteResponseFile(args)
	if err != nil {
		t.Fatal(err)
	}
	defer cleanup()
	data, err := os.ReadFile(strings.TrimPrefix(newArgs[1], "@"))
	if err != nil {
		t.Fatal(err)
	}
	want := `a\\b` + "\n" + `c\nd` + "\n\ne\n"
	if string(data) != want {
		t.Errorf("file content = %q, want %q", data, want)
	}
}

func TestWriteResponseFileEmptyArgv(t *testing.T) {
	if _, _, err := WriteResponseFile(nil); err == nil {
		t.Fatal("WriteResponseFile(nil) succeeded, want error")
	}
}

func TestResponseFileRoundTrip(t *testing.T) {
	long := make([]string, 0, 2000)
	long = append(long, "compile")
	for i := 0; len(strings.Join(long, "")) <= ExecArgLengthLimit; i++ {
		long = append(long, filepath.Join("C:", "work", "b001", strings.Repeat("f", i%50)+".go"))
	}

	tests := []struct {
		name string
		args []string
	}{
		{"plain", []string{"compile", "-o", "out.a", "-p", "main", "a.go"}},
		{"backslashes", []string{"compile", `C:\work\b001\_pkg_.a`, `\\server\share`, `trailing\`}},
		{"newlines", []string{"compile", "-ldflags=-X main.v=a\nb", "\n\n", "x\ny\n"}},
		{"escape-like text", []string{"compile", `a\r\nb`, `\n`, `\\`}},
		{"empty middle args", []string{"compile", "-a", "", "", "-b"}},
		{"unicode", []string{"compile", "héllo", `日本\語`}},
		{"over the limit", long},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			newArgs, cleanup, err := WriteResponseFile(tt.args)
			if err != nil {
				t.Fatal(err)
			}
			if len(newArgs) != 2 || newArgs[0] != tt.args[0] || !strings.HasPrefix(newArgs[1], "@") {
				t.Fatalf("newArgs = %q, want [%q @file]", newArgs, tt.args[0])
			}
			name := newArgs[1][1:]
			if !strings.HasPrefix(filepath.Base(name), "gobuildd-args") {
				t.Errorf("file name %q lacks the gobuildd-args prefix", name)
			}
			got, err := ExpandArgs(newArgs)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.args) {
				t.Errorf("round trip = %q, want %q", got, tt.args)
			}
			if err := cleanup(); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(name); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("after cleanup, Stat(%q) error = %v, want not exist", name, err)
			}
		})
	}
}

func TestExpandArgs(t *testing.T) {
	dir := t.TempDir()
	inner := writeRespFile(t, dir, "inner", `x\\y`+"\nz\n")
	crlf := writeRespFile(t, dir, "crlf", "-a\r\n"+`-b\nc`+"\r\n\r\n")
	// Nested "@path" lines are encoded like any other argument, as cmd/go
	// would: a Windows path's backslashes are otherwise malformed escapes.
	outer := writeRespFile(t, dir, "outer", "first\n"+encodeArg("@"+inner)+"\nlast\n")
	empty := writeRespFile(t, dir, "empty", "")
	blank := writeRespFile(t, dir, "blank", "  \r\n\t\n")
	spaces := writeRespFile(t, dir, "spaces", "  a  \n  b  \n")
	middle := writeRespFile(t, dir, "middle", "a\n\nb\n")

	tests := []struct {
		name string
		in   []string
		want []string
	}{
		{"no response file", []string{"compile", "-o", "x"}, []string{"compile", "-o", "x"}},
		{"single", []string{"compile", "@" + inner}, []string{"compile", `x\y`, "z"}},
		{"any position", []string{"@" + inner, "mid", "@" + crlf}, []string{`x\y`, "z", "mid", "-a", "-b\nc"}},
		{"crlf endings", []string{"tool", "@" + crlf}, []string{"tool", "-a", "-b\nc"}},
		{"nested", []string{"tool", "@" + outer}, []string{"tool", "first", `x\y`, "z", "last"}},
		// strings.Split("", "\n") is [""], so objabi yields one empty argument.
		{"empty file", []string{"tool", "@" + empty}, []string{"tool", ""}},
		{"blank file", []string{"tool", "@" + blank}, []string{"tool", ""}},
		{"whole file trimmed", []string{"tool", "@" + spaces}, []string{"tool", "a  ", "  b"}},
		{"empty middle line", []string{"tool", "@" + middle}, []string{"tool", "a", "", "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExpandArgs(tt.in)
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("ExpandArgs(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestExpandArgsRelative(t *testing.T) {
	dir := t.TempDir()
	writeRespFile(t, dir, "rel", "-p\nmain\n")
	t.Chdir(dir)
	got, err := ExpandArgs([]string{"compile", "@rel"})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"compile", "-p", "main"}; !slices.Equal(got, want) {
		t.Errorf("ExpandArgs = %q, want %q", got, want)
	}
}

func TestExpandArgsErrors(t *testing.T) {
	dir := t.TempDir()
	bad := writeRespFile(t, dir, "bad", "ok\n"+`bad\tescape`+"\n")
	nestedBad := writeRespFile(t, dir, "nestedbad", "a\n"+encodeArg("@"+bad)+"\n")
	self := filepath.Join(dir, "self")
	writeRespFile(t, dir, "self", encodeArg("@"+self)+"\n")

	tests := []struct {
		name    string
		in      []string
		contain string
		is      error
	}{
		{"missing file", []string{"tool", "@" + filepath.Join(dir, "missing")}, "read response file", fs.ErrNotExist},
		{"bare at", []string{"tool", "@"}, "read response file", nil},
		{"malformed escape", []string{"tool", "@" + bad}, "malformed escape", nil},
		{"nested malformed escape", []string{"tool", "@" + nestedBad}, "malformed escape", nil},
		{"self reference", []string{"tool", "@" + self}, "nested more than", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ExpandArgs(tt.in)
			if err == nil {
				t.Fatalf("ExpandArgs(%q) = %q, want error", tt.in, got)
			}
			if !strings.Contains(err.Error(), tt.contain) {
				t.Errorf("error %q does not contain %q", err, tt.contain)
			}
			if tt.is != nil && !errors.Is(err, tt.is) {
				t.Errorf("error %v is not %v", err, tt.is)
			}
		})
	}
}

func TestNeedsResponseFile(t *testing.T) {
	limit := strings.Repeat("x", ExecArgLengthLimit)
	half := limit[:ExecArgLengthLimit/2]
	compile := filepath.Join("pkg", "tool", "linux_amd64", "compile")
	over := []string{"", limit, "y"}

	tests := []struct {
		name string
		path string
		args []string
		want bool
	}{
		{"short", compile, []string{compile, "-o", "x"}, false},
		{"exactly at limit", compile, []string{"", limit}, false},
		{"over limit", compile, over, true},
		{"argv0 counted", compile, []string{"c", limit}, true},
		{"no separators counted", compile, []string{"", half, half}, false},
		{"exe suffix removed", compile + ".exe", over, true},
		{"EXE suffix kept, as in cmd/go", compile + ".EXE", over, false},
		{"link", "link", over, true},
		{"cgo", "cgo", over, true},
		{"asm", "asm", over, true},
		{"cover", "cover", over, true},
		{"vet", "vet", over, false},
		{"gcc", "gcc", over, false},
		{"name prefix only", "compiler", over, false},
	}
	for _, tt := range tests {
		if got := NeedsResponseFile(tt.path, tt.args); got != tt.want {
			t.Errorf("%s: NeedsResponseFile(%q, ...) = %v, want %v", tt.name, tt.path, got, tt.want)
		}
	}
}
