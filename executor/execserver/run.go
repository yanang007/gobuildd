package execserver

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"

	"github.com/yanang007/gobuildd/executor"
)

// InputRootPlaceholder is the literal the client writes in an absolute
// -trimpath prefix; only the server fills it in, and only inside -trimpath
// (ADR 0010). It is never expanded anywhere else, so a source file or flag
// value cannot smuggle in a server path.
const InputRootPlaceholder = "${INPUT_ROOT}"

// Runner runs one compile action in its own directory under Root.
type Runner struct {
	blobs *Blobs
	tools *Toolchains
	opts  RunnerOptions
}

// RunnerOptions configures a Runner.
type RunnerOptions struct {
	// Root is the directory under which each action gets its own input root.
	Root string
	// Env is the allowlisted environment for the compile; the server's own
	// environment is never inherited. Each entry is "KEY=value". The action's
	// own Env is appended after these.
	Env []string
	// MaxOutputInline caps inline stdout/stderr bytes; 0 means no cap.
	MaxOutputInline int
}

// NewRunner returns a Runner over blobs and tools.
func NewRunner(blobs *Blobs, tools *Toolchains, opts RunnerOptions) *Runner {
	return &Runner{blobs: blobs, tools: tools, opts: opts}
}

// Root returns the runner's root directory.
func (r *Runner) Root() string { return r.opts.Root }

// Run stages action in its own directory, runs the registered compile with
// an allowlisted environment, collects the outputs and removes the
// directory. A dropped context cancels the compile and still removes the
// directory.
func (r *Runner) Run(ctx context.Context, action executor.Action) (executor.Result, error) {
	compilePath, ok := r.tools.Lookup(action.Toolchain)
	if !ok {
		return executor.Result{
			Status:   executor.StatusNoToolchain,
			Fallback: true,
			Message:  "no toolchain for " + firstLine(action.Toolchain),
		}, nil
	}

	for _, in := range action.Inputs {
		if !localPath(in.Path) {
			return badPath(in.Path), nil
		}
	}
	for _, rel := range action.Outputs {
		if !localPath(rel) {
			return badPath(rel), nil
		}
	}

	// Check every input is available before staging anything.
	var missing []string
	for _, in := range action.Inputs {
		if !r.blobs.Has(in.Digest) {
			missing = append(missing, in.Path)
		}
	}
	if len(missing) > 0 {
		return executor.Result{
			Status:   executor.StatusMissingInputs,
			Fallback: false, // the client uploads and retries; see the handler
			Message:  "missing inputs: " + strings.Join(missing, ", "),
		}, nil
	}

	dir, err := os.MkdirTemp(r.opts.Root, "action-*")
	if err != nil {
		return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}, nil
	}
	defer os.RemoveAll(dir)
	// compile makes relative sources absolute with its working directory,
	// which the OS reports with symlinks resolved (macOS: /var is
	// /private/var). The -trimpath prefix must name the same path, or the
	// rewrite does not apply and the output names the action directory.
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}

	if err := r.stageInputs(dir, action.Inputs); err != nil {
		return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}, nil
	}
	for _, rel := range action.Outputs {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, filepath.FromSlash(rel))), 0o777); err != nil {
			return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}, nil
		}
	}

	args := substituteCommand(action.Command, dir)
	cmd := exec.CommandContext(ctx, compilePath, args...)
	cmd.Dir = dir
	cmd.Env = append(append([]string(nil), r.opts.Env...), action.Env...)
	cmd.Env = append(cmd.Env, "PWD="+dir) // os.Getwd prefers $PWD when it names the cwd
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	res := executor.Result{
		Stdout: capBytes([]byte(stdout.String()), r.opts.MaxOutputInline),
		Stderr: capBytes([]byte(stderr.String()), r.opts.MaxOutputInline),
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errorsAs(runErr, &exitErr) {
			code := exitErr.ExitCode()
			if code < 0 {
				// Killed by a signal (OOM, limits) or could not start.
				return executor.Result{
					Status: executor.StatusExecFailed, Fallback: true,
					Message: runErr.Error(), Stderr: res.Stderr, Stdout: res.Stdout,
				}, nil
			}
			// Non-zero exit is a compile error: returned as is, no fallback.
			res.Status = executor.StatusCompileError
			res.Fallback = false
			res.ExitCode = code
			return res, nil
		}
		return executor.Result{
			Status: executor.StatusExecFailed, Fallback: true,
			Message: runErr.Error(), Stderr: res.Stderr, Stdout: res.Stdout,
		}, nil
	}

	outputs, err := r.collectOutputs(dir, action.Outputs)
	if err != nil {
		return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}, nil
	}
	res.Outputs = outputs
	return res, nil
}

