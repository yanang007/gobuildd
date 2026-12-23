package toolexec

import (
	"errors"
	"fmt"
	"strings"
)

// FlagKind classifies one compile flag by what its value is.
type FlagKind int

const (
	// FlagBool is a flag that takes no value, such as -pack.
	FlagBool FlagKind = iota
	// FlagValue is a flag that always takes a value naming no file, such as -p.
	FlagValue
	// FlagOptional is a flag that may be passed bare or as -flag=value,
	// such as -dwarf, which go passes as -dwarf=false.
	FlagOptional
	// FlagInput is a flag whose value is a file compile reads.
	FlagInput
	// FlagOutput is a flag whose value is a file compile writes.
	FlagOutput
	// FlagPath is a flag whose value names other files compile reads or
	// writes: a directory, a profile, a second object file.
	FlagPath
)

// String returns the kind's name, e.g. "input".
func (k FlagKind) String() string {
	switch k {
	case FlagBool:
		return "bool"
	case FlagValue:
		return "value"
	case FlagOptional:
		return "optional"
	case FlagInput:
		return "input"
	case FlagOutput:
		return "output"
	case FlagPath:
		return "path"
	}
	return fmt.Sprintf("FlagKind(%d)", int(k))
}

// compileFlags is the compile flag table for the Go versions this package
// knows. A flag not listed here is unknown, and ParseCompile reports it, so
// a newer Go that adds a flag is seen as such rather than misread.
//
// The table was checked against the compile of go1.25.12, go1.26.11 and
// go1.27.4. go only passes a subset of these flags, but every flag compile
// accepts is listed so that a build using one of the others still parses.
var compileFlags = map[string]FlagKind{
	// inputs: files compile reads
	"-importcfg":   FlagInput,
	"-embedcfg":    FlagInput,
	"-symabis":     FlagInput,
	"-pgoprofile":  FlagInput,
	"-coveragecfg": FlagInput,

	// outputs: files compile writes
	"-o":      FlagOutput,
	"-asmhdr": FlagOutput,

	// values
	"-p":              FlagValue,
	"-lang":           FlagValue,
	"-buildid":        FlagValue,
	"-goversion":      FlagValue,
	"-trimpath":       FlagValue,
	"-D":              FlagPath, // directory for local imports
	"-I":              FlagPath, // directory searched for imports
	"-d":              FlagValue,
	"-importmap":      FlagValue,
	"-installsuffix":  FlagValue,
	"-linkobj":        FlagPath, // writes a second object file
	"-spectre":        FlagValue,
	"-json":           FlagPath, // version,destination: may name a file
	"-bench":          FlagPath,
	"-blockprofile":   FlagPath,
	"-cpuprofile":     FlagPath,
	"-memprofile":     FlagPath,
	"-memprofilerate": FlagValue,
	"-mutexprofile":   FlagPath,
	"-traceprofile":   FlagPath,
	"-gendwarfinl":    FlagValue,
	"-c":              FlagValue,

	// flags that take an optional value; go passes most of them bare
	"-complete":           FlagBool,
	"-nolocalimports":     FlagBool,
	"-pack":               FlagBool,
	"-dwarf":              FlagOptional,
	"-race":               FlagOptional,
	"-msan":               FlagOptional,
	"-asan":               FlagOptional,
	"-shared":             FlagOptional,
	"-dynlink":            FlagOptional,
	"-linkshared":         FlagOptional,
	"-std":                FlagBool,
	"-e":                  FlagOptional,
	"-l":                  FlagOptional,
	"-N":                  FlagOptional,
	"-S":                  FlagOptional,
	"-w":                  FlagOptional,
	"-W":                  FlagOptional,
	"-wb":                 FlagOptional,
	"-smallframes":        FlagOptional,
	"-clobberdead":        FlagOptional,
	"-clobberdeadreg":     FlagOptional,
	"-dwarflocationlists": FlagOptional,
	"-dwarfbasentries":    FlagOptional,
	"-errorurl":           FlagOptional,
	"-h":                  FlagOptional,
	"-m":                  FlagOptional,
	"-t":                  FlagOptional,
	"-v":                  FlagOptional,
}

// CompileFlagKind returns the kind of the compile flag name, e.g. "-p", and
// whether compile has such a flag.
func CompileFlagKind(name string) (FlagKind, bool) {
	k, ok := compileFlags[name]
	return k, ok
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

	// Complete and Pack report whether compile received -complete and -pack.
	Complete, Pack bool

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

	// Trimpath is the parsed -trimpath rules, in order; empty without
	// -trimpath.
	Trimpath []TrimpathRule

	// Flags is every flag with a value in order, classified.
	Flags []CompileFlag
}

// CompileFlag is one flag of a compile invocation.
type CompileFlag struct {
	Name  string   // flag name, e.g. "-p"
	Value string   // flag value
	Kind  FlagKind // what the value is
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

// MatchTrimpath finds the first rule whose prefix is a path prefix of p, as
// compile picks the -trimpath rewrite it applies, and returns its index and
// the rest of p after the prefix, relative and "/"-separated (compile treats
// a backslash as a separator on every OS). ok is false when no rule
// matches, or when the first match leaves nothing or a rest that starts by
// leaving the prefix with "..".
func MatchTrimpath(rules []TrimpathRule, p string) (i int, rest string, ok bool) {
	for j, r := range rules {
		cut, matched := r.CutPathPrefix(p)
		if !matched {
			continue
		}
		cut = strings.TrimLeft(strings.ReplaceAll(cut, `\`, "/"), "/")
		if cut == "" || cut == ".." || strings.HasPrefix(cut, "../") {
			return 0, "", false
		}
		return j, cut, true
	}
	return 0, "", false
}

// Reasons ParseCompile fails. Test with errors.Is; the message also names
// the flag or file.
var (
	ErrUnknownFlag  = errors.New("unknown flag")
	ErrResponseFile = errors.New("response file")
)

// ParseCompile parses a compile invocation's arguments (without the tool
// path) into a Compile. It fails on an unknown flag, an @ response file
// (which it never expands) or a malformed flag. A missing -trimpath is not
// an error: Compile.Trimpath is then empty.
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
		case kind == FlagBool && hasValue:
			return c, fmt.Errorf("flag %q takes no value", name)
		case (kind == FlagValue || kind == FlagInput || kind == FlagOutput || kind == FlagPath) && !hasValue:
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
		case "-complete":
			c.Complete = true
		case "-pack":
			c.Pack = true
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
		if kind != FlagBool && !(kind == FlagOptional && !hasValue) {
			c.Flags = append(c.Flags, CompileFlag{Name: name, Value: value, Kind: kind})
		}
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
		case kind == FlagBool || kind == FlagOptional:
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
