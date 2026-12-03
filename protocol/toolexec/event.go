package toolexec

import (
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
)

// Event is one tool invocation by go, parsed from the wrapper's arguments.
// The header fields are set by Parse; the compile view is parsed on the
// first call to Compile. Args must not change after Parse.
type Event struct {
	Tool       string   // tool name from the path without ".exe", e.g. "compile"
	Known      bool     // Tool is one of compile, asm, link, cgo, vet
	Path       string   // tool path as go passed it
	Args       []string // tool arguments, without the path
	ImportPath string   // TOOLEXEC_IMPORTPATH; empty for the -V=full probe
	Outputs    []string // files or dirs the tool writes, from -o, -asmhdr, -objdir, -dynout
	BuildID    string   // value of -buildid (compile, link)
	ActionID   string   // first segment of BuildID: the action ID as buildid.HashToString
	// VersionProbe marks `<tool> -V=full`, which go runs once per tool and
	// hashes into every action ID. Its output must pass through unchanged.
	VersionProbe bool

	// compile is the lazily parsed compile view, shared by every copy of
	// the event. It is nil for other tools and for the version probe.
	compile *compileView
}

// compileView parses a compile's arguments once, on first use.
type compileView struct {
	once sync.Once
	args []string
	c    *Compile
	err  error
}

// compileParses counts compile view parses, for the parse-once tests.
var compileParses atomic.Int64

// Compile returns the compile view of a compile invocation: its arguments
// parsed by ParseCompile on the first call and cached. It is safe for
// concurrent use, and copies of the event (Clone included) share the cache,
// so the arguments are parsed at most once per Parse. Each call returns a
// fresh copy, so a caller that changes it changes nothing others see.
//
// It returns nil, nil for other tools, for the version probe and for an
// Event not made by Parse, and the ParseCompile error for arguments that do
// not parse, such as ones with an unknown flag.
func (ev *Event) Compile() (*Compile, error) {
	v := ev.compile
	if v == nil {
		return nil, nil
	}
	v.once.Do(func() {
		compileParses.Add(1)
		c, err := ParseCompile(v.args)
		if err != nil {
			v.err = err
			return
		}
		v.c = &c
	})
	if v.err != nil {
		return nil, v.err
	}
	return v.c.clone(), nil
}

// clone returns a copy of c that shares no slice with it.
func (c *Compile) clone() *Compile {
	d := *c
	d.Sources = append([]string(nil), c.Sources...)
	d.Trimpath = append([]TrimpathRule(nil), c.Trimpath...)
	d.Flags = append([]CompileFlag(nil), c.Flags...)
	return &d
}

// Clone returns a copy of ev that shares no slice with it. The copy shares
// the compile view cache, whose result Compile copies out on every call.
func (ev Event) Clone() Event {
	ev.Args = append([]string(nil), ev.Args...)
	ev.Outputs = append([]string(nil), ev.Outputs...)
	return ev
}

// outputFlags lists, per known tool, the flags whose value is a path the
// tool writes.
var outputFlags = map[string][]string{
	"compile": {"-o", "-asmhdr"},
	"asm":     {"-o"},
	"link":    {"-o"},
	"cgo":     {"-objdir", "-dynout"},
	"vet":     nil, // vet's outputs are named in its vet.cfg file, not on argv
}

// Parse turns the wrapper's arguments (tool path first, then the tool's
// arguments) and the value of TOOLEXEC_IMPORTPATH into an Event. args must
// not be empty. Parse never fails: anything it does not recognize is left
// out of the event. It sets only the cheap header fields; a compile's
// arguments are parsed by the first Event.Compile call.
func Parse(args []string, importPath string) Event {
	ev := Event{
		Path:       args[0],
		Tool:       toolName(args[0]),
		Args:       args[1:],
		ImportPath: importPath,
	}
	flags, known := outputFlags[ev.Tool]
	ev.Known = known
	if len(ev.Args) == 1 && ev.Args[0] == "-V=full" {
		ev.VersionProbe = true
		return ev
	}
	if !known {
		return ev
	}
	for _, f := range flags {
		ev.Outputs = append(ev.Outputs, flagValues(ev.Args, f)...)
	}
	if ids := flagValues(ev.Args, "-buildid"); len(ids) > 0 {
		ev.BuildID = ids[len(ids)-1]
		ev.ActionID, _, _ = strings.Cut(ev.BuildID, "/")
	}
	if ev.Tool == "compile" {
		ev.compile = &compileView{args: ev.Args}
	}
	return ev
}

// toolName is the base name of path without a ".exe" suffix.
func toolName(path string) string {
	base := filepath.Base(path)
	if ext := filepath.Ext(base); strings.EqualFold(ext, ".exe") {
		base = base[:len(base)-len(ext)]
	}
	return base
}

// flagValues returns the values of flag name in args, given either as
// "-name value" or "-name=value". Scanning stops at "--", after which cgo
// passes C compiler flags.
func flagValues(args []string, name string) []string {
	var vals []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			break
		}
		if a == name && i+1 < len(args) {
			vals = append(vals, args[i+1])
			i++
		} else if v, ok := strings.CutPrefix(a, name+"="); ok {
			vals = append(vals, v)
		}
	}
	return vals
}
