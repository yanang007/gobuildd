package toolexec

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"unicode/utf8"

	"github.com/yanang007/gobuildd/protocol/toolexec/testdata/objabi"
	"github.com/yanang007/gobuildd/protocol/toolexec/testdata/objabi127"
)

// The tests in this file check both response file formats against verbatim
// copies of the objabi decoder of their Go version: go1.25.12 expandArgs and
// DecodeArg in testdata/objabi for LineFormat, and go1.27.5 expandArgs and
// ParseArgs in testdata/objabi127 for GCCFormat.

// lineAlphabet covers every character the line format treats specially,
// plus plain, multi-byte and invalid UTF-8 input.
var lineAlphabet = []string{"a", "n", `\`, "\n", "\r", " ", "é", "\xff"}

// gccAlphabet covers every character the GCC format treats specially, plus
// plain, multi-byte and invalid UTF-8 input.
var gccAlphabet = []string{"a", `\`, `"`, "'", "$", "`", " ", "\t", "\n", "\r", "é", "\xff"}

// allStrings returns every concatenation of up to maxLen elements of alpha,
// the empty string included.
func allStrings(alpha []string, maxLen int) []string {
	out := []string{""}
	level := []string{""}
	for l := 1; l <= maxLen; l++ {
		var next []string
		for _, p := range level {
			for _, a := range alpha {
				next = append(next, p+a)
			}
		}
		out = append(out, next...)
		level = next
	}
	return out
}

// theirExpand is the vendored objabi expandArgs of f's Go version.
func theirExpand(f Format) func([]string) []string {
	if f == GCCFormat {
		return objabi127.ExpandArgs
	}
	return objabi.ExpandArgs
}

// objabiExpand runs the vendored expandArgs of f, failing the test if it
// panics. It must only be given files that exist: on a read error objabi
// calls log.Fatal.
func objabiExpand(t *testing.T, f Format, in []string) []string {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("%s objabi expandArgs(%q) panicked: %v", f.Name(), in, r)
		}
	}()
	return theirExpand(f)(in)
}

// objabiDecode runs go1.25.12 objabi.DecodeArg and reports whether it
// panicked.
func objabiDecode(s string) (out string, panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	return objabi.DecodeArg(s), false
}

func TestConformanceLineDecodeArg(t *testing.T) {
	for _, s := range allStrings(lineAlphabet, 4) {
		want, panicked := objabiDecode(s)
		got, err := lineDecodeArg(s)
		switch {
		case panicked && err == nil:
			t.Errorf("lineDecodeArg(%q) = %q, want an error where objabi panics", s, got)
		case !panicked && err != nil:
			t.Errorf("lineDecodeArg(%q) error %v, objabi decodes it to %q", s, err, want)
		case !panicked && got != want:
			t.Errorf("lineDecodeArg(%q) = %q, objabi = %q", s, got, want)
		}
	}
}

func TestConformanceLineEncodeArg(t *testing.T) {
	for _, s := range allStrings(lineAlphabet, 4) {
		enc := lineEncodeArg(s)
		if slices.Contains([]byte(enc), '\n') {
			t.Errorf("lineEncodeArg(%q) = %q contains a newline", s, enc)
		}
		dec, panicked := objabiDecode(enc)
		if panicked {
			t.Errorf("objabi DecodeArg(lineEncodeArg(%q) = %q) panicked", s, enc)
			continue
		}
		// Both sides range over runes once encoding is needed, so invalid
		// UTF-8 only round-trips when it is passed through unchanged.
		if utf8.ValidString(s) && dec != s {
			t.Errorf("objabi DecodeArg(lineEncodeArg(%q)) = %q", s, dec)
		}
	}
}

// TestConformanceGCCDecode checks our Decode against go1.27.5 ParseArgs on
// every short file over the GCC alphabet, cmd/go's or not.
func TestConformanceGCCDecode(t *testing.T) {
	for _, s := range allStrings(gccAlphabet, 4) {
		want := objabi127.ParseArgs([]byte(s))
		got, err := GCCFormat.Decode([]byte(s))
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("GCCFormat.Decode(%q) = %q, %v; ParseArgs = %q", s, got, err, want)
		}
	}
}

// TestConformanceGCCEncodeArg checks that ParseArgs reads every encoded
// argument back as the original, alone and between others.
func TestConformanceGCCEncodeArg(t *testing.T) {
	for _, s := range allStrings(gccAlphabet, 3) {
		enc := gccEncodeArg(s)
		dec := objabi127.ParseArgs([]byte("x " + enc + "\ny\n"))
		// encodeArg ranges over runes once quoting is needed, so invalid
		// UTF-8 only round-trips when it is passed through unchanged.
		if want := []string{"x", s, "y"}; (utf8.ValidString(s) || enc == s) && !slices.Equal(dec, want) {
			t.Errorf("ParseArgs of gccEncodeArg(%q) = %q gives %q", s, enc, dec)
		}
	}
}

