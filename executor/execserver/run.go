package execserver

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/cas"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// InstrumentationName is the name of the tracer that starts the runner's
// own spans (admission).
const InstrumentationName = "github.com/yanang007/gobuildd/executor/execserver"

// AdmissionSpanName is the name of the span that covers an action's wait
// for resources. It is a child of the span in the action's context and
// ends before the compile starts.
const AdmissionSpanName = "admission"

// ExecResultAttr is the admission span attribute that says how the wait
// ended: ExecResultAdmitted when the action was admitted, else the result
// status, such as executor.StatusRejectedResources or
// executor.StatusQueueTimeout.
const ExecResultAttr = "gobuildd.exec.result"

// ExecResultAdmitted is the ExecResultAttr value of an action that was
// admitted. Every other value is the executor.Status* of the result the
// action ended with before it could run.
const ExecResultAdmitted = "ok"

// Runner runs one compile action in its own directory under Root.
type Runner struct {
	store  cas.CAS
	tools  *Toolchains
	opts   RunnerOptions
	tracer trace.Tracer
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
	// Handler runs the staged compile, as a protocol/toolexec invocation in
	// the action directory. nil means toolexec.Exec. The tool's stdout and
	// stderr are returned to the client, so its interceptors keep ADR 0011's
	// error isolation: they never rewrite or drop the tool's stdout or stderr
	// (teeing is allowed), and they report their own warnings through an
	// injected logger or writer, never the tool's stderr.
	Handler toolexec.Handler
	// TracerProvider starts the runner's own spans; nil records none. The
	// caller owns it and shuts it down.
	TracerProvider trace.TracerProvider
}

// NewRunner returns a Runner over store and tools.
func NewRunner(store cas.CAS, tools *Toolchains, opts RunnerOptions) *Runner {
	if opts.Handler == nil {
		opts.Handler = toolexec.Exec
	}
	tp := opts.TracerProvider
	if tp == nil {
		tp = noop.NewTracerProvider()
	}
	return &Runner{store: store, tools: tools, opts: opts, tracer: tp.Tracer(InstrumentationName)}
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
// an allowlisted environment through the Handler, collects the outputs and
// removes the directory. A dropped context cancels the compile and still
// removes the directory.
func (r *Runner) Run(ctx context.Context, action executor.Action) (executor.Result, error) {
	res, _, err := r.RunTimed(ctx, action)
	return res, err
}

// Timing is how long an action spent in each phase.
type Timing struct {
	Queue, Stage, Run time.Duration
	// Queued, Staged and Ran report which phases happened, since a phase
	// can take less time than the clock resolution.
	Queued, Staged, Ran bool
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
	if err := executor.CheckCompileInRoot(action.Command); err != nil {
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
	digests := make([]cas.Digest, len(action.Inputs))
	for i, in := range action.Inputs {
		digests[i] = in.Digest
	}
	missing, err := r.store.Missing(ctx, digests, cas.Input)
	if err != nil {
		return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}, nil
	}
	if len(missing) > 0 {
		// Missing preserves request order, including repeated digests.
		var paths []string
		for _, in := range action.Inputs {
			if len(paths) < len(missing) && bytes.Equal(in.Digest, missing[len(paths)]) {
				paths = append(paths, in.Path)
			}
		}
		return executor.Result{
			Status:   executor.StatusMissingInputs,
			Fallback: false, // the client uploads and retries; see the handler
			Message:  "missing inputs: " + strings.Join(paths, ", "),
		}, nil
	}

	if r.opts.Admission != nil {
		start := time.Now()
		release, res, ok := r.admitTraced(ctx, action)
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

	for _, in := range action.Inputs {
		if err := r.stageInput(ctx, dir, in); err != nil {
			// A trim or eviction during admission can invalidate the earlier check.
			if errors.Is(err, cas.ErrMiss) {
				return executor.Result{Status: executor.StatusMissingInputs, Message: "missing inputs: " + in.Path}, nil
			}
			return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: fmt.Sprintf("stage %s: %v", in.Path, err)}, nil
		}
	}
	for _, rel := range action.Outputs {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, filepath.FromSlash(rel))), 0o777); err != nil {
			return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}, nil
		}
	}

	args, err := stageCommand(compileEvent(action.Command), dir)
	if err != nil {
		return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}, nil
	}
	tm.Stage, tm.Staged = time.Since(stageStart), true

	// The compile runs as a toolexec invocation, so the same interceptors
	// as on the client (tool span, resource usage) observe it, and its span
	// has the client's tool span name and attributes.
	ev := toolexec.Parse(append([]string{compilePath}, args...), importPath(action))
	env := append(append([]string(nil), r.opts.Env...), action.Env...)
	env = append(env, "PWD="+dir) // os.Getwd prefers $PWD when it names the cwd
	var stdout, stderr strings.Builder
	inv := toolexec.NewInvocation(ev, env, dir, nil, &stdout, &stderr)

	runStart := time.Now()
	tres := r.opts.Handler(ctx, inv)
	// tm.Run times the whole Handler, so it includes the interceptors'
	// overhead (tool span, resource usage), not only compile itself.
	tm.Run, tm.Ran = time.Since(runStart), true

	res := executor.Result{
		Stdout: capBytes([]byte(stdout.String()), r.opts.MaxOutputInline),
		Stderr: capBytes([]byte(stderr.String()), r.opts.MaxOutputInline),
	}
	if fres, failed := classify(ev, tres, res); failed {
		return fres, nil
	}

	outputs, err := r.collectOutputs(dir, action.Outputs)
	if err != nil {
		return executor.Result{Status: executor.StatusInternalError, Fallback: true, Message: err.Error()}, nil
	}
	res.Outputs = outputs
	return res, nil
}