// StageCommand returns the compile command line as it would run in root,
// with ${INPUT_ROOT} filled into -trimpath only. It is exported so a test
// can assert the substitution without running compile.
func (r *Runner) StageCommand(action executor.Action, root string) ([]string, error) {
	if _, ok := r.tools.Lookup(action.Toolchain); !ok {
		return nil, fmt.Errorf("no toolchain for %q", firstLine(action.Toolchain))
	}
	return substituteCommand(action.Command, root), nil
}

// stageInputs links or copies each input into dir at its relative path.
func (r *Runner) stageInputs(dir string, inputs []executor.File) error {
	for _, in := range inputs {
		src, ok := r.blobs.Path(in.Digest)
		if !ok {
			return fmt.Errorf("input %s went missing", in.Path)
		}
		dest := filepath.Join(dir, filepath.FromSlash(in.Path))
		if err := os.MkdirAll(filepath.Dir(dest), 0o777); err != nil {
			return err
		}
		if err := linkOrCopy(src, dest); err != nil {
			return err
		}
	}
	return nil
}

// collectOutputs reads each named output file from dir.
func (r *Runner) collectOutputs(dir string, outputs []string) (map[string][]byte, error) {
	out := make(map[string][]byte, len(outputs))
	for _, rel := range outputs {
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
		if err != nil {
			return nil, fmt.Errorf("read output %s: %w", rel, err)
		}
		out[rel] = data
	}
	return out, nil
}

// substituteCommand fills InputRootPlaceholder into -trimpath values only.
// Every other argument is passed through unchanged, so a source file or flag
// value cannot smuggle in a server path.
func substituteCommand(command []string, root string) []string {
	out := make([]string, len(command))
	copy(out, command)
	for i := range len(out) - 1 {
		if out[i] == "-trimpath" {
			out[i+1] = strings.ReplaceAll(out[i+1], InputRootPlaceholder, root)
		}
	}
	return out
}

// linkOrCopy hardlinks src to dest, falling back to a copy across devices.
func linkOrCopy(src, dest string) error {
	if err := os.Link(src, dest); err == nil {
		return nil
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dest, data, 0o666)
}

// firstLine returns s up to its first newline.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// errorsAs is errors.As, named so the runner file stays free of a direct
// errors import alias clash.
func errorsAs(err error, target **exec.ExitError) bool {
	return errors.As(err, target)
}

// capBytes truncates b to n bytes when n > 0.
func capBytes(b []byte, n int) []byte {
	if n > 0 && len(b) > n {
		return b[:n]
	}
	return b
}

// localPath reports whether rel is a relative "/"-separated path that stays
// inside the action directory.
func localPath(rel string) bool {
	return rel != "" && !strings.Contains(rel, "\\") && filepath.IsLocal(filepath.FromSlash(rel)) && path.Clean(rel) == rel
}

func badPath(rel string) executor.Result {
	return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: "path outside the input root: " + rel}
}

// CleanActions removes every entry under the actions root: directories left
// by actions that were running when the server stopped. It returns how many
// it removed.
func CleanActions(root string) (int, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	n := 0
	for _, e := range entries {
		if err := os.RemoveAll(filepath.Join(root, e.Name())); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