// TestConformanceWriteResponseFile checks, for both formats, that objabi
// reads every file we write exactly as ExpandArgs does, and that the
// arguments come back unchanged whenever the format can represent them.
func TestConformanceWriteResponseFile(t *testing.T) {
	check := func(t *testing.T, f Format, args []string, mustRoundTrip bool) {
		t.Helper()
		newArgs, cleanup, err := WriteResponseFile(f, args)
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		want := objabiExpand(t, f, newArgs)
		got, err := ExpandArgs(f, newArgs)
		if err != nil {
			t.Fatalf("%s: ExpandArgs of the file for %q: %v", f.Name(), args, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s file for %q: ExpandArgs = %q, objabi = %q", f.Name(), args, got, want)
		}
		if mustRoundTrip && !slices.Equal(want, args) {
			t.Errorf("%s: objabi reads the file for %q back as %q", f.Name(), args, want)
		}
	}

	t.Run("line generated", func(t *testing.T) {
		for _, s := range allStrings(lineAlphabet, 3) {
			check(t, LineFormat, []string{"compile", s}, false)
		}
	})
	t.Run("gcc generated", func(t *testing.T) {
		for _, s := range allStrings(gccAlphabet, 3) {
			check(t, GCCFormat, []string{"compile", s, "end"}, utf8.ValidString(s))
		}
	})
	lines := [][]string{
		{"compile", "-o", `C:\work\b001\_pkg_.a`, "-p", "main", "a.go"},
		{"link", `\\server\share\x`, `trailing\`, "-X=main.v=a\nb"},
		{"asm", "-a", "", "", "-b"},
		{"cgo", "héllo", `日本\語`, `a\r\nb`, `\n`},
		{"cover", `C:\Program Files\x "y"\z.go`, `$GOROOT`, "it's", "b"},
	}
	t.Run("line command lines", func(t *testing.T) {
		for _, args := range lines {
			check(t, LineFormat, args, true)
		}
		check(t, LineFormat, []string{"cover", "a\r", "b"}, false)
	})
	t.Run("gcc command lines", func(t *testing.T) {
		for _, args := range append(lines,
			[]string{"pack", " lead", "trail ", "cr\r", ""},
			[]string{"compile", "`x`", "tab\t", `"`, "'"},
		) {
			check(t, GCCFormat, args, true)
		}
	})
}

// TestConformanceExpandArgs checks ExpandArgs against objabi, for each
// format, on files written the way cmd/go and other writers do, including
// the edge cases of the format and nested files.
func TestConformanceExpandArgs(t *testing.T) {
	dir := t.TempDir()
	file := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o666); err != nil {
			t.Fatal(err)
		}
		return p
	}
	lineInner := file("line-inner", `x\\y`+"\nz\n")
	lineNested := file("line-nested", "first\n"+lineEncodeArg("@"+lineInner)+"\nlast\n")
	gccInner := file("gcc-inner", `"x y" 'z\' \q`+"\n")
	gccNested := file("gcc-nested", "first "+gccEncodeArg("@"+gccInner)+"\nlast\n")

	files := map[Format][]string{
		LineFormat: {
			lineInner,
			lineNested,
			file("line-deep", lineEncodeArg("@"+lineNested)+"\n"+lineEncodeArg("@"+lineInner)+"\n"),
			file("line-crlf", "-a\r\n"+`-b\nc`+"\r\n\r\n"),
			file("line-cr", "a\rb\r\nc"),
			file("line-empty", ""),
			file("line-blank", "  \r\n\t\n"),
			file("line-spaces", "  a  \n  b  \n"),
			file("line-middle", "a\n\nb\n"),
			file("line-trailingbs", `x\`+"\n"),
			file("line-unicode", "héllo\n"+`日本\\語`+"\n\xff\n"),
			file("line-nofinalnewline", "a\nb"),
		},
		GCCFormat: {
			gccInner,
			gccNested,
			file("gcc-deep", gccEncodeArg("@"+gccNested)+" "+gccEncodeArg("@"+gccInner)+"\n"),
			file("gcc-crlf", "-a\r\n\"b\\\r\nc\"\r\n\r\n"),
			file("gcc-continuation", "a\\\nb c\\\r\nd\n"),
			file("gcc-empty", ""),
			file("gcc-blank", "  \r\n\t\n"),
			file("gcc-quotes", `"" '' "a'b" 'a"b' "\$\`+"`"+`\\\"\x"`+"\n"),
			file("gcc-unterminated", `"open`),
			file("gcc-trailingbs", `x\`),
			file("gcc-windows", `"C:\\Program Files\\Go\\pkg\\tool\\compile.exe" -o "C:\\a b\\_pkg_.a"`+"\n"),
			file("gcc-unicode", "héllo \"日本\\\\語\" \xff\n"),
		},
	}
	for f, paths := range files {
		for _, p := range paths {
			for _, in := range [][]string{
				{"compile", "@" + p},
				{"@" + p},
				{"compile", "@" + p, "mid", "@" + p, "end"},
			} {
				want := objabiExpand(t, f, in)
				got, err := ExpandArgs(f, in)
				if err != nil {
					t.Errorf("ExpandArgs(%s, %q): %v", f.Name(), in, err)
					continue
				}
				if !slices.Equal(got, want) {
					t.Errorf("%s: ExpandArgs(%s) = %q, objabi = %q", filepath.Base(p), f.Name(), got, want)
				}
			}
		}
	}

	t.Run("no response file aliases input", func(t *testing.T) {
		for _, f := range formats {
			in := []string{"compile", "-o", "x"}
			want := objabiExpand(t, f, in)
			got, err := ExpandArgs(f, in)
			if err != nil {
				t.Fatal(err)
			}
			if &want[0] != &in[0] || &got[0] != &in[0] {
				t.Errorf("%s: objabi aliases: %v, ExpandArgs aliases: %v; want both", f.Name(), &want[0] == &in[0], &got[0] == &in[0])
			}
		}
	})
}
