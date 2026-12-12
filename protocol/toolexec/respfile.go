package toolexec

// Response files let cmd/go pass a long tool command line as a single
// "@file" argument. Go 1.27 changed their format, the encoder and the list
// of tools that get them together, so this file ports both versions behind
// the Format interface, byte for byte, so that a file we write is read back
// unchanged by the real tools and a file cmd/go writes is read back
// unchanged by us:
//
//   - LineFormat, for Go 1.26 and earlier, from go1.25.12,
//   - GCCFormat, for Go 1.27 and later, from go1.27.5.
//
// ForGoVersion picks the format of a Go version and Detect guesses it from a
// file's content. The gobuildd main entry expands "@file" arguments with
// ExpandArgs before dispatch, and Exec is the only place that writes a
// response file, so everything in between sees the full argv.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ExecArgLengthLimit is the number of argument bytes above which cmd/go passes
// a tool's arguments in a response file. It is the plain sum of len(arg) over
// the whole argv, argv[0] included, with no separators, and it is the same on
// every OS and in both formats.
//
// Ported from go1.25.12 and go1.27.5 src/cmd/internal/sys/args.go
// ExecArgLengthLimit (unchanged between them).
const ExecArgLengthLimit = 30 << 10

// GoVersionEnv names the variable holding the Go version (`go env
// GOVERSION`) of the go command that wrote the response files gobuildd gets.
// trace exec sets it whenever it injects -toolexec; cmd/go passes it on.
const GoVersionEnv = "GOBUILDD_GO_VERSION"

// toolexecSubcommand is the gobuildd subcommand an injected -toolexec runs.
// cmd/go writes the whole toolexec command line after argv[0] to the
// response file, so the file of a tool run through "<alias> toolexec" starts
// with this word, followed by the real tool's path.
const toolexecSubcommand = "toolexec"

// Format is one version of cmd/go's response file format.
type Format interface {
	// Name names the format in messages: "line" or "gcc".
	Name() string
	// Decode returns the arguments stored in a response file's content. It
	// does not expand nested "@file" arguments.
	Decode(data []byte) ([]string, error)
	// Encode returns the content of a response file holding args.
	Encode(args []string) []byte
	// UsesResponseFile reports whether cmd/go passes response files to the
	// tool with base name tool, ".exe" already removed.
	UsesResponseFile(tool string) bool
	// Sniff reports whether data looks like a file cmd/go wrote in this
	// format: it decodes without error and the first argument, after a
	// leading "toolexec" subcommand, names an existing regular file. It
	// returns the decoded arguments.
	Sniff(data []byte) ([]string, bool)
}

var (
	// LineFormat is the format of Go 1.26 and earlier: one escaped argument
	// per line.
	LineFormat Format = lineFormat{}
	// GCCFormat is the format of Go 1.27 and later: GCC-style quoting.
	GCCFormat Format = gccFormat{}
)

// lineFormatTools lists the tools cmd/go passes line format response files
// to: the ones that parse flags with objabi.Flagparse.
//
// Ported from go1.25.12 src/cmd/go/internal/work/exec.go useResponseFile
// (the switch on prog).
var lineFormatTools = []string{"compile", "link", "cgo", "asm", "cover"}

// gccFormatTools lists the tools cmd/go passes GCC format response files to.
//
// Ported from go1.27.5 src/cmd/go/internal/work/exec.go useResponseFile
// (the switch on prog).
var gccFormatTools = []string{"compile", "link", "cgo", "asm", "cover", "pack"}

// ForGoVersion returns the format of the Go version v, as printed by
// `go env GOVERSION` or runtime/debug.BuildInfo.GoVersion: GCCFormat for Go
// 1.27 and later, LineFormat below that. Prereleases and suffixes count as
// their release: go1.27rc1 and "go1.27.5 X:jsonv2" are GCC format. A devel
// version is read by the release it names ("devel go1.28-abc ..."); one
// that names none is a development tip, newer than every release, so
// GCCFormat. Any other string is an error.
func ForGoVersion(v string) (Format, error) {
	fields := strings.Fields(v)
	if len(fields) == 0 {
		return nil, fmt.Errorf("toolexec: empty Go version")
	}
	f := fields[0]
	if f == "devel" {
		if len(fields) < 2 || !strings.HasPrefix(fields[1], "go") {
			return GCCFormat, nil
		}
		f = fields[1]
	}
	major, minor, ok := parseGoVersion(f)
	if !ok {
		return nil, fmt.Errorf("toolexec: unparsable Go version %q", v)
	}
	if major > 1 || minor >= 27 {
		return GCCFormat, nil
	}
	return LineFormat, nil
}