// classify maps how the compile ended to a Result. failed is true when the
// compile did not exit 0, and res is then the Result to return; when it
// exited 0, failed is false and res is empty. out carries the compile's
// captured stdout and stderr.
//   - Killed by a signal, or not started or waited for (Result.Signal or
//     Result.Err): exec_failed with fallback, worded as the client words it
//     (Event.Classify).
//   - A non-zero exit: ExitStatus decides between exec_failed (a Windows
//     kill or crash, with no output) and compile_error, which is returned
//     as is with no fallback.
func classify(ev toolexec.Event, tres toolexec.Result, out executor.Result) (res executor.Result, failed bool) {
	execFailed := func(o toolexec.Outcome) executor.Result {
		return executor.Result{
			Status: executor.StatusExecFailed, Fallback: true,
			Message: o.Err.Error(), Stdout: out.Stdout, Stderr: out.Stderr,
		}
	}
	o := ev.Classify(tres)
	switch {
	case !o.Exited:
		return execFailed(o), true
	case o.ExitCode == 0:
		return executor.Result{}, false
	case ExitStatus(runtime.GOOS, o.ExitCode, out.Stdout, out.Stderr) == executor.StatusExecFailed:
		return execFailed(o), true
	}
	out.Status = executor.StatusCompileError
	out.Fallback = false
	out.ExitCode = o.ExitCode
	return out, true
}

// importPath is the action's package as TOOLEXEC_IMPORTPATH named it on the
// client (executor.PropImportPath), so the remote tool span has the client
// tool span's name even for a test variant such as "p [p.test]". An action
// without it, such as one built by hand, falls back to PropPackage.
func importPath(action executor.Action) string {
	if p := action.Platform[executor.PropImportPath]; p != "" {
		return p
	}
	return action.Platform[executor.PropPackage]
}

// StageCommand returns the compile command line as it would run in root,
// with executor.InputRootPlaceholder filled into -trimpath only. It is exported so a test
// can assert the substitution without running compile.
func (r *Runner) StageCommand(action executor.Action, root string) ([]string, error) {
	if _, ok := r.tools.Lookup(action.Toolchain); !ok {
		return nil, fmt.Errorf("no toolchain for %q", firstLine(action.Toolchain))
	}
	return stageCommand(compileEvent(action.Command), root)
}

// Each input gets a private copy. The compiler cannot write through to
// the CAS and eviction cannot affect a running action.
func (r *Runner) stageInput(ctx context.Context, dir string, in executor.File) error {
	dest := filepath.Join(dir, filepath.FromSlash(in.Path))
	if err := os.MkdirAll(filepath.Dir(dest), 0o777); err != nil {
		return err
	}
	body, err := r.store.Open(ctx, in.Digest, cas.Input)
	if err != nil {
		return err
	}
	defer body.Close()
	out, err := os.OpenFile(dest, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return err
	}
	dg, n, err := executor.DigestReader(io.TeeReader(body, out))
	if err := errors.Join(err, out.Close()); err != nil {
		return err
	}
	if n != in.Size {
		return fmt.Errorf("input size %d, want %d", n, in.Size)
	}
	if !bytes.Equal(dg, in.Digest) {
		return errors.New("input digest mismatch")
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

// admitTraced is admit inside an AdmissionSpanName span, a child of the
// span in ctx, that records how the wait ended in ExecResultAttr. The span
// ends before admitTraced returns, so the compile's span is a sibling of
// it, not a child.
func (r *Runner) admitTraced(ctx context.Context, action executor.Action) (func(), executor.Result, bool) {
	sctx, span := r.tracer.Start(ctx, AdmissionSpanName)
	defer span.End()
	release, res, ok := r.admit(sctx, action)
	if ok {
		span.SetAttributes(attribute.String(ExecResultAttr, ExecResultAdmitted))
	} else {
		span.SetAttributes(attribute.String(ExecResultAttr, res.Status))
		span.SetStatus(codes.Error, res.Message)
	}
	return release, res, ok
}

// admit waits for the action's demand. When it cannot run, ok is false and
// res says why, with fallback allowed. The wait ends a little before the
// client's own timeout, so the client still gets the answer.
func (r *Runner) admit(ctx context.Context, action executor.Action) (release func(), res executor.Result, ok bool) {
	qctx := ctx
	wait := action.QueueTimeout
	if action.Timeout > 0 {
		// Reserve 10% of the total timeout for returning the result.
		limit := action.Timeout - action.Timeout/10
		if wait <= 0 || limit < wait {
			wait = limit
		}
	}
	if wait > 0 {
		var cancel context.CancelFunc
		qctx, cancel = context.WithTimeout(ctx, wait)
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

// ExitStatus classifies a non-zero exit of compile on hostOS: exec_failed
// for a kill or a crash, which allows fallback, else compile_error. A Unix
// signal arrives as toolexec.Result.Signal and is classified before this;
// code < 0 still means one, as os/exec reports it. Windows has no signals: a
// killed process exits with the code its killer chose (1 for taskkill /F)
// and a crash with an NTSTATUS; compile always prints a diagnostic on a real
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
