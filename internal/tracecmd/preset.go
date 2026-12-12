package tracecmd

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/yanang007/gobuildd/internal/envx"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

// presetGo is the name of the go preset: build tracing for every go
// command the traced command runs, through its environment (GoEnv).
const presetGo = "go"

// presets lists the known preset names, in the order they are applied.
var presets = []string{presetGo}

// registerPresets adds --preset (repeatable, comma-separated, as pflag's
// StringSlice) and its shorthand --go to fs, collecting names into set.
func registerPresets(fs *flag.FlagSet, set map[string]bool) {
	fs.Func("preset", "enable preset `names`, comma-separated and repeatable: "+strings.Join(presets, ", "), func(s string) error {
		for n := range strings.SplitSeq(s, ",") {
			n = strings.TrimSpace(n)
			if !slices.Contains(presets, n) {
				return fmt.Errorf("unknown preset %q (known: %s)", n, strings.Join(presets, ", "))
			}
			set[n] = true
		}
		return nil
	})
	fs.BoolFunc("go", "shorthand for --preset go", func(s string) error {
		on, err := strconv.ParseBool(s)
		if err != nil {
			return err
		}
		if on {
			set[presetGo] = true
		} else {
			delete(set, presetGo)
		}
		return nil
	})
}

// applyGoPreset returns environ with the go preset applied for the running
// gobuildd binary, printing its notes on stderr. Enabling it is the user's
// opt-in to toolexec in GOFLAGS (ADR 0006) and to shared mode (ADR 0003).
// It returns false when the gobuildd path is unknown.
func applyGoPreset(environ []string, stderr io.Writer) ([]string, bool) {
	self, err := os.Executable()
	if err == nil {
		// GOFLAGS gets the real binary, not a symlink to it, which may move.
		self, err = filepath.EvalSymlinks(self)
	}
	if err != nil {
		fmt.Fprintf(stderr, "gobuildd trace exec: %v\n", err)
		return nil, false
	}
	return goPreset(environ, self, stderr), true
}

// goPreset returns environ with the go preset applied for the gobuildd
// binary at self, printing its notes on stderr.
func goPreset(environ []string, self string, stderr io.Writer) []string {
	gocache, err := goEnvVar(environ, "GOCACHE")
	if err != nil {
		// A go deeper in the command may still run; set everything.
		warn(stderr, "exec", fmt.Errorf("go env GOCACHE: %w", err))
	}
	// Only a -toolexec that trace exec injects itself goes through the
	// compile alias and gets GOBUILDD_GO_VERSION; a user's -toolexec, and
	// the environment around it, are left alone.
	goflags, _ := envx.Lookup(environ, "GOFLAGS")
	inject := !hasToolexec(goflags)
	toolexec := self
	if inject {
		toolexec = toolexecPath(self, newAliasMaker(environ), stderr)
	}
	env, notes := GoEnv(environ, self, toolexec, gocache)
	for _, n := range notes {
		fmt.Fprintf(stderr, "gobuildd trace exec: %s\n", n)
	}
	// GoEnv adds no -toolexec when the path cannot be quoted in GOFLAGS.
	if g, _ := envx.Lookup(env, "GOFLAGS"); inject && hasToolexec(g) {
		env = setGoVersion(env, stderr)
	}
	return env
}

// setGoVersion returns env with ptoolexec.GoVersionEnv set to the output of
// one `go env GOVERSION` run in env, the build's own environment, so that
// the injected toolexec reads response files in the format of
// the Go that runs it. An inherited value is replaced: it may name another
// Go. When go env fails or prints nothing, the variable is left unset
// rather than failing the build: the toolexec entry then detects the format
// from each file's content (ptoolexec.Detect), which picks by round trip
// when the formats read a file differently and errors out naming the
// variable when that does not settle it.
func setGoVersion(env []string, stderr io.Writer) []string {
	v, err := goEnvVar(env, "GOVERSION")
	if err == nil && v == "" {
		err = errors.New("empty output")
	}
	env = dropEnv(env, ptoolexec.GoVersionEnv)
	if err != nil {
		warn(stderr, "exec", fmt.Errorf("go env GOVERSION: %w; %s is left unset", err, ptoolexec.GoVersionEnv))
		return env
	}
	return append(env, ptoolexec.GoVersionEnv+"="+v)
}