// parseGoVersion parses "go<major>[.<minor>]" followed by nothing or by a
// patch, prerelease or devel suffix (".5", "rc1", "beta1", "-abc").
func parseGoVersion(s string) (major, minor int, ok bool) {
	rest, ok := strings.CutPrefix(s, "go")
	if !ok {
		return 0, 0, false
	}
	if major, rest, ok = leadingInt(rest); !ok {
		return 0, 0, false
	}
	if r, dot := strings.CutPrefix(rest, "."); dot {
		if minor, rest, ok = leadingInt(r); !ok {
			return 0, 0, false
		}
	}
	for _, p := range []string{"", ".", "rc", "beta", "-"} {
		if p == "" && rest == "" || p != "" && strings.HasPrefix(rest, p) {
			return major, minor, true
		}
	}
	return 0, 0, false
}

// leadingInt parses the decimal digits at the start of s.
func leadingInt(s string) (n int, rest string, ok bool) {
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' && i < 9 {
		n = n*10 + int(s[i]-'0')
		i++
	}
	return n, s[i:], i > 0
}

// EnvFormat returns the format of the Go version v, the value of
// GoVersionEnv, or nil when v is empty or cannot be parsed, so the caller
// detects the format instead.
func EnvFormat(v string) Format {
	if v == "" {
		return nil
	}
	f, err := ForGoVersion(v)
	if err != nil {
		return nil
	}
	return f
}

// AllFormats lists every response file format, oldest first, the order
// DetectAmong expects. Detect is DetectAmong(data, AllFormats...).
var AllFormats = []Format{LineFormat, GCCFormat}

// Detect guesses the format of a response file from its content among
// AllFormats; see DetectAmong.
func Detect(data []byte) (Format, []string, error) {
	return DetectAmong(data, AllFormats...)
}

// DetectAmong guesses the format of a response file from its content among
// formats, given oldest first, and returns it with the decoded arguments.
//
// Each format's Sniff is tried. When one succeeds it wins, and when all that
// succeed agree on the arguments the newest of them does. When they
// disagree, the newest one whose Encode gives back data byte for byte wins:
// a file cmd/go wrote always round-trips in its own format, and an older
// format, whose encoding changes fewer bytes, often round-trips a newer
// format's file too, so newer goes first. With LineFormat and GCCFormat
// this picks GCCFormat whenever it round-trips, and is wrong only for a Go
// 1.26 file holding an argument that itself is a double-quoted string
// needing GCC quoting, or a Go 1.27 file whose quoted arguments hold
// invalid UTF-8.
//
// When no format sniffs, or the ones that do disagree and none round-trips,
// DetectAmong returns an error naming GoVersionEnv.
func DetectAmong(data []byte, formats ...Format) (Format, []string, error) {
	type candidate struct {
		f    Format
		args []string
	}
	var sniffed []candidate
	for _, f := range formats {
		if args, ok := f.Sniff(data); ok {
			sniffed = append(sniffed, candidate{f, args})
		}
	}
	if len(sniffed) == 0 {
		return nil, nil, fmt.Errorf("matches none of the formats %s; set %s to the version of the go command that wrote it",
			formatNames(formats), GoVersionEnv)
	}
	newest := sniffed[len(sniffed)-1]
	if !slices.ContainsFunc(sniffed, func(c candidate) bool { return !slices.Equal(c.args, newest.args) }) {
		return newest.f, newest.args, nil
	}
	for i := len(sniffed) - 1; i >= 0; i-- {
		if c := sniffed[i]; bytes.Equal(c.f.Encode(c.args), data) {
			return c.f, c.args, nil
		}
	}
	names := make([]Format, len(sniffed))
	for i, c := range sniffed {
		names[i] = c.f
	}
	return nil, nil, fmt.Errorf("reads differently in the formats %s and none writes it back unchanged; set %s to the version of the go command that wrote it",
		formatNames(names), GoVersionEnv)
}

// formatNames joins the names of formats with ", " for messages.
func formatNames(formats []Format) string {
	names := make([]string, len(formats))
	for i, f := range formats {
		names[i] = f.Name()
	}
	return strings.Join(names, ", ")
}

