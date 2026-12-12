package toolexec

// Response files let cmd/go pass a long tool command line as a single
// "@file" argument. This file ports the three pieces involved, byte for
// byte from Go 1.25.12, so that a file we write is read back unchanged by the
// real tools and a file cmd/go writes is read back unchanged by us:
//
//   - ExpandArgs reads them (objabi expandArgs / DecodeArg),
//   - NeedsResponseFile decides when one is needed (cmd/go useResponseFile),
//   - WriteResponseFile writes one (cmd/go passLongArgsInResponseFiles /
//     encodeArg).
//
// The gobuildd main entry expands "@file" arguments with ExpandArgs before
// dispatch, and Exec is the only place that writes a response file, so
// everything in between sees the full argv.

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
// every OS.
//
// Ported from go1.25.12 src/cmd/internal/sys/args.go ExecArgLengthLimit.
const ExecArgLengthLimit = 30 << 10

// responseFileTools lists the tools cmd/go passes response files to: the ones
// that parse flags with objabi.Flagparse and therefore understand "@file".
//
// Ported from go1.25.12 src/cmd/go/internal/work/exec.go useResponseFile
// (the switch on prog).
var responseFileTools = []string{"compile", "link", "cgo", "asm", "cover"}

// maxResponseFileDepth bounds the recursion of ExpandArgs. objabi has no
// bound and overflows the stack on a file that names itself; we return an
// error instead. No file cmd/go writes is ever nested.
const maxResponseFileDepth = 64

// ExpandArgs replaces every argument of the form "@path", at any position,
// with the arguments stored in the file at path, recursively. A relative path
// is resolved against the current directory.
//
// The file is read the way the Go tools read it: every "\r" is removed, the
// whole content is trimmed with strings.TrimSpace, the result is split on
// "\n", and each line is decoded ("\\" is a backslash, "\n" a newline). As a
// consequence an empty or all-whitespace file expands to one empty argument,
// and leading whitespace of the first line and trailing whitespace or empty
// lines at the end are lost.
//
// When args contains no "@" argument, ExpandArgs returns args itself.
// Unlike objabi, which exits or panics, it returns an error when a file
// cannot be read, a line holds a malformed escape, or nesting exceeds a fixed
// depth.
//
// Ported from go1.25.12 src/cmd/internal/objabi/flag.go expandArgs.
func ExpandArgs(args []string) ([]string, error) {
	return expandArgs(args, 0)
}

func expandArgs(in []string, depth int) ([]string, error) {
	// out is nil until we see a "@" argument.
	var out []string
	for i, s := range in {
		if strings.HasPrefix(s, "@") {
			if depth >= maxResponseFileDepth {
				return nil, fmt.Errorf("toolexec: response file %s: nested more than %d deep", s[1:], maxResponseFileDepth)
			}
			if out == nil {
				out = make([]string, 0, len(in)*2)
				out = append(out, in[:i]...)
			}
			slurp, err := os.ReadFile(s[1:])
			if err != nil {
				return nil, fmt.Errorf("toolexec: read response file: %w", err)
			}
			lines := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(slurp), "\r", "")), "\n")
			for j, line := range lines {
				arg, err := decodeArg(line)
				if err != nil {
					return nil, fmt.Errorf("toolexec: response file %s, argument %d: %w", s[1:], j+1, err)
				}
				lines[j] = arg
			}
			sub, err := expandArgs(lines, depth+1)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		} else if out != nil {
			out = append(out, s)
		}
	}
	if out == nil {
		return in, nil
	}
	return out, nil
}

// decodeArg decodes one response file line. A backslash followed by anything
// other than a backslash or "n" is an error; a lone trailing backslash is
// dropped, as objabi does. Like objabi it ranges over runes, so an argument
// that needs decoding has invalid UTF-8 replaced with U+FFFD.
//
// Ported from go1.25.12 src/cmd/internal/objabi/flag.go DecodeArg, returning
// an error where it panics.
func decodeArg(arg string) (string, error) {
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

// encodeArg encodes an argument for a response file: an argument without a
// backslash or newline is returned unchanged, otherwise "\" becomes "\\" and
// a newline becomes "\n".
//
// Ported from go1.25.12 src/cmd/go/internal/work/exec.go encodeArg.
func encodeArg(arg string) string {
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

// NeedsResponseFile reports whether cmd/go would pass args to the program at
// path in a response file. args is the full argv, argv[0] included, as in
// exec.Cmd.Args. The program must be one of compile, link, cgo, asm or cover,
// named by filepath.Base(path) with a ".exe" suffix removed (case-sensitively,
// as cmd/go does), and the sum of len(arg) over args must exceed
// ExecArgLengthLimit. cmd/go's random use of response files on Go builders
// (GO_BUILDER_NAME) is deliberately not ported.
//
// Ported from go1.25.12 src/cmd/go/internal/work/exec.go useResponseFile and
// the argLen sum in passLongArgsInResponseFiles.
func NeedsResponseFile(path string, args []string) bool {
	prog := strings.TrimSuffix(filepath.Base(path), ".exe")
	if !slices.Contains(responseFileTools, prog) {
		return false
	}
	argLen := 0
	for _, arg := range args {
		argLen += len(arg)
	}
	return argLen > ExecArgLengthLimit
}

// WriteResponseFile writes args[1:] to a new file from
// os.CreateTemp("", "gobuildd-args"), one encoded argument per line, each
// terminated by "\n". It returns the replacement argv {args[0], "@"+name} and
// a cleanup func that removes the file; call it once the tool has exited. On
// error no file is left behind.
//
// Because readers trim the whole file, arguments that begin or end the list
// with whitespace, trailing empty arguments, and an empty args[1:] (read back
// as one empty argument) do not round-trip; that is cmd/go's format, not ours.
//
// Ported from go1.25.12 src/cmd/go/internal/work/exec.go
// passLongArgsInResponseFiles.
func WriteResponseFile(args []string) (newArgs []string, cleanup func() error, err error) {
	if len(args) == 0 {
		return nil, nil, errors.New("toolexec: write response file: empty argv")
	}
	var buf bytes.Buffer
	for _, arg := range args[1:] {
		buf.WriteString(encodeArg(arg))
		buf.WriteByte('\n')
	}

	f, err := os.CreateTemp("", "gobuildd-args")
	if err != nil {
		return nil, nil, fmt.Errorf("toolexec: write response file: %w", err)
	}
	name := f.Name()
	if _, err := f.Write(buf.Bytes()); err != nil {
		f.Close()
		os.Remove(name)
		return nil, nil, fmt.Errorf("toolexec: write response file: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(name)
		return nil, nil, fmt.Errorf("toolexec: write response file: %w", err)
	}
	return []string{args[0], "@" + name}, func() error { return os.Remove(name) }, nil
}
