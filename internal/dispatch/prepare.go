// Package dispatch prepares and transports a selected Go compile.
package dispatch

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/internal/envx"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

type blob struct {
	file string
	data []byte
}

func (b blob) open() (io.ReadCloser, error) {
	if b.file == "" {
		return io.NopCloser(bytes.NewReader(b.data)), nil
	}
	f, err := os.Open(b.file)
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		f.Close()
		return nil, fmt.Errorf("expected regular input %q", b.file)
	}
	return f, nil
}

type prepared struct {
	action      executor.Action
	blobs       map[executor.Digest]blob
	output      string
	diagnostics []string // staged name, original spelling pairs
}

func (p *prepared) add(name string, b blob) error {
	r, err := b.open()
	if err != nil {
		return err
	}
	defer r.Close()
	d, err := executor.Copy(io.Discard, r)
	if err != nil {
		return err
	}
	p.action.Inputs[name] = d
	p.blobs[d] = b
	return nil
}

func (p *prepared) importcfg(local string) error {
	info, err := os.Stat(local)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > executor.MaxMessageBytes {
		return fmt.Errorf("invalid importcfg")
	}
	data, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	cfg, err := toolexec.ParseImportConfig(data)
	if err != nil {
		return err
	}
	names := map[string]string{}
	for _, pkg := range slices.Sorted(maps.Keys(cfg.PackageFile)) {
		file := cfg.PackageFile[pkg]
		name, ok := names[file]
		if !ok {
			name = "dep/" + strconv.Itoa(len(names))
			if err := p.add(name, blob{file: file}); err != nil {
				return err
			}
			names[file] = name
		}
		cfg.PackageFile[pkg] = name
	}
	data, err = cfg.Marshal()
	if err != nil {
		return err
	}
	return p.add("cfg/importcfg", blob{data: data})
}

func prepare(ctx context.Context, ev toolexec.Event, env []string) (*prepared, error) {
	e := envx.Map(env)
	for _, k := range []string{"GOCOMPILEDEBUG", "GOSSAFUNC", "GOSSADIR", "GOCLOBBERDEADHASH", "GODEBUG"} {
		if e[k] != "" {
			return nil, fmt.Errorf("unsupported %s", k)
		}
	}
	cmd := exec.CommandContext(ctx, ev.Path, "-V=full")
	cmd.Env = env
	v, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	version := strings.TrimSpace(string(v))
	inv, err := toolexec.ParseCompile(version, ev.Args)
	if err != nil {
		return nil, err
	}
	settings := map[string]string{"GOOS": runtime.GOOS, "GOARCH": runtime.GOARCH}
	for _, k := range executor.EnvNames() {
		if e[k] != "" {
			settings[k] = e[k]
		}
	}
	p := &prepared{action: executor.Action{
		ImportPath: toolexec.MatchImportPath(ev.ImportPath),
		Platform:   map[string]string{executor.Tool: "compile", executor.Version: version, executor.Target: settings["GOOS"] + "/" + settings["GOARCH"]},
		Command:    executor.Command{Environment: settings}, Inputs: map[string]executor.Digest{}, Outputs: []string{"out/pkg.a"},
	}, blobs: map[executor.Digest]blob{}}
	if _, err := p.action.Environment(); err != nil {
		return nil, err
	}
	var rewrites []string
	var trim *toolexec.CompileArg
	for i := range inv.Args {
		arg := &inv.Args[i]
		switch arg.Kind {
		case toolexec.FlagValue:
			if arg.Flag == "-trimpath" {
				trim = arg
			}
		case toolexec.InputFile:
			if arg.Flag != "-importcfg" {
				return nil, fmt.Errorf("unsupported %s", arg.Flag)
			}
			if err := p.importcfg(arg.Value); err != nil {
				return nil, err
			}
			arg.Value = "cfg/importcfg"
		case toolexec.OutputFile:
			if arg.Flag != "-o" {
				return nil, fmt.Errorf("unsupported %s", arg.Flag)
			}
			p.output = arg.Value
			arg.Value = "out/pkg.a"
		case toolexec.SourceFile:
			abs, err := filepath.Abs(arg.Value)
			if err != nil {
				return nil, err
			}
			logical, ok := sourcePath(abs, inv.Trimpath)
			if !ok {
				return nil, fmt.Errorf("source without package trimpath: %q", abs)
			}
			name := "src/" + strconv.Itoa(len(rewrites)) + "/" + filepath.Base(abs)
			if strings.ContainsAny(name, ";") || strings.Contains(logical, "=>") || strings.Contains(logical, ";") {
				return nil, fmt.Errorf("unrepresentable trimpath")
			}
			if err := p.add(name, blob{file: abs}); err != nil {
				return nil, err
			}
			rewrites = append(rewrites, "${INPUT_ROOT}/"+name+"=>"+logical)
			p.diagnostics = append(p.diagnostics, name+":", arg.Value+":")
			if native := filepath.FromSlash(name); native != name {
				p.diagnostics = append(p.diagnostics, native+":", arg.Value+":")
			}
			arg.Value = name
		}
	}
	// Keep the original rules for //line directives inside source files.
	trim.Value = strings.Join(rewrites, ";") + ";" + trim.Value
	p.action.Command.Arguments = inv.Argv()
	return p, nil
}

// sourcePath follows cmd/internal/objabi's first-match, ASCII case folding
// and separator folding. A work-directory deletion alone is insufficient to
// identify a package built with go build -trimpath.
func sourcePath(file string, rules []toolexec.TrimpathRule) (string, bool) {
	for _, rule := range rules {
		n := len(rule.Prefix)
		if n > len(file) || (n < len(file) && file[n] != '/' && file[n] != '\\') {
			continue
		}
		match := true
		for i := 0; i < n; i++ {
			if fold(file[i]) != fold(rule.Prefix[i]) {
				match = false
				break
			}
		}
		if match {
			if rule.Replacement == "" {
				return "", false
			}
			return filepath.ToSlash(rule.Replacement + file[n:]), true
		}
	}
	return "", false
}

func fold(c byte) byte {
	if c == '\\' {
		return '/'
	}
	if c >= 'A' && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}
