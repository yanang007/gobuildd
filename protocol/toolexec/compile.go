package toolexec

import (
	"errors"
	"fmt"
	"path"
	"strings"
)

// flagKind classifies one compile flag.
type flagKind int

const (
	// flagBool is a flag that takes no value, such as -pack.
	flagBool flagKind = iota
	// flagValue is a flag that always takes a value, such as -p.
	flagValue
	// flagOptional is a flag that may be passed bare or as -flag=value,
	// such as -dwarf, which go passes as -dwarf=false.
	flagOptional
	// flagInput is a flag whose value is a file compile reads.
	flagInput
	// flagOutput is a flag whose value is a file compile writes.
	flagOutput
	// flagPath is a flag whose value names other files compile reads or
	// writes (a directory, a profile, a second object file). The model does
	// not map them, so a compile using one is not dispatchable.
	flagPath
)

// compileFlags is the compile flag table for the Go versions this package
// knows. A flag not listed here is unknown, which makes an invocation
// non-dispatchable: a newer Go that adds a flag fails closed rather than
// being dispatched with an argument the model does not understand.
//
// The table was checked against the compile of go1.25.12, go1.26.11 and
// go1.27.4. go only passes a subset of these flags, but every flag compile
// accepts is listed so that a build using one of the others still parses.
var compileFlags = map[string]flagKind{
	// inputs: files compile reads
	"-importcfg":   flagInput,
	"-embedcfg":    flagInput,
	"-symabis":     flagInput,
	"-pgoprofile":  flagInput,
	"-coveragecfg": flagInput,

	// outputs: files compile writes
	"-o":      flagOutput,
	"-asmhdr": flagOutput,

	// values
	"-p":              flagValue,
	"-lang":           flagValue,
	"-buildid":        flagValue,
	"-goversion":      flagValue,
	"-trimpath":       flagValue,
	"-D":              flagPath, // directory for local imports
	"-I":              flagPath, // directory searched for imports
	"-d":              flagValue,
	"-importmap":      flagValue,
	"-installsuffix":  flagValue,
	"-linkobj":        flagPath, // writes a second object file
	"-spectre":        flagValue,
	"-json":           flagPath, // version,destination: may name a file
	"-bench":          flagPath,
	"-blockprofile":   flagPath,
	"-cpuprofile":     flagPath,
	"-memprofile":     flagPath,
	"-memprofilerate": flagValue,
	"-mutexprofile":   flagPath,
	"-traceprofile":   flagPath,
	"-gendwarfinl":    flagValue,
	"-c":              flagValue,

	// flags that take an optional value; go passes most of them bare
	"-complete":           flagBool,
	"-nolocalimports":     flagBool,
	"-pack":               flagBool,
	"-dwarf":              flagOptional,
	"-race":               flagOptional,
	"-msan":               flagOptional,
	"-asan":               flagOptional,
	"-shared":             flagOptional,
	"-dynlink":            flagOptional,
	"-linkshared":         flagOptional,
	"-std":                flagBool,
	"-e":                  flagOptional,
	"-l":                  flagOptional,
	"-N":                  flagOptional,
	"-S":                  flagOptional,
	"-w":                  flagOptional,
	"-W":                  flagOptional,
	"-wb":                 flagOptional,
	"-smallframes":        flagOptional,
	"-clobberdead":        flagOptional,
	"-clobberdeadreg":     flagOptional,
	"-dwarflocationlists": flagOptional,
	"-dwarfbasentries":    flagOptional,
	"-errorurl":           flagOptional,
	"-h":                  flagOptional,
	"-m":                  flagOptional,
	"-t":                  flagOptional,
	"-v":                  flagOptional,
}

// Compile is a parsed compile invocation.
type Compile struct {
	// Package is the value of -p.
	Package string
	// Lang is the value of -lang.
	Lang string
	// GoVersion is the value of -goversion.
	GoVersion string
	// BuildID is the value of -buildid.
	BuildID string

	// Output is the file named by -o.
	Output string
	// Asmhdr is the file named by -asmhdr, empty when absent.
	Asmhdr string

	// Inputs names the files compile reads, by flag.
	Importcfg   string
	Embedcfg    string
	Symabis     string
	PGOProfile  string
	Coveragecfg string

	// Sources are the positional source files, in order.
	Sources []string

	// Trimpath is the parsed -trimpath rules, in order.
	Trimpath []TrimpathRule

	// Flags is every flag in order, classified.
	Flags []CompileFlag
}