// dropEnv returns env without any entry for key, compared without case on
// Windows, as its environment is.
func dropEnv(env []string, key string) []string {
	out := make([]string, 0, len(env))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k == key || (runtime.GOOS == "windows" && strings.EqualFold(k, key)) {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// toolexecPath returns the program for the injected -toolexec: the compile
// alias of self that m makes, so that cmd/go passes long command lines in
// response files, or self with a one-line note on stderr when the alias
// cannot be made.
func toolexecPath(self string, m aliasMaker, stderr io.Writer) string {
	alias, err := m.make(self)
	if err != nil {
		msg := strings.ReplaceAll(err.Error(), "\n", " ")
		fmt.Fprintf(stderr, "gobuildd trace exec: cannot create the compile alias of gobuildd, so long command lines may fail: %s\n", msg)
		return self
	}
	return alias
}

// goEnvVar runs `go env name` in environ and returns its trimmed output.
// It is a variable so that tests can stand in for go.
var goEnvVar = func(environ []string, name string) (string, error) {
	cmd := exec.Command("go", "env", name)
	cmd.Env = environ
	out, err := cmd.Output()
	return strings.TrimSpace(string(out)), err
}

// GoEnv returns environ with the variables of the go preset for go
// commands run by the gobuildd binary at self, with gocache the output of
// `go env GOCACHE`, and the notes to print on stderr. GOCACHEPROG runs
// self; an added -toolexec runs toolexec, self or its compile alias. A
// variable is set only when it is absent from environ; set but empty
// counts as set.
func GoEnv(environ []string, self, toolexec, gocache string) (env, notes []string) {
	env = append([]string(nil), environ...)
	setAbsent := func(key, val string) {
		if _, ok := envx.Lookup(env, key); !ok {
			env = append(env, key+"="+val)
		}
	}
	setAbsent("GOBUILDD_TRACE", "1")
	if gocache == "off" {
		notes = append(notes, "GOCACHE=off: not setting GOCACHEPROG or GOBUILDD_SHARE, so the build has no cache spans")
	} else {
		if _, ok := envx.Lookup(env, "GOCACHEPROG"); !ok {
			if q, ok := quoteField(self, '"'); ok {
				env = append(env, "GOCACHEPROG="+q+" prog")
			} else {
				notes = append(notes, "the gobuildd path holds both quote characters: not setting GOCACHEPROG")
			}
		}
		if _, ok := envx.Lookup(env, "GOBUILDD_DIR"); !ok {
			setAbsent("GOBUILDD_SHARE", "1")
		}
	}
	setAbsent("GOBUILDD_TRACE_RUSAGE", "1")
	goflags, _ := envx.Lookup(env, "GOFLAGS")
	if !hasToolexec(goflags) {
		// go splits GOFLAGS into fields, then the -toolexec value again.
		inner, ok := quoteField(toolexec, '"')
		var flag string
		if ok {
			// The alias is a complete wrapper command. The regular
			// gobuildd binary needs the explicit subcommand.
			if !IsToolexecAlias(toolexec) {
				inner += " toolexec"
			}
			flag, ok = quoteField("-toolexec="+inner, '\'')
		}
		if ok {
			if goflags != "" {
				flag = goflags + " " + flag
			}
			env = append(env, "GOFLAGS="+flag)
		} else {
			notes = append(notes, "the gobuildd path cannot be quoted in GOFLAGS (it would need both quote characters): not adding -toolexec")
		}
	}
	endpoint, _ := envx.Lookup(env, "OTEL_EXPORTER_OTLP_ENDPOINT")
	tracesEndpoint, _ := envx.Lookup(env, "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")
	if _, ok := envx.Lookup(env, "GOBUILDD_TRACE_FILE"); !ok && endpoint == "" && tracesEndpoint == "" {
		env = append(env, "GOBUILDD_TRACE_FILE="+defaultTraceFile)
		notes = append(notes, "no exporter configured: exporting to "+defaultTraceFile)
	}
	return env, notes
}

// hasToolexec reports whether goflags, split as go splits GOFLAGS, holds a
// -toolexec or --toolexec flag.
func hasToolexec(goflags string) bool {
	for _, f := range splitQuoted(goflags) {
		name, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(f, "-"), "-"), "=")
		if strings.HasPrefix(f, "-") && name == "toolexec" {
			return true
		}
	}
	return false
}

// splitQuoted splits s into fields at spaces, keeping a field in single or
// double quotes whole, as cmd/internal/quoted.Split does for GOFLAGS
// and GOCACHEPROG. An unterminated quote ends the last field.
func splitQuoted(s string) []string {
	var f []string
	for {
		s = strings.TrimLeft(s, " \t\n\r")
		if s == "" {
			return f
		}
		if q := s[0]; q == '"' || q == '\'' {
			i := strings.IndexByte(s[1:], q)
			if i < 0 {
				return append(f, s[1:])
			}
			f = append(f, s[1:1+i])
			s = s[2+i:]
			continue
		}
		i := strings.IndexAny(s, " \t\n\r")
		if i < 0 {
			return append(f, s)
		}
		f = append(f, s[:i])
		s = s[i:]
	}
}

// defaultTraceFile is where the go preset exports without a configured exporter.
const defaultTraceFile = "gobuildd-trace.jsonl"

// quoteField quotes s for cmd/internal/quoted.Split, so that GOCACHEPROG,
// GOFLAGS and the -toolexec value keep it as one field. A field needs
// quotes when it holds white space or starts with a quote; quoted fields
// have no escapes, so s is wrapped in prefer (' or ") unless it holds
// prefer, else in the other quote character. It reports false when s needs
// quotes but holds both.
func quoteField(s string, prefer byte) (string, bool) {
	if !strings.ContainsAny(s, " \t\n\r") && !strings.HasPrefix(s, `"`) && !strings.HasPrefix(s, "'") {
		return s, true
	}
	other := byte('"')
	if prefer == '"' {
		other = '\''
	}
	for _, q := range []byte{prefer, other} {
		if strings.IndexByte(s, q) < 0 {
			return string(q) + s + string(q), true
		}
	}
	return "", false
}
