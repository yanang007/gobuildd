// Package dispatch is a protocol/toolexec interceptor that sends the
// compile of selected packages to an executor instead of running it on the
// client machine (ADR 0010).
//
// The interceptor keeps the remote run, returning its Result without
// calling next, when the compile ran remotely: it exited zero, or it failed
// with a compile error that the executor does not let fall back. Any other
// outcome is a fallback, and the interceptor calls next so that the tool
// compiles locally.
//
// It reads the Event and the compile view cached on it (Event.Compile) and
// never parses the arguments itself. It records its Decision, including
// the fallback reason, on the span in ctx as Attr, through the
// OpenTelemetry API only; with tracing off that is a no-op span. It follows
// the contract of protocol/toolexec: it never writes text of its own to the
// tool's stdout or stderr, where only a kept remote compile's own output is
// replayed, and it reports every Outcome, with any error, to
// Options.Report. Install a default slog handler that keeps warnings off
// tool stdio. The interceptor logs each Outcome.Err itself.
//
// The package imports none of gobuildd's internal packages. The program
// that builds the chain creates the Dispatcher once and injects the
// Executor (such as executor/remote), the package selection and an
// optional recorder.
package dispatch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Attr is the span attribute holding a compile's Decision: "remote",
// "local" or "fallback:<reason>".
const Attr = "gobuildd.dispatch"

// Blob is one input blob of an action that ran remotely, for Options.Record.
type Blob struct {
	Digest executor.Digest
	Open   func() (io.ReadCloser, error)
}

// Options configures New.
type Options struct {
	// Executor runs dispatched compiles. Nil means none is configured, and
	// every selected compile falls back with reason no_url.
	Executor executor.Executor
	// Select reports whether the compile of a package is dispatched, given
	// its import path as toolexec.MatchImportPath returns it. Nil selects
	// none.
	Select func(importPath string) bool
	// Timeout bounds queueing and execution of one dispatched compile; zero
	// means no bound beyond ctx.
	Timeout time.Duration
	// QueueTimeout bounds the wait for executor resources. Zero uses only Timeout.
	QueueTimeout time.Duration
	// Record, if set, is called with every action that ran remotely (it
	// exited zero or failed with a compile error), its input blobs and its
	// result, e.g. to write a debug recording for replay. An error is
	// reported in the Outcome and changes nothing else.
	Record func(action executor.Action, blobs []Blob, res executor.Result) error
	// Report, if set, receives the Outcome of every invocation the
	// interceptor sees, for decisions and statistics. It must never write to
	// the tool's stdout or stderr.
	Report func(Outcome)
}

// Dispatcher dispatches selected compiles. It is built once, when the
// chain is assembled.
type Dispatcher struct {
	exec         executor.Executor
	sel          func(string) bool
	timeout      time.Duration
	queueTimeout time.Duration
	record       func(executor.Action, []Blob, executor.Result) error
	report       func(Outcome)
	// version runs `<compile> -V=full`; nil means versionFull. Tests
	// replace it.
	version func(compile string, env []string) (string, error)
}

// New returns a Dispatcher for o.
func New(o Options) *Dispatcher {
	return &Dispatcher{
		exec: o.Executor, sel: o.Select,
		timeout: o.Timeout, queueTimeout: o.QueueTimeout,
		record: o.Record, report: o.Report,
	}
}

// Interceptor returns the dispatch interceptor. For each invocation it
// calls Try, sets Attr to the Decision on the span in ctx and passes the
// Outcome to Options.Report. It returns the remote compile's exit code when
// the remote run is kept, and otherwise calls next.
func (d *Dispatcher) Interceptor() toolexec.Interceptor {
	return func(ctx context.Context, inv *toolexec.Invocation, next toolexec.Handler) toolexec.Result {
		ev := inv.Event()
		out := d.Try(ctx, &ev, inv.Env(), inv.Stdout(), inv.Stderr())
		decision := out.Decision()
		trace.SpanFromContext(ctx).SetAttributes(attribute.String(Attr, decision))
		if out.Err != nil {
			slog.Warn("dispatch", "decision", decision, "err", out.Err)
		}
		if d.report != nil {
			d.report(out)
		}
		if out.Handled {
			return toolexec.Result{ExitCode: out.ExitCode}
		}
		return next(ctx, inv)
	}
}

// Outcome is what a dispatch attempt did.
type Outcome struct {
	// Handled reports that the compile ran remotely (successfully or with a
	// compile error) and ExitCode is final. When false the caller compiles
	// locally.
	Handled  bool
	ExitCode int
	// Reason is empty for a remote compile, "local" when the package is not
	// selected, and otherwise the fallback reason: a short code, with a
	// detail after ":" for some (no_toolchain:go1.25.12, unknown_flag:-B).
	Reason string
	// Err, when set, explains the fallback or a recording failure, for the
	// warnings log.
	Err error
}

