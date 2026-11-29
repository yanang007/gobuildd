// Package dispatch prepares and transports a selected Go compile.
package dispatch

import (
	"bytes"
	"context"
	"fmt"
	"go/scanner"
	"go/token"
	goversion "go/version"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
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
	outputs     map[string]string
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

var lineFilename = regexp.MustCompile(`^(.*?):[0-9]+(:[0-9]+)?$`)

// Preserve the recording compiler's interpretation of //line filenames in
// both export data and debug information. The source bytes stay unchanged.
func (p *prepared) addSource(name, file string, rules []toolexec.TrimpathRule) error {
	b := blob{file: file}
	r, err := b.open()
	if err != nil {
		return err
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		return err
	}
	d, err := executor.Copy(io.Discard, bytes.NewReader(data))
	if err != nil {
		return err
	}
	p.action.Inputs[name], p.blobs[d] = d, b
	if !bytes.Contains(data, []byte("//line ")) && !bytes.Contains(data, []byte("/*line ")) {
		return nil
	}
	var lex scanner.Scanner
	positions := token.NewFileSet().AddFile(file, -1, len(data))
	lex.Init(positions, data, nil, scanner.ScanComments)
	resolve := goversion.Compare(executor.GoVersion(p.action.Platform[executor.Version]), "go1.27") >= 0
	directives := map[string]string{}
	for {
		pos, tok, literal := lex.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.COMMENT {
			continue
		}
		var directive string
		switch {
		case strings.HasPrefix(literal, "//line ") && positions.PositionFor(pos, false).Column == 1:
			directive = literal[len("//line "):]
		case strings.HasPrefix(literal, "/*line "):
			directive = strings.TrimSuffix(literal[len("/*line "):], "*/")
		default:
			continue
		}
		m := lineFilename.FindStringSubmatch(directive)
		if m == nil || m[1] == "" {
			continue
		}
		raw := m[1]
		original := raw
		if !resolve && !strings.ContainsRune(raw, '\\') {
			continue
		}
		if resolve {
			original = executor.LineFilename(file, raw)
		}
		logical, ok := sourcePath(original, rules)
		if !ok {
			logical = filepath.ToSlash(original)
		}
		if strings.Contains(raw, ";") || strings.Contains(logical, "=>") || strings.ContainsAny(logical, ";\\") {
			return fmt.Errorf("unrepresentable line directive %q", raw)
		}
		directives[raw] = logical
	}
	if len(directives) > 0 {
		if p.action.LineDirectives == nil {
			p.action.LineDirectives = map[string]map[string]string{}
		}
		p.action.LineDirectives[name] = directives
	}
	return nil
}

func (p *prepared) config(flag, local, staged string) error {
	info, err := os.Stat(local)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > executor.MaxMessageBytes {
		return fmt.Errorf("invalid %s", flag)
	}
	data, err := os.ReadFile(local)
	if err != nil {
		return err
	}
	var files map[string]string
	var marshal func() ([]byte, error)
	var prefix string
	switch flag {
	case "-embedcfg":
		cfg, err := toolexec.ParseEmbedConfig(data)
		if err != nil {
			return err
		}
		files, marshal, prefix = cfg.Files, cfg.Marshal, "embed/"
	case "-importcfg":
		cfg, err := toolexec.ParseImportConfig(data)
		if err != nil {
			return err
		}
		files, marshal, prefix = cfg.PackageFile, cfg.Marshal, "dep/"
	}
	names := map[string]string{}
	for _, key := range slices.Sorted(maps.Keys(files)) {
		file := files[key]
		name, ok := names[file]
		if !ok {
			name = prefix + strconv.Itoa(len(names))
			if err := p.add(name, blob{file: file}); err != nil {
				return err
			}
			names[file] = name
		}
		files[key] = name
	}
	data, err = marshal()
	if err != nil {
		return err
	}
	return p.add(staged, blob{data: data})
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
	// Go always strips its work directory. A build with -trimpath also
	// maps the package directory to an import path, even when all sources
	// (cgo, coverage or testmain) were generated in the work directory.
	if !slices.ContainsFunc(inv.Trimpath, func(rule toolexec.TrimpathRule) bool {
		return rule.Replacement != "" && !filepath.IsAbs(rule.Replacement)
	}) {
		return nil, toolexec.ErrNoTrimpath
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
		Command:    executor.Command{Environment: settings}, Inputs: map[string]executor.Digest{},
	}, blobs: map[executor.Digest]blob{}, outputs: map[string]string{}}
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
			staged := "cfg/" + arg.Flag[1:]
			switch arg.Flag {
			case "-importcfg", "-embedcfg":
				err = p.config(arg.Flag, arg.Value, staged)
			case "-symabis", "-coveragecfg", "-pgoprofile":
				err = p.add(staged, blob{file: arg.Value})
			default:
				return nil, fmt.Errorf("unsupported input %s", arg.Flag)
			}
			if err != nil {
				return nil, err
			}
			arg.Value = staged
		case toolexec.OutputFile:
			name := "out/pkg.a"
			if arg.Flag == "-asmhdr" {
				name = "out/asm.h"
			}
			p.outputs[name] = arg.Value
			p.action.Outputs = append(p.action.Outputs, name)
			arg.Value = name
		case toolexec.SourceFile:
			abs, err := filepath.Abs(arg.Value)
			if err != nil {
				return nil, err
			}
			logical, ok := sourcePath(abs, inv.Trimpath)
			if !ok {
				return nil, fmt.Errorf("%w for source %q", toolexec.ErrNoTrimpath, abs)
			}
			name := "src/" + strconv.Itoa(len(rewrites)) + "/" + filepath.Base(abs)
			if strings.ContainsAny(name, ";") || strings.Contains(logical, "=>") || strings.Contains(logical, ";") {
				return nil, fmt.Errorf("unrepresentable trimpath")
			}
			if err := p.addSource(name, arg.Value, inv.Trimpath); err != nil {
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
	// Keep the original rules for other //line directives.
	trim.Value = strings.Join(rewrites, ";") + ";" + trim.Value
	p.action.Command.Arguments = inv.Argv()
	return p, nil
}

// sourcePath follows cmd/internal/objabi's first-match, ASCII case folding
// and separator folding. An empty replacement strips the directory prefix.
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
				if n >= len(file) {
					return "??", true
				}
				return filepath.ToSlash(file[n+1:]), true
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
