package native

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

var dependencyName = regexp.MustCompile(`^dep/[0-9]+$`)
var sourceName = regexp.MustCompile(`^src/[0-9]+/[^/]+\.go$`)

// A plain compile has exactly one output, one importcfg, Go sources and the
// package archives referenced by that config. The stager creates these paths.
func validate(a executor.Action, inv toolexec.CompileInvocation) error {
	if !slices.Equal(a.Outputs, []string{"out/pkg.a"}) {
		return fmt.Errorf("unsupported outputs")
	}
	declared := map[string]bool{}
	for _, arg := range inv.Args {
		switch arg.Kind {
		case toolexec.FlagValue:
			continue
		case toolexec.SourceFile:
			if !sourceName.MatchString(arg.Value) || strings.ContainsAny(arg.Value, `\:*?"<>|`) {
				return fmt.Errorf("invalid source path")
			}
		case toolexec.OutputFile:
			if arg.Flag != "-o" || arg.Value != a.Outputs[0] {
				return fmt.Errorf("unexpected output %s", arg.Flag)
			}
			continue
		case toolexec.InputFile:
			if arg.Flag != "-importcfg" || arg.Value != "cfg/importcfg" {
				return fmt.Errorf("unexpected input %s", arg.Flag)
			}
		default:
			return fmt.Errorf("unsupported argument kind")
		}
		if _, ok := a.Inputs[arg.Value]; !ok {
			return fmt.Errorf("undeclared input %s", arg.Value)
		}
		declared[arg.Value] = true
	}
	folded := map[string]bool{}
	for name, d := range a.Inputs {
		if _, err := filepath.Localize(name); err != nil || !d.Valid() || (!declared[name] && !dependencyName.MatchString(name)) {
			return fmt.Errorf("invalid input %q", name)
		}
		lower := strings.ToLower(name)
		if folded[lower] {
			return fmt.Errorf("aliased input %q", name)
		}
		folded[lower] = true
	}
	return nil
}

type cappedBuffer struct{ data bytes.Buffer }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	n := len(p)
	b.data.Write(p[:min(n, executor.MaxDiagnosticBytes-b.data.Len())])
	return n, nil
}

func (s *server) run(ctx context.Context, a executor.Action) executor.Result {
	version := a.Platform[executor.Version]
	if a.Platform[executor.Tool] != "compile" || len(version) > 512 || !strings.HasPrefix(version, "compile version ") {
		return fail(executor.NoToolchain, fmt.Errorf("unknown compiler"))
	}
	env, err := a.Environment()
	if err != nil {
		return fail(executor.ExecFailed, err)
	}
	binary := s.compilers[version]
	if a.Command.Environment["GOEXPERIMENT"] != "" {
		binary = ""
		for _, candidate := range s.candidates {
			v, err := probe(ctx, candidate, env)
			if err == nil && version == v {
				binary = candidate
				break
			}
		}
	}
	if binary == "" {
		return fail(executor.NoToolchain, fmt.Errorf("install a Go toolchain reporting %q", version))
	}
	inv, err := toolexec.ParseCompile(version, a.Command.Arguments)
	if err == nil {
		err = validate(a, inv)
	}
	if err != nil {
		return fail(executor.ExecFailed, err)
	}
	release, err := s.admission.acquire(ctx, a.ImportPath)
	if err != nil {
		switch {
		case errors.Is(err, errDemandExceedsCapacity):
			return fail(executor.RejectedResources, err)
		case errors.Is(err, context.DeadlineExceeded):
			return fail(executor.QueueTimeout, err)
		default:
			return fail(executor.ExecFailed, err)
		}
	}
	defer release()
	dir, err := os.MkdirTemp(s.actions, "action-")
	if err != nil {
		return fail(executor.InternalError, err)
	}
	defer os.RemoveAll(dir)
	for name, d := range a.Inputs {
		if err := ctx.Err(); err != nil {
			return fail(executor.ExecFailed, err)
		}
		err := s.stage(dir, name, d)
		if os.IsNotExist(err) {
			return executor.Result{Status: executor.MissingInputs, Fallback: true, Missing: missing(s, a.Inputs, d)}
		}
		if err != nil {
			return fail(executor.InternalError, err)
		}
	}
	if err := checkImportConfig(dir, a.Inputs); err != nil {
		return fail(executor.ExecFailed, err)
	}
	if err := os.Mkdir(filepath.Join(dir, "out"), 0700); err != nil {
		return fail(executor.InternalError, err)
	}
	executor.ExpandInputRoot(&inv, filepath.ToSlash(dir))
	cmd := exec.CommandContext(ctx, binary, inv.Argv()...)
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr cappedBuffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err = runCompiler(ctx, cmd, filepath.Join(dir, "out"))
	res := executor.Result{Status: executor.OK, Stdout: stdout.data.Bytes(), Stderr: stderr.data.Bytes()}
	if err != nil {
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() < 1 || (runtime.GOOS == "windows" && uint32(exit.ExitCode()) >= 0xc0000000) {
			return fail(executor.ExecFailed, err)
		}
		res.Status = executor.CompileError
		res.ExitCode = exit.ExitCode()
		return res
	}
	f, err := os.Open(filepath.Join(dir, "out", "pkg.a"))
	if err != nil {
		return fail(executor.InternalError, err)
	}
	defer f.Close()
	d, err := s.cas.storeOutput(f)
	if err != nil {
		return fail(executor.InternalError, err)
	}
	res.Outputs = map[string]executor.Digest{"out/pkg.a": d}
	return res
}

func missing(s *server, inputs map[string]executor.Digest, first executor.Digest) []executor.Digest {
	result := []executor.Digest{first}
	seen := map[executor.Digest]bool{first: true}
	for _, d := range inputs {
		if seen[d] {
			continue
		}
		seen[d] = true
		f, err := s.open(d)
		if err == nil {
			f.Close()
		} else if os.IsNotExist(err) {
			result = append(result, d)
		}
	}
	return result
}

func (s *server) stage(dir, name string, d executor.Digest) error {
	blob, err := s.open(d)
	if err != nil {
		return err
	}
	defer blob.Close()
	file := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	err = d.Verify(f, blob)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func checkImportConfig(dir string, inputs map[string]executor.Digest) error {
	if inputs["cfg/importcfg"].Size > executor.MaxMessageBytes {
		return fmt.Errorf("importcfg too large")
	}
	data, err := os.ReadFile(filepath.Join(dir, "cfg", "importcfg"))
	if err != nil {
		return err
	}
	cfg, err := toolexec.ParseImportConfig(data)
	if err != nil {
		return err
	}
	deps := map[string]bool{}
	for _, file := range cfg.PackageFile {
		if _, ok := inputs[file]; !ok || !dependencyName.MatchString(file) {
			return fmt.Errorf("invalid packagefile %q", file)
		}
		deps[file] = true
	}
	for name := range inputs {
		if path.Dir(name) == "dep" && !deps[name] {
			return fmt.Errorf("unreferenced archive %q", name)
		}
	}
	return nil
}