// sniff implements Format.Sniff for f.
func sniff(f Format, data []byte) ([]string, bool) {
	args, err := f.Decode(data)
	if err != nil {
		return nil, false
	}
	tool := args
	if len(tool) > 0 && tool[0] == toolexecSubcommand {
		tool = tool[1:]
	}
	if len(tool) == 0 || tool[0] == "" {
		return nil, false
	}
	fi, err := os.Stat(tool[0])
	if err != nil || !fi.Mode().IsRegular() {
		return nil, false
	}
	return args, true
}

// maxResponseFileDepth bounds the recursion of ExpandArgs. objabi has no
// bound and overflows the stack on a file that names itself; we return an
// error instead. No file cmd/go writes is ever nested.
const maxResponseFileDepth = 64

// ExpandArgs replaces every argument of the form "@path", at any position,
// with the arguments stored in the file at path, recursively, as the Go
// tools do. A relative path is resolved against the current directory.
//
// Each file is decoded with f; when f is nil, each "@path" of args is
// decoded with the format Detect finds for it. A nested file is decoded with
// the format of the file that names it.
//
// When args contains no "@" argument, ExpandArgs returns args itself.
// Unlike objabi, which exits or panics, it returns an error when a file
// cannot be read or decoded, its format cannot be detected, or nesting
// exceeds a fixed depth.
//
// Ported from go1.25.12 and go1.27.5 src/cmd/internal/objabi/flag.go
// expandArgs.
func ExpandArgs(f Format, args []string) ([]string, error) {
	return expandArgs(f, args, 0)
}

func expandArgs(f Format, in []string, depth int) ([]string, error) {
	// out is nil until we see a "@" argument.
	var out []string
	for i, s := range in {
		if !strings.HasPrefix(s, "@") {
			if out != nil {
				out = append(out, s)
			}
			continue
		}
		name := s[1:]
		if depth >= maxResponseFileDepth {
			return nil, fmt.Errorf("toolexec: response file %s: nested more than %d deep", name, maxResponseFileDepth)
		}
		if out == nil {
			out = make([]string, 0, len(in)*2)
			out = append(out, in[:i]...)
		}
		data, err := os.ReadFile(name)
		if err != nil {
			return nil, fmt.Errorf("toolexec: read response file: %w", err)
		}
		ff := f
		var args []string
		if ff == nil {
			ff, args, err = Detect(data)
		} else {
			args, err = ff.Decode(data)
		}
		if err != nil {
			return nil, fmt.Errorf("toolexec: response file %s: %w", name, err)
		}
		sub, err := expandArgs(ff, args, depth+1)
		if err != nil {
			return nil, err
		}
		out = append(out, sub...)
	}
	if out == nil {
		return in, nil
	}
	return out, nil
}

// NeedsResponseFile reports whether cmd/go, writing format f, would pass
// args to the program at path in a response file. args is the full argv,
// argv[0] included, as in exec.Cmd.Args. f.UsesResponseFile must accept
// filepath.Base(path) with a ".exe" suffix removed (case-sensitively, as
// cmd/go does), and the sum of len(arg) over args must exceed
// ExecArgLengthLimit. cmd/go's random use of response files on Go builders
// (GO_BUILDER_NAME) is deliberately not ported.
//
// Ported from go1.25.12 and go1.27.5 src/cmd/go/internal/work/exec.go
// useResponseFile and the argLen sum in passLongArgsInResponseFiles.
func NeedsResponseFile(f Format, path string, args []string) bool {
	if !f.UsesResponseFile(strings.TrimSuffix(filepath.Base(path), ".exe")) {
		return false
	}
	argLen := 0
	for _, arg := range args {
		argLen += len(arg)
	}
	return argLen > ExecArgLengthLimit
}