// Decision is the Attr span attribute value and the spool record:
// "remote", "local" or "fallback:<reason>".
func (o Outcome) Decision() string {
	switch {
	case o.Handled:
		return "remote"
	case o.Reason == "local":
		return "local"
	}
	return "fallback:" + o.Reason
}

// Try dispatches the tool invocation ev when it is a selected compile,
// within ctx and Options.Timeout. It reads the compile view cached on ev
// and never parses the arguments itself. stdout and stderr receive only the
// compile's own output, and only when the remote run is kept.
func (d *Dispatcher) Try(ctx context.Context, ev *toolexec.Event, env []string, stdout, stderr io.Writer) Outcome {
	if ev.Tool != executor.ToolCompile || ev.VersionProbe {
		return Outcome{Reason: "local"}
	}
	pkg := toolexec.MatchImportPath(ev.ImportPath)
	if d.sel == nil || !d.sel(pkg) {
		return Outcome{Reason: "local"}
	}
	if d.exec == nil {
		return Outcome{Reason: "no_url"}
	}
	p, err := plan(ev)
	if err != nil {
		return Outcome{Reason: planReason(err), Err: err}
	}
	// The executor compiles for the GOOS and GOARCH in the action's
	// environment, or for its own host when they are unset, so an action
	// without them would silently build another platform's output on an
	// executor of a different OS or architecture. The check follows plan so
	// that a command line dispatch cannot parse is reported as such.
	goos, _ := lookupEnv(env, "GOOS")
	goarch, _ := lookupEnv(env, "GOARCH")
	if goos == "" || goarch == "" {
		return Outcome{Reason: "no_platform"}
	}
	versionOf := d.version
	if versionOf == nil {
		versionOf = versionFull
	}
	version, err := versionOf(ev.Path, env)
	if err != nil {
		return Outcome{Reason: "version_probe", Err: err}
	}
	p.action.Toolchain = version
	p.action.Env = allowedEnv(env)
	p.action.Platform = map[string]string{
		executor.PropTool:       executor.ToolCompile,
		executor.PropVersion:    version,
		executor.PropGOOS:       goos,
		executor.PropGOARCH:     goarch,
		executor.PropPackage:    pkg,
		executor.PropImportPath: ev.ImportPath,
	}
	p.action.Timeout = d.timeout
	p.action.QueueTimeout = d.queueTimeout

	if d.timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, d.timeout)
		defer cancel()
	}
	res, err := d.run(ctx, p)
	if err != nil {
		return Outcome{Reason: "network", Err: err}
	}
	var recErr error
	if d.record != nil && (res.Status == "" || res.Status == executor.StatusCompileError) {
		if err := d.record(p.action, p.recordBlobs(), res); err != nil {
			recErr = fmt.Errorf("record action: %w", err)
		}
	}
	out := d.finish(p, res, stdout, stderr)
	if out.Err == nil {
		out.Err = recErr
	}
	return out
}

// finish obeys the server's result: it writes the outputs and replays the
// compile's own output when the compile ran remotely, and asks for a local
// compile when the server allows fallback.
func (d *Dispatcher) finish(p *dispatchPlan, res executor.Result, stdout, stderr io.Writer) Outcome {
	switch {
	case res.Status == "" && res.ExitCode == 0:
		if err := p.writeOutputs(res.Outputs); err != nil {
			return Outcome{Reason: "write_output", Err: err}
		}
	case res.Status == executor.StatusCompileError && !res.Fallback:
	default:
		var err error
		if res.Message != "" {
			err = errors.New(res.Message)
		}
		return Outcome{Reason: fallbackReason(res, p.action.Toolchain), Err: err}
	}
	stdout.Write(p.mapOutput(res.Stdout))
	stderr.Write(p.mapOutput(res.Stderr))
	return Outcome{Handled: true, ExitCode: res.ExitCode}
}

// planReason is the fallback reason for a refused compile plan.
func planReason(err error) string {
	detail := func(base error) string {
		rest := strings.TrimPrefix(err.Error(), base.Error())
		return strings.Trim(strings.TrimSpace(rest), `"`)
	}
	switch {
	case errors.Is(err, toolexec.ErrUnknownFlag):
		return "unknown_flag:" + detail(toolexec.ErrUnknownFlag)
	case errors.Is(err, errUnsupportedFlag):
		return "unsupported_flag:" + detail(errUnsupportedFlag)
	case errors.Is(err, toolexec.ErrResponseFile):
		return "response_file"
	case errors.Is(err, errNoTrimpath):
		return "no_trimpath"
	case errors.Is(err, errOutsideTrimpath):
		return "outside_trimpath"
	}
	return "not_dispatchable"
}