// CompileFlag is one flag of a compile invocation.
type CompileFlag struct {
	Name  string   // flag name, e.g. "-p"
	Value string   // flag value; empty for a boolean flag
	Kind  flagKind // input, output or value
}

// TrimpathRule is one prefix => replacement pair from -trimpath.
type TrimpathRule struct {
	Prefix      string
	Replacement string
}

// CutPathPrefix reports whether the rule prefix is a path prefix of s and returns
// the rest. It mirrors hasPathPrefix in cmd/internal/objabi, which compile
// uses for -trimpath: "/" and "\" are alike, ASCII case is ignored on every
// OS, and s must end or continue with a separator right after prefix, so a
// prefix that itself ends in a separator matches no file.
func (r TrimpathRule) CutPathPrefix(s string) (string, bool) {
	prefix := r.Prefix
	if len(prefix) > len(s) {
		return "", false
	}
	for i := 0; i < len(prefix); i++ {
		if fold(s[i]) != fold(prefix[i]) {
			return "", false
		}
	}
	rest := s[len(prefix):]
	if rest != "" && rest[0] != '/' && rest[0] != '\\' {
		return "", false
	}
	return rest, true
}

func fold(c byte) byte {
	switch {
	case 'A' <= c && c <= 'Z':
		return c + 'a' - 'A'
	case c == '\\':
		return '/'
	}
	return c
}

// Reasons ParseCompile reports a compile as not dispatchable. Test with
// errors.Is; the message also names the flag or file.
var (
	ErrUnknownFlag  = errors.New("unknown flag")
	ErrResponseFile = errors.New("response file")
	ErrNoTrimpath   = errors.New("missing -trimpath")
)

// ParseCompile parses a compile invocation's arguments (without the tool
// path) into a Compile. It reports an error naming the reason when the
// invocation cannot be dispatched: an unknown flag, an @ response file, or a
// missing -trimpath. The error text is a fallback reason.
func ParseCompile(args []string) (Compile, error) {
	var c Compile
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			return c, fmt.Errorf("%w %q", ErrUnknownFlag, a)
		}
		if strings.HasPrefix(a, "@") {
			return c, fmt.Errorf("%w %q", ErrResponseFile, a)
		}
		if !strings.HasPrefix(a, "-") {
			c.Sources = append(c.Sources, a)
			continue
		}
		name, value, hasValue := strings.Cut(a, "=")
		kind, known := compileFlags[name]
		if !known {
			return c, fmt.Errorf("%w %q", ErrUnknownFlag, name)
		}
		switch {
		case kind == flagBool && hasValue:
			return c, fmt.Errorf("flag %q takes no value", name)
		case (kind == flagValue || kind == flagInput || kind == flagOutput || kind == flagPath) && !hasValue:
			if i+1 >= len(args) {
				return c, fmt.Errorf("flag %q needs a value", name)
			}
			i++
			value = args[i]
		}
		switch name {
		case "-p":
			c.Package = value
		case "-lang":
			c.Lang = value
		case "-goversion":
			c.GoVersion = value
		case "-buildid":
			c.BuildID = value
		case "-o":
			c.Output = value
		case "-asmhdr":
			c.Asmhdr = value
		case "-importcfg":
			c.Importcfg = value
		case "-embedcfg":
			c.Embedcfg = value
		case "-symabis":
			c.Symabis = value
		case "-pgoprofile":
			c.PGOProfile = value
		case "-coveragecfg":
			c.Coveragecfg = value
		case "-trimpath":
			rules, err := parseTrimpath(value)
			if err != nil {
				return c, err
			}
			c.Trimpath = rules
		}
		if kind != flagBool && !(kind == flagOptional && !hasValue) {
			c.Flags = append(c.Flags, CompileFlag{Name: name, Value: value, Kind: kind})
		}
	}
	if len(c.Trimpath) == 0 {
		return c, ErrNoTrimpath
	}
	return c, nil
}