// WriteResponseFile writes f.Encode(args[1:]) to a new file from
// os.CreateTemp("", "gobuildd-args"). It returns the replacement argv
// {args[0], "@"+name} and a cleanup func that removes the file; call it
// once the tool has exited. On error no file is left behind.
//
// Ported from go1.25.12 and go1.27.5 src/cmd/go/internal/work/exec.go
// passLongArgsInResponseFiles.
func WriteResponseFile(f Format, args []string) (newArgs []string, cleanup func() error, err error) {
	if len(args) == 0 {
		return nil, nil, errors.New("toolexec: write response file: empty argv")
	}
	data := f.Encode(args[1:])
	tf, err := os.CreateTemp("", "gobuildd-args")
	if err != nil {
		return nil, nil, fmt.Errorf("toolexec: write response file: %w", err)
	}
	name := tf.Name()
	if _, err := tf.Write(data); err != nil {
		tf.Close()
		os.Remove(name)
		return nil, nil, fmt.Errorf("toolexec: write response file: %w", err)
	}
	if err := tf.Close(); err != nil {
		os.Remove(name)
		return nil, nil, fmt.Errorf("toolexec: write response file: %w", err)
	}
	return []string{args[0], "@" + name}, func() error { return os.Remove(name) }, nil
}

// encodeLines writes each argument encoded by enc and terminated by "\n",
// as passLongArgsInResponseFiles does in both versions.
func encodeLines(args []string, enc func(string) string) []byte {
	var buf bytes.Buffer
	for _, arg := range args {
		buf.WriteString(enc(arg))
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// lineFormat is the response file format of Go 1.26 and earlier.
type lineFormat struct{}

func (lineFormat) Name() string { return "line" }

// Decode reads the file the way the go1.25.12 tools do: every "\r" is
// removed, the whole content is trimmed with strings.TrimSpace, the result
// is split on "\n", and each line is decoded ("\\" is a backslash, "\n" a
// newline). As a consequence an empty or all-whitespace file decodes to one
// empty argument, and leading whitespace of the first line and trailing
// whitespace or empty lines at the end are lost.
//
// Ported from go1.25.12 src/cmd/internal/objabi/flag.go expandArgs.
func (lineFormat) Decode(data []byte) ([]string, error) {
	lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(data), "\r", "")), "\n")
	for j, line := range lines {
		arg, err := lineDecodeArg(line)
		if err != nil {
			return nil, fmt.Errorf("argument %d: %w", j+1, err)
		}
		lines[j] = arg
	}
	return lines, nil
}

// Encode writes one encoded argument per line. Because readers trim the
// whole file, arguments that begin or end the list with whitespace,
// trailing empty arguments, and an empty list (read back as one empty
// argument) do not round-trip; that is cmd/go's format, not ours.
func (lineFormat) Encode(args []string) []byte { return encodeLines(args, lineEncodeArg) }

func (lineFormat) UsesResponseFile(tool string) bool { return slices.Contains(lineFormatTools, tool) }

func (f lineFormat) Sniff(data []byte) ([]string, bool) { return sniff(f, data) }

// lineDecodeArg decodes one line format line. A backslash followed by
// anything other than a backslash or "n" is an error; a lone trailing
// backslash is dropped, as objabi does. Like objabi it ranges over runes, so
// an argument that needs decoding has invalid UTF-8 replaced with U+FFFD.
//
// Ported from go1.25.12 src/cmd/internal/objabi/flag.go DecodeArg, returning
// an error where it panics.
func lineDecodeArg(arg string) (string, error) {
	// If no encoding, fastpath out.
	if !strings.ContainsAny(arg, "\\\n") {
		return arg, nil
	}

	var b strings.Builder
	var wasBS bool
	for _, r := range arg {
		if wasBS {
			switch r {
			case '\\':
				b.WriteByte('\\')
			case 'n':
				b.WriteByte('\n')
			default:
				return "", fmt.Errorf("malformed escape \\%c", r)
			}
		} else if r == '\\' {
			wasBS = true
			continue
		} else {
			b.WriteRune(r)
		}
		wasBS = false
	}
	return b.String(), nil
}

