package execserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/protocol/toolexec"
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
	// Admission, when set, bounds the resources running actions use; each
	// action's demand comes from Demand by its package.
	Admission *Admission
	Demand    *Demand
}

// NewRunner returns a Runner over blobs and tools.
func NewRunner(blobs *Blobs, tools *Toolchains, opts RunnerOptions) *Runner {
	return &Runner{blobs: blobs, tools: tools, opts: opts}
}

// Root returns the runner's root directory.
func (r *Runner) Root() string { return r.opts.Root }

// Status reports the admission state and how many action directories exist.
func (r *Runner) Status() executor.StatusResponse {
	st := executor.StatusResponse{Capacity: map[string]int64{}, InUse: map[string]int64{}}
	if a := r.opts.Admission; a != nil {
		st.Capacity, st.InUse, st.Queue = a.Capacity(), a.InUse(), a.QueueLen()
	}
	if entries, err := os.ReadDir(r.opts.Root); err == nil {
		st.Actions = len(entries)
	}
	return st
}

// Run stages action in its own directory, runs the registered compile with
// an allowlisted environment, collects the outputs and removes the
// directory. A dropped context cancels the compile and still removes the
// directory.
func (r *Runner) Run(ctx context.Context, action executor.Action) (executor.Result, error) {
	res, _, err := r.RunTimed(ctx, action)
	return res, err
}

// Timing is how long an action spent in each phase, and the input bytes it
// staged by where they came from (SourceGOCACHE, SourceCAS).
type Timing struct {
	Queue, Stage, Run time.Duration
	// Queued, Staged and Ran report which phases happened, since a phase
	// can take less time than the clock resolution.
	Queued, Staged, Ran bool
	Inputs              map[string]int64
}

// RunTimed is Run that also reports the action's Timing.
func (r *Runner) RunTimed(ctx context.Context, action executor.Action) (executor.Result, Timing, error) {
	var tm Timing
	res, err := r.run(ctx, action, &tm)
	return res, tm, err
}

func (r *Runner) run(ctx context.Context, action executor.Action, tm *Timing) (executor.Result, error) {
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
	// The command comes from the client: it may name only files inside the
	// action directory, so compile cannot read or write host files such as
	// the host GOCACHE, the scratch CAS or another action's directory.
	if err := toolexec.CheckCompileInRoot(action.Command); err != nil {
		return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: "refused command: " + err.Error()}, nil
	}
	inputs := make(map[string]bool, len(action.Inputs))
	for _, in := range action.Inputs {
		inputs[in.Path] = true
	}
	for _, rel := range action.Outputs {
		if !localPath(rel) {
			return badPath(rel), nil
		}
		if inputs[rel] {
			return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: "output is also an input: " + rel}, nil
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

	if r.opts.Admission != nil {
		start := time.Now()
		release, res, ok := r.admit(ctx, action)
		tm.Queue, tm.Queued = time.Since(start), true
		if !ok {
			return res, nil
		}
		defer release()
	}
	stageStart := time.Now()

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

	if tm.Inputs, err = r.stageInputs(dir, action.Inputs); err != nil {
		return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}, nil
	}
	for _, rel := range action.Outputs {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, filepath.FromSlash(rel))), 0o777); err != nil {
			return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}, nil
		}
	}

	tm.Stage, tm.Staged = time.Since(stageStart), true
	args := substituteCommand(action.Command, dir)
	cmd := exec.CommandContext(ctx, compilePath, args...)
	cmd.WaitDelay = 5 * time.Second // a dropped client kills compile; do not hang on its pipes
	cmd.Dir = dir
	cmd.Env = append(append([]string(nil), r.opts.Env...), action.Env...)
	cmd.Env = append(cmd.Env, "PWD="+dir) // os.Getwd prefers $PWD when it names the cwd
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runStart := time.Now()
	runErr := cmd.Run()
	tm.Run, tm.Ran = time.Since(runStart), true
	res := executor.Result{
		Stdout: capBytes([]byte(stdout.String()), r.opts.MaxOutputInline),
		Stderr: capBytes([]byte(stderr.String()), r.opts.MaxOutputInline),
	}
	if runErr != nil {
		var exitErr *exec.ExitError
		if errorsAs(runErr, &exitErr) {
			code := exitErr.ExitCode()
			if ExitStatus(runtime.GOOS, code, res.Stdout, res.Stderr) == executor.StatusExecFailed {
				// Killed by a signal (OOM, limits), or crashed.
				return executor.Result{
					Status: executor.StatusExecFailed, Fallback: true,
					Message: runErr.Error(), Stderr: res.Stderr, Stdout: res.Stdout,
				}, nil
			}
			// A compile error: returned as is, no fallback.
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

// stageInputs copies each input into dir at its relative path. A copy, not
// a hard link: compile must not be able to write through an input into the
// host GOCACHE or the scratch CAS, and a copy also outlives a CAS eviction
// or a GOCACHE trim while the action runs.
func (r *Runner) stageInputs(dir string, inputs []executor.File) (map[string]int64, error) {
	bytes := map[string]int64{}
	for _, in := range inputs {
		src, source, ok := r.blobs.PathSource(in.Digest)
		if !ok {
			return bytes, fmt.Errorf("input %s went missing", in.Path)
		}
		dest := filepath.Join(dir, filepath.FromSlash(in.Path))
		if err := os.MkdirAll(filepath.Dir(dest), 0o777); err != nil {
			return bytes, err
		}
		if err := copyFile(src, dest); err != nil {
			return bytes, err
		}
		bytes[source] += in.Size
	}
	return bytes, nil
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

// copyFile copies src to a new file dest.
func copyFile(src, dest string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return err
}

// admit waits for the action's demand. When it cannot run, ok is false and
// res says why, with fallback allowed. The wait ends a little before the
// client's own timeout, so the client still gets the answer.
func (r *Runner) admit(ctx context.Context, action executor.Action) (release func(), res executor.Result, ok bool) {
	qctx := ctx
	if action.Timeout > 0 {
		var cancel context.CancelFunc
		qctx, cancel = context.WithTimeout(ctx, action.Timeout*9/10)
		defer cancel()
	}
	demand := r.opts.Demand.For(action.Platform[executor.PropPackage])
	release, err := r.opts.Admission.Acquire(qctx, demand)
	switch {
	case err == nil:
		return release, executor.Result{}, true
	case errors.Is(err, ErrRejected):
		return nil, executor.Result{Status: executor.StatusRejectedResources, Fallback: true, Message: err.Error()}, false
	default:
		return nil, executor.Result{Status: executor.StatusQueueTimeout, Fallback: true, Message: err.Error()}, false
	}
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

// BlobPath returns where the runner's blobs hold digest dg.
func (r *Runner) BlobPath(dg executor.Digest) (string, bool) { return r.blobs.Path(dg) }

// ExitStatus classifies how compile ended on hostOS: exec_failed for a kill
// or a crash, which allows fallback, else compile_error. On Unix a kill is
// a signal (exit code -1 from os/exec). Windows has no signals: a killed
// process exits with the code its killer chose (1 for taskkill /F) and a
// crash with an NTSTATUS; compile always prints a diagnostic on a real
// error, so an exit with no output at all is a kill or a crash.
func ExitStatus(hostOS string, code int, stdout, stderr []byte) string {
	switch {
	case code < 0 && hostOS != "windows":
		return executor.StatusExecFailed
	case hostOS == "windows" && len(stdout) == 0 && len(stderr) == 0:
		return executor.StatusExecFailed
	}
	return executor.StatusCompileError
}