// parseTrimpath parses the value of -trimpath into prefix => replacement
// pairs. The pairs are separated by ";" and a pair's prefix and replacement
// by "=>".
func parseTrimpath(v string) ([]TrimpathRule, error) {
	if v == "" {
		return nil, fmt.Errorf("empty -trimpath")
	}
	var rules []TrimpathRule
	for _, pair := range strings.Split(v, ";") {
		// Like objabi.ApplyRewrites: a rule is "prefix" or "prefix=>replace",
		// split at its last "=>".
		prefix, repl := pair, ""
		if j := strings.LastIndex(pair, "=>"); j >= 0 {
			prefix, repl = pair[:j], pair[j+len("=>"):]
		}
		if prefix == "" {
			return nil, fmt.Errorf("bad -trimpath rule %q", pair)
		}
		rules = append(rules, TrimpathRule{Prefix: prefix, Replacement: repl})
	}
	return rules, nil
}

// RewriteCompileArgs returns args with every flag value and positional
// source file passed through f, keeping each argument's form ("-name value"
// or "-name=value"). f gets the flag name, or "" for a source file, and the
// value; it returns the replacement or an error, which RewriteCompileArgs
// returns. Flags without a value are kept as they are. args must parse with
// ParseCompile.
func RewriteCompileArgs(args []string, f func(flag, value string) (string, error)) ([]string, error) {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !strings.HasPrefix(a, "-") {
			v, err := f("", a)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			continue
		}
		name, value, hasValue := strings.Cut(a, "=")
		kind, known := compileFlags[name]
		if !known {
			return nil, fmt.Errorf("unknown flag %q", name)
		}
		switch {
		case hasValue:
			v, err := f(name, value)
			if err != nil {
				return nil, err
			}
			out = append(out, name+"="+v)
		case kind == flagBool || kind == flagOptional:
			out = append(out, a)
		default:
			if i+1 >= len(args) {
				return nil, fmt.Errorf("flag %q needs a value", name)
			}
			i++
			v, err := f(name, args[i])
			if err != nil {
				return nil, err
			}
			out = append(out, a, v)
		}
	}
	return out, nil
}

// FormatTrimpath joins rules into a -trimpath value.
func FormatTrimpath(rules []TrimpathRule) string {
	parts := make([]string, len(rules))
	for i, r := range rules {
		parts[i] = r.Prefix + "=>" + r.Replacement
	}
	return strings.Join(parts, ";")
}

// CheckCompileInRoot reports whether a compile command line, as a server
// receives it, names only files inside the directory it runs in: every
// source and every input or output flag value must be a relative,
// "/"-separated path that stays inside it. A flag whose value names other
// files (flagPath) or an unknown flag is refused. -trimpath may hold any
// prefixes, since it only rewrites recorded names; the "${INPUT_ROOT}"
// placeholder is allowed only there.
func CheckCompileInRoot(args []string) error {
	_, err := RewriteCompileArgs(args, func(flag, v string) (string, error) {
		switch kind := compileFlags[flag]; {
		case flag == "-trimpath":
			return v, nil
		case strings.Contains(v, "${INPUT_ROOT}"):
			return "", fmt.Errorf("%s: placeholder outside -trimpath", flagOrSource(flag))
		case flag == "", kind == flagInput, kind == flagOutput:
			if !inRoot(v) {
				return "", fmt.Errorf("%s %q is not a path inside the input root", flagOrSource(flag), v)
			}
		case kind == flagPath:
			return "", fmt.Errorf("flag %s names files outside the model", flag)
		}
		return v, nil
	})
	return err
}

func flagOrSource(flag string) string {
	if flag == "" {
		return "source"
	}
	return "flag " + flag
}

// inRoot reports whether rel is a relative "/"-separated path that stays
// inside its root on every OS.
func inRoot(rel string) bool {
	if rel == "" || strings.ContainsAny(rel, `\:`) || strings.HasPrefix(rel, "/") {
		return false
	}
	return path.Clean(rel) == rel && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../")
}