// lineEncodeArg encodes an argument for a line format file: an argument
// without a backslash or newline is returned unchanged, otherwise "\"
// becomes "\\" and a newline becomes "\n".
//
// Ported from go1.25.12 src/cmd/go/internal/work/exec.go encodeArg.
func lineEncodeArg(arg string) string {
	// If there aren't any characters we need to reencode, fastpath out.
	if !strings.ContainsAny(arg, "\\\n") {
		return arg
	}
	var b strings.Builder
	for _, r := range arg {
		switch r {
		case '\\':
			b.WriteByte('\\')
			b.WriteByte('\\')
		case '\n':
			b.WriteByte('\\')
			b.WriteByte('n')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// gccFormat is the response file format of Go 1.27 and later.
type gccFormat struct{}

func (gccFormat) Name() string { return "gcc" }

// Decode never fails: every byte string is a valid GCC format file.
func (gccFormat) Decode(data []byte) ([]string, error) { return gccParseArgs(data), nil }

// Encode writes one encoded argument per line. Every argument round-trips
// except invalid UTF-8 inside an argument that needs quoting, which
// encodeArg replaces with U+FFFD as cmd/go does.
func (gccFormat) Encode(args []string) []byte { return encodeLines(args, gccEncodeArg) }

func (gccFormat) UsesResponseFile(tool string) bool { return slices.Contains(gccFormatTools, tool) }

func (f gccFormat) Sniff(data []byte) ([]string, bool) { return sniff(f, data) }

// gccParseArgs parses response file content into arguments using
// GCC-compatible rules. Arguments are separated by whitespace. Single quotes
// preserve content literally. Double quotes allow escape sequences: \\, \",
// \$, \`, and backslash-newline for line continuation (both LF and CRLF).
// Outside quotes, backslash escapes the next character, backslash-newline is
// line continuation (both LF and CRLF).
//
// Ported from go1.27.5 src/cmd/internal/objabi/flag.go ParseArgs.
func gccParseArgs(s []byte) []string {
	var args []string
	var arg strings.Builder
	hasArg := false // tracks if we've started an argument (for empty quotes)
	inSingleQuote := false
	inDoubleQuote := false
	i := 0

	for i < len(s) {
		c := s[i]

		if inSingleQuote {
			if c == '\'' {
				inSingleQuote = false
			} else {
				arg.WriteByte(c) // No escape processing in single quotes
			}
			i++
			continue
		}

		if inDoubleQuote {
			if c == '\\' && i+1 < len(s) {
				next := s[i+1]
				switch next {
				case '\\':
					arg.WriteByte('\\')
					i += 2
				case '"':
					arg.WriteByte('"')
					i += 2
				case '$':
					arg.WriteByte('$')
					i += 2
				case '`':
					arg.WriteByte('`')
					i += 2
				case '\n':
					// Line continuation - skip backslash and newline
					i += 2
				case '\r':
					// Line continuation for CRLF - skip backslash, CR, and LF
					if i+2 < len(s) && s[i+2] == '\n' {
						i += 3
					} else {
						arg.WriteByte(c)
						i++
					}
				default:
					// Unknown escape - keep backslash and char
					arg.WriteByte(c)
					i++
				}
			} else if c == '"' {
				inDoubleQuote = false
				i++
			} else {
				arg.WriteByte(c)
				i++
			}
			continue
		}

		// Normal mode (outside quotes)
		switch c {
		case ' ', '\t', '\n', '\r':
			if arg.Len() > 0 || hasArg {
				args = append(args, arg.String())
				arg.Reset()
				hasArg = false
			}
		case '\'':
			inSingleQuote = true
			hasArg = true // Empty quotes still produce an arg
		case '"':
			inDoubleQuote = true
			hasArg = true // Empty quotes still produce an arg
		case '\\':
			// Backslash escapes the next character outside quotes.
			// Backslash-newline is line continuation (handles both LF and CRLF).
			if i+1 < len(s) {
				next := s[i+1]
				if next == '\n' {
					i += 2
					continue
				}
				if next == '\r' && i+2 < len(s) && s[i+2] == '\n' {
					i += 3
					continue
				}
				// Backslash escapes the next character
				arg.WriteByte(next)
				hasArg = true
				i += 2
				continue
			}
			// Trailing backslash at end of input — consumed and discarded
			i++
			continue
		default:
			arg.WriteByte(c)
		}
		i++
	}

	// Don't forget the last argument
	if arg.Len() > 0 || hasArg {
		args = append(args, arg.String())
	}

	return args
}

// gccEncodeArg encodes an argument for response file writing using
// GCC-compatible format. Arguments containing special characters are
// wrapped in double quotes with escapes.
//
// Ported from go1.27.5 src/cmd/go/internal/work/exec.go encodeArg.
func gccEncodeArg(arg string) string {
	// Empty string must be quoted to preserve it.
	if arg == "" {
		return `""`
	}
	// If no special characters, return as-is.
	if !strings.ContainsAny(arg, " \t\n\r'\"\\$`") {
		return arg
	}

	// Use double quotes and escape special chars.
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range arg {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '$':
			b.WriteString(`\$`)
		case '`':
			b.WriteString("\\`")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}
