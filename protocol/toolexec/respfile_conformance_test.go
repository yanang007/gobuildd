package toolexec

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"unicode/utf8"

	"github.com/yanang007/gobuildd/protocol/toolexec/testdata/objabi"
)

// The tests in this file check our response file code against a verbatim
// copy of go1.25.12 src/cmd/internal/objabi/flag.go expandArgs and DecodeArg,
// kept in testdata/objabi.

// conformanceAlphabet covers every character the encoding and decoding treat
// specially, plus plain, multi-byte and invalid UTF-8 input.
var conformanceAlphabet = []string{"a", "n", `\`, "\n", "\r", " ", "é", "\xff"}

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

// objabiDecode runs objabi.DecodeArg and reports whether it panicked.
func objabiDecode(s string) (out string, panicked bool) {
	defer func() {
		if recover() != nil {
			panicked = true
		}
	}()
	return objabi.DecodeArg(s), false
}

// objabiExpand runs objabi's expandArgs, failing the test if it panics. It
// must only be given files that exist: on a read error objabi calls
// log.Fatal.
func objabiExpand(t *testing.T, in []string) []string {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("objabi expandArgs(%q) panicked: %v", in, r)
		}
	}()
	return objabi.ExpandArgs(in)
}

func TestConformanceDecodeArg(t *testing.T) {
	for _, s := range allStrings(conformanceAlphabet, 4) {
		want, panicked := objabiDecode(s)
		got, err := decodeArg(s)
		switch {
		case panicked && err == nil:
			t.Errorf("decodeArg(%q) = %q, want an error where objabi panics", s, got)
		case !panicked && err != nil:
			t.Errorf("decodeArg(%q) error %v, objabi decodes it to %q", s, err, want)
		case !panicked && got != want:
			t.Errorf("decodeArg(%q) = %q, objabi = %q", s, got, want)
		}
	}
}

func TestConformanceEncodeArg(t *testing.T) {
	for _, s := range allStrings(conformanceAlphabet, 4) {
		enc := encodeArg(s)
		if slices.Contains([]byte(enc), '\n') {
			t.Errorf("encodeArg(%q) = %q contains a newline", s, enc)
		}
		dec, panicked := objabiDecode(enc)
		if panicked {
			t.Errorf("objabi DecodeArg(encodeArg(%q) = %q) panicked", s, enc)
			continue
		}
		// Both sides range over runes once encoding is needed, so invalid
		// UTF-8 only round-trips when it is passed through unchanged.
		if utf8.ValidString(s) && dec != s {
			t.Errorf("objabi DecodeArg(encodeArg(%q)) = %q", s, dec)
		}
	}
}

// TestConformanceWriteResponseFile checks that objabi reads every file we
// write exactly as ExpandArgs does, and that the arguments come back
// unchanged whenever cmd/go's format can represent them.
func TestConformanceWriteResponseFile(t *testing.T) {
	check := func(t *testing.T, args []string, mustRoundTrip bool) {
		t.Helper()
		newArgs, cleanup, err := WriteResponseFile(args)
		if err != nil {
			t.Fatal(err)
		}
		defer cleanup()
		want := objabiExpand(t, newArgs)
		got, err := ExpandArgs(newArgs)
		if err != nil {
			t.Fatalf("ExpandArgs of the file for %q: %v", args, err)
		}
		if !slices.Equal(got, want) {
			t.Errorf("file for %q: ExpandArgs = %q, objabi = %q", args, got, want)
		}
		if mustRoundTrip && !slices.Equal(want, args) {
			t.Errorf("objabi reads the file for %q back as %q", args, want)
		}
	}

	t.Run("generated", func(t *testing.T) {
		for _, s := range allStrings(conformanceAlphabet, 3) {
			check(t, []string{"compile", s}, false)
		}
	})
	t.Run("command lines", func(t *testing.T) {
		for _, args := range [][]string{
			{"compile", "-o", `C:\work\b001\_pkg_.a`, "-p", "main", "a.go"},
			{"link", `\\server\share\x`, `trailing\`, "-X=main.v=a\nb"},
			{"asm", "-a", "", "", "-b"},
			{"cgo", "héllo", `日本\語`, `a\r\nb`, `\n`},
			{"cover", "a\r", "b"},
		} {
			check(t, args, args[len(args)-1] != "" && !slices.ContainsFunc(args, func(s string) bool {
				return len(s) > 0 && s[len(s)-1] == '\r'
			}))
		}
	})
}

// TestConformanceExpandArgs checks ExpandArgs against objabi on files written
// the way cmd/go and other writers do, including the edge cases of the
// format.
func TestConformanceExpandArgs(t *testing.T) {
	dir := t.TempDir()
	file := func(name, content string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(content), 0o666); err != nil {
			t.Fatal(err)
		}
		return p
	}
	inner := file("inner", `x\\y`+"\nz\n")
	nested := file("nested", "first\n"+encodeArg("@"+inner)+"\nlast\n")
	paths := []string{
		inner,
		nested,
		file("deep", encodeArg("@"+nested)+"\n"+encodeArg("@"+inner)+"\n"),
		file("crlf", "-a\r\n"+`-b\nc`+"\r\n\r\n"),
		file("cr", "a\rb\r\nc"),
		file("empty", ""),
		file("blank", "  \r\n\t\n"),
		file("spaces", "  a  \n  b  \n"),
		file("middle", "a\n\nb\n"),
		file("trailingbs", `x\`+"\n"),
		file("unicode", "héllo\n"+`日本\\語`+"\n\xff\n"),
		file("nofinalnewline", "a\nb"),
	}
	for _, p := range paths {
		for _, in := range [][]string{
			{"compile", "@" + p},
			{"@" + p},
			{"compile", "@" + p, "mid", "@" + p, "end"},
		} {
			want := objabiExpand(t, in)
			got, err := ExpandArgs(in)
			if err != nil {
				t.Errorf("ExpandArgs(%q): %v", in, err)
				continue
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s: ExpandArgs = %q, objabi = %q", filepath.Base(p), got, want)
			}
		}
	}

	t.Run("no response file aliases input", func(t *testing.T) {
		in := []string{"compile", "-o", "x"}
		want := objabiExpand(t, in)
		got, err := ExpandArgs(in)
		if err != nil {
			t.Fatal(err)
		}
		if &want[0] != &in[0] || &got[0] != &in[0] {
			t.Errorf("objabi aliases: %v, ExpandArgs aliases: %v; want both", &want[0] == &in[0], &got[0] == &in[0])
		}
	})
}