// run uploads the missing inputs and executes, uploading once more and
// retrying when the server still reports missing inputs.
func (d *Dispatcher) run(ctx context.Context, p *dispatchPlan) (executor.Result, error) {
	if err := d.upload(ctx, p); err != nil {
		return executor.Result{}, err
	}
	res, err := d.exec.Execute(ctx, p.action)
	if err != nil || res.Status != executor.StatusMissingInputs {
		return res, err
	}
	if err := d.upload(ctx, p); err != nil {
		return executor.Result{}, err
	}
	res, err = d.exec.Execute(ctx, p.action)
	if err == nil && res.Status == executor.StatusMissingInputs {
		res.Fallback = true
	}
	return res, err
}

// upload sends the inputs the executor does not have.
func (d *Dispatcher) upload(ctx context.Context, p *dispatchPlan) error {
	digests := make([]executor.Digest, 0, len(p.action.Inputs))
	seen := map[string]bool{}
	for _, in := range p.action.Inputs {
		if k := digestKey(in.Digest); !seen[k] {
			seen[k] = true
			digests = append(digests, in.Digest)
		}
	}
	missing, err := d.exec.Missing(ctx, digests)
	if err != nil {
		return err
	}
	for _, dg := range missing {
		b, ok := p.blobs[digestKey(dg)]
		if !ok {
			return fmt.Errorf("server asked for unknown blob %s", digestKey(dg))
		}
		if err := uploadBlob(ctx, d.exec, dg, b); err != nil {
			return err
		}
	}
	return nil
}

// recordBlobs returns every input blob of the plan, for Options.Record.
func (p *dispatchPlan) recordBlobs() []Blob {
	out := make([]Blob, 0, len(p.blobs))
	for key, b := range p.blobs {
		dg, _ := executor.DecodeDigest(key)
		out = append(out, Blob{Digest: dg, Open: func() (io.ReadCloser, error) {
			if b.local == "" {
				return io.NopCloser(bytes.NewReader(b.data)), nil
			}
			return os.Open(b.local)
		}})
	}
	return out
}

func uploadBlob(ctx context.Context, e executor.Executor, dg executor.Digest, b blob) error {
	f, data, err := b.open()
	if err != nil {
		return err
	}
	if f == nil {
		return e.Upload(ctx, dg, b.size, bytes.NewReader(data))
	}
	defer f.Close()
	return e.Upload(ctx, dg, b.size, f)
}

// writeOutputs writes each downloaded output to its local path, replacing
// the file atomically. The executor client has already checked each digest.
func (p *dispatchPlan) writeOutputs(outputs map[string][]byte) error {
	for remotePath, local := range p.outputs {
		data, ok := outputs[remotePath]
		if !ok {
			return fmt.Errorf("executor returned no %s", remotePath)
		}
		tmp, err := os.CreateTemp(filepath.Dir(local), ".gobuildd-out-*")
		if err != nil {
			return err
		}
		_, werr := tmp.Write(data)
		cerr := tmp.Close()
		if werr == nil {
			werr = cerr
		}
		if werr == nil {
			werr = os.Rename(tmp.Name(), local)
		}
		if werr != nil {
			os.Remove(tmp.Name())
			return werr
		}
	}
	return nil
}

// versionFull runs `<compile> -V=full` locally; its output is the toolchain
// match key and what go hashed into the action ID.
func versionFull(compile string, env []string) (string, error) {
	cmd := exec.Command(compile, "-V=full")
	cmd.Env = env
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// allowedEnv returns the variables of env the compile output depends on, in
// executor.EnvAllowlist order.
func allowedEnv(env []string) []string {
	var out []string
	for _, k := range executor.EnvAllowlist {
		if v, ok := lookupEnv(env, k); ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

// lookupEnv returns the value of key in env as the tool sees it: the last
// setting wins, and names fold case on Windows.
func lookupEnv(env []string, key string) (string, bool) {
	for i := len(env) - 1; i >= 0; i-- {
		k, v, ok := strings.Cut(env[i], "=")
		if ok && (k == key || runtime.GOOS == "windows" && strings.EqualFold(k, key)) {
			return v, true
		}
	}
	return "", false
}

func fallbackReason(res executor.Result, version string) string {
	switch res.Status {
	case "":
		return fmt.Sprintf("exit_%d", res.ExitCode)
	case executor.StatusNoToolchain:
		return res.Status + ":" + executor.GoVersion(version)
	}
	return res.Status
}
