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
// The wrapper expands files using the calling Go version before building
// the invocation. Exec chooses the output format from the tool binary.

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

// maxResponseFileDepth bounds the recursion of ExpandArgs. objabi has no
// bound and overflows the stack on a file that names itself; we return an
// error instead. No file cmd/go writes is ever nested.
const maxResponseFileDepth = 64

// ExpandArgs replaces every argument of the form "@path", at any position,
// with the arguments stored in the file at path, recursively, as the Go
// tools do. A relative path is resolved against the current directory.
//
// All files, including nested files, use f. A response file requires a
// non-nil format. Arguments without a file are returned unchanged.
// Read errors, decoding errors and excessive nesting return an error.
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
		if f == nil {
			return nil, errors.New("toolexec: response file requires a format")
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
		args, err := f.Decode(data)
		if err != nil {
			return nil, fmt.Errorf("toolexec: response file %s: %w", name, err)
		}
		sub, err := expandArgs(f, args, depth+1)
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
