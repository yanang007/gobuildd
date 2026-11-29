package native

import (
	"context"
	"errors"
	"fmt"
	"io"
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
var embedName = regexp.MustCompile(`^embed/[0-9]+$`)
var sourceName = regexp.MustCompile(`^src/[0-9]+/[^/]+\.go$`)

// Validate staged paths against the files declared by compiler arguments.
func validate(a executor.Action, inv toolexec.CompileInvocation) error {
	var outputs []string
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
			if name, ok := executor.CompileOutput(arg.Flag); !ok || arg.Value != name {
				return fmt.Errorf("unexpected output %s", arg.Flag)
			}
			outputs = append(outputs, arg.Value)
			continue
		case toolexec.InputFile:
			if arg.Value != "cfg/"+arg.Flag[1:] {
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
	if !slices.Equal(outputs, a.Outputs) {
		return fmt.Errorf("unexpected output manifest")
	}
	folded := map[string]bool{}
	for name, d := range a.Inputs {
		if _, err := filepath.Localize(name); err != nil || !d.Valid() || (!declared[name] && !dependencyName.MatchString(name) && !embedName.MatchString(name)) {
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

// Read small streams inline. Large streams stay on disk and travel through
// the same digest-verified blob endpoint as compiler outputs.
func (s *server) diagnostic(ctx context.Context, f *os.File, blobs bool) ([]byte, *executor.Digest, error) {
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		return nil, nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, nil, err
	}
	if size <= executor.MaxDiagnosticBytes {
		data, err := io.ReadAll(io.LimitReader(f, size))
		return data, nil, err
	}
	if !blobs {
		return nil, nil, fmt.Errorf("client does not support diagnostic blobs")
	}
	d, err := s.cas.storeOutput(ctx, f)
	return nil, &d, err
}

func (s *server) run(ctx context.Context, a executor.Action, tag string, diagnosticBlobs bool) executor.Result {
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
	if err == nil {
		err = a.ResolveLineDirectives(&inv)
	}
	if err != nil {
		return fail(executor.ExecFailed, err)
	}
	phase := s.metrics.phases(a, tag)
	phase("queue")
	defer phase("")
	release, err := s.admission.acquire(ctx, a.ImportPath, tag)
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
	phase("stage")
	dir, err := os.MkdirTemp(s.actions, "action-")
	if err != nil {
		return fail(executor.InternalError, err)
	}
	defer os.RemoveAll(dir)
	for name, d := range a.Inputs {
		if err := ctx.Err(); err != nil {
			return fail(executor.ExecFailed, err)
		}
		err := s.stage(ctx, dir, name, d, tag)
		if ctx.Err() != nil {
			return fail(executor.ExecFailed, ctx.Err())
		}
		if os.IsNotExist(err) {
			return executor.Result{Status: executor.MissingInputs, Fallback: true, Missing: missing(s, a.Inputs, d)}
		}
		if err != nil {
			return fail(executor.InternalError, err)
		}
	}
	if err := checkConfigs(dir, a.Inputs); err != nil {
		return fail(executor.ExecFailed, err)
	}
	if err := os.Mkdir(filepath.Join(dir, "out"), 0700); err != nil {
		return fail(executor.InternalError, err)
	}
	executor.ExpandInputRoot(&inv, filepath.ToSlash(dir))
	args := inv.Argv()
	// Source-specific trimpath rules can grow well beyond the original
	// command's length. Go tools accept one escaped argument per line.
	argBytes := 0
	for _, arg := range args {
		argBytes += len(arg) + 1
	}
	if argBytes > 14<<10 {
		encoder := strings.NewReplacer("\\", "\\\\", "\n", "\\n")
		var data strings.Builder
		for _, arg := range args {
			encoder.WriteString(&data, arg)
			data.WriteByte('\n')
		}
		if err := os.WriteFile(filepath.Join(dir, "args"), []byte(data.String()), 0600); err != nil {
			return fail(executor.InternalError, err)
		}
		args = []string{"@args"}
	}
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Dir = dir
	cmd.Env = env
	stdout, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		return fail(executor.InternalError, err)
	}
	defer stdout.Close()
	stderr, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		return fail(executor.InternalError, err)
	}
	defer stderr.Close()
	cmd.Stdout, cmd.Stderr = stdout, stderr
	phase("run")
	err = runCompiler(ctx, cmd, filepath.Join(dir, "out"))
	phase("")
	res := executor.Result{Status: executor.OK}
	if err != nil {
		var exit *exec.ExitError
		if ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() < 1 || (runtime.GOOS == "windows" && uint32(exit.ExitCode()) >= 0xc0000000) {
			return fail(executor.ExecFailed, err)
		}
		res.Status = executor.CompileError
		res.ExitCode = exit.ExitCode()
	}
	res.Stdout, res.StdoutDigest, err = s.diagnostic(ctx, stdout, diagnosticBlobs)
	if err != nil {
		return fail(executor.InternalError, err)
	}
	res.Stderr, res.StderrDigest, err = s.diagnostic(ctx, stderr, diagnosticBlobs)
	if err != nil {
		return fail(executor.InternalError, err)
	}
	if res.Status == executor.CompileError {
		return res
	}
	res.Outputs = make(map[string]executor.Digest)
	for _, name := range a.Outputs {
		f, err := os.Open(filepath.Join(dir, name))
		if err != nil {
			return fail(executor.InternalError, err)
		}
		d, err := s.cas.storeOutput(ctx, f)
		f.Close()
		if err != nil {
			return fail(executor.InternalError, err)
		}
		res.Outputs[name] = d
	}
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
		f, _, err := s.open(d)
		if err == nil {
			f.Close()
		} else if os.IsNotExist(err) {
			result = append(result, d)
		}
	}
	return result
}

func (s *server) stage(ctx context.Context, dir, name string, d executor.Digest, tag string) error {
	blob, source, err := s.open(d)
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
	err = d.Verify(f, executor.WithContext(ctx, blob))
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr == nil && s.metrics != nil {
		s.metrics.inputBytes.WithLabelValues(source, tag).Add(float64(d.Size))
	}
	return closeErr
}

func checkConfigs(dir string, inputs map[string]executor.Digest) error {
	referenced := map[string]bool{}
	for _, name := range []string{"cfg/importcfg", "cfg/embedcfg"} {
		d, ok := inputs[name]
		if !ok {
			continue
		}
		if d.Size > executor.MaxMessageBytes {
			return fmt.Errorf("%s too large", name)
		}
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		var files map[string]string
		var pattern *regexp.Regexp
		if name == "cfg/importcfg" {
			cfg, err := toolexec.ParseImportConfig(data)
			if err != nil {
				return err
			}
			files, pattern = cfg.PackageFile, dependencyName
		} else {
			cfg, err := toolexec.ParseEmbedConfig(data)
			if err != nil {
				return err
			}
			files, pattern = cfg.Files, embedName
		}
		for _, file := range files {
			if _, ok := inputs[file]; !ok || !pattern.MatchString(file) {
				return fmt.Errorf("invalid %s reference %q", name, file)
			}
			referenced[file] = true
		}
	}
	for name := range inputs {
		if (path.Dir(name) == "dep" || path.Dir(name) == "embed") && !referenced[name] {
			return fmt.Errorf("unreferenced input %q", name)
		}
	}
	return nil
}
