package toolexec

import (
	"errors"
	"fmt"
	"go/version"
	"strconv"
	"strings"
)

// Common reasons why an invocation must run locally.
var (
	ErrUnknownFlag  = errors.New("unknown or unsupported compiler flag")
	ErrResponseFile = errors.New("compiler response file")
	ErrNoTrimpath   = errors.New("missing -trimpath rules")
)

// ArgKind describes how a compiler argument refers to files.
type ArgKind uint8

const (
	FlagValue ArgKind = iota // includes flags without operands
	InputFile
	OutputFile
	SourceFile
)

// CompileArg retains an argument's spelling so rewritten operands can be put
// back in argv. Flag is empty for positional source files.
type CompileArg struct {
	Flag  string
	Value string
	Kind  ArgKind
	form  operandForm
}

type operandForm uint8

const (
	separate operandForm = iota
	joined
	bare
)

// TrimpathRule is one ordered compiler prefix substitution. An empty
// replacement removes the matching directory prefix.
type TrimpathRule struct{ Prefix, Replacement string }

// CompileInvocation holds arguments in compiler order. Trimpath describes the
// original -trimpath value. To rewrite a flag or source, edit Args[i].Value.
type CompileInvocation struct {
	Args     []CompileArg
	Trimpath []TrimpathRule
}

// Argv renders the arguments with their current values.
func (c CompileInvocation) Argv() []string {
	var argv []string
	for _, a := range c.Args {
		switch {
		case a.Kind == SourceFile:
			argv = append(argv, a.Value)
		case a.form == joined:
			argv = append(argv, a.Flag+"="+a.Value)
		case a.form == bare:
			argv = append(argv, a.Flag)
		default:
			argv = append(argv, a.Flag, a.Value)
		}
	}
	return argv
}

type flagSpec struct {
	kind    ArgKind
	boolean bool
}

// Go 1.25 through 1.27 share these flags in cmd/compile/internal/base.
// Check effects on file lookup and output before adding a flag.
var compileFlags = map[string]flagSpec{
	"-importcfg":   {kind: InputFile},
	"-embedcfg":    {kind: InputFile},
	"-symabis":     {kind: InputFile},
	"-coveragecfg": {kind: InputFile},
	"-pgoprofile":  {kind: InputFile},
	"-o":           {kind: OutputFile},
	"-asmhdr":      {kind: OutputFile},

	"-installsuffix": {}, "-race": {boolean: true},
	"-trimpath": {}, "-p": {}, "-lang": {}, "-buildid": {}, "-goversion": {}, "-c": {},
	"-std":            {boolean: true},
	"-dwarf":          {boolean: true},
	"-shared":         {boolean: true},
	"-complete":       {boolean: true},
	"-nolocalimports": {boolean: true},
	"-pack":           {boolean: true},
}

// ParseCompile parses the arguments following the tool path, using the
// compiler's -V=full output. An error gives the reason for local fallback.
func ParseCompile(toolVersion string, args []string) (CompileInvocation, error) {
	// The executor matches the entire version probe against its registry.
	// Here only the release series selects the argument grammar.
	fields := strings.Fields(toolVersion)
	if len(fields) < 3 || fields[0] != "compile" || fields[1] != "version" {
		return CompileInvocation{}, fmt.Errorf("invalid compiler version %q", toolVersion)
	}
	switch version.Lang(fields[2]) {
	case "go1.25", "go1.26", "go1.27":
	default:
		return CompileInvocation{}, fmt.Errorf("unsupported compiler version %q", fields[2])
	}

	// objabi expands response files before flag.Parse, even in flag operands.
	for _, arg := range args {
		if strings.HasPrefix(arg, "@") {
			return CompileInvocation{}, fmt.Errorf("%w %q", ErrResponseFile, arg)
		}
		if strings.ContainsRune(arg, 0) {
			return CompileInvocation{}, fmt.Errorf("compiler argument contains NUL")
		}
	}

	var inv CompileInvocation
	seen := make(map[string]bool)
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		a, n, err := parseCompileFlag(args)
		if err != nil {
			return CompileInvocation{}, err
		}
		if seen[a.Flag] {
			return CompileInvocation{}, fmt.Errorf("duplicate compiler flag %s", a.Flag)
		}
		seen[a.Flag] = true
		inv.Args = append(inv.Args, a)
		if a.Flag == "-trimpath" {
			inv.Trimpath = trimpathRules(a.Value)
		}
		args = args[n:]
	}
	// Go's flag parser stops at the first positional argument.
	for _, arg := range args {
		if strings.HasPrefix(arg, "-") || !strings.HasSuffix(arg, ".go") {
			return CompileInvocation{}, fmt.Errorf("unsupported compiler source argument %q", arg)
		}
		inv.Args = append(inv.Args, CompileArg{Value: arg, Kind: SourceFile})
	}
	if len(inv.Trimpath) == 0 {
		return CompileInvocation{}, ErrNoTrimpath
	}
	// Without -o compile chooses its own destination. Without -importcfg
	// it searches for packages outside the declared inputs.
	for _, required := range []string{"-o", "-importcfg"} {
		if !seen[required] {
			return CompileInvocation{}, fmt.Errorf("missing %s", required)
		}
	}
	if len(args) == 0 {
		return CompileInvocation{}, fmt.Errorf("missing compiler source files")
	}
	return inv, nil
}

func parseCompileFlag(args []string) (CompileArg, int, error) {
	name, v, hasEq := strings.Cut(args[0], "=")
	spec, ok := compileFlags[name]
	if !ok {
		return CompileArg{}, 0, fmt.Errorf("%w %q", ErrUnknownFlag, name)
	}
	a := CompileArg{Flag: name, Value: v, Kind: spec.kind}
	n := 1
	switch {
	case hasEq:
		a.form = joined
	case spec.boolean:
		a.form = bare
	case len(args) > 1:
		a.Value = args[1]
		n = 2
	default:
		return CompileArg{}, 0, fmt.Errorf("missing operand for %s", name)
	}
	if a.form != bare && a.Value == "" {
		return CompileArg{}, 0, fmt.Errorf("empty operand for %s", name)
	}
	if spec.boolean && hasEq {
		if _, err := strconv.ParseBool(v); err != nil {
			return CompileArg{}, 0, fmt.Errorf("invalid boolean for %s: %q", name, v)
		}
	}
	if name == "-c" {
		if c, err := strconv.ParseInt(a.Value, 0, strconv.IntSize); err != nil || c < 1 {
			return CompileArg{}, 0, fmt.Errorf("invalid concurrency for -c: %q", a.Value)
		}
	}
	return a, n, nil
}

func trimpathRules(value string) []TrimpathRule {
	var rules []TrimpathRule
	for rule := range strings.SplitSeq(value, ";") {
		prefix, replacement := rule, ""
		if n := strings.LastIndex(rule, "=>"); n >= 0 {
			prefix, replacement = rule[:n], rule[n+2:]
		}
		if prefix != "" {
			rules = append(rules, TrimpathRule{prefix, replacement})
		}
	}
	return rules
}
