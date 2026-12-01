// Package dispatch sends the compile of selected packages from
// `gobuildd toolexec` to an executor (ADR 0010). It never writes gobuildd
// text to the tool's stdout or stderr: any failure falls back to a local
// compile, and only the compile's own output is replayed.
package dispatch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/executor/tool"
	"github.com/yanang007/gobuildd/internal/envconf"
	"github.com/yanang007/gobuildd/internal/envx"
	"github.com/yanang007/gobuildd/internal/execrecord"
	"github.com/yanang007/gobuildd/internal/rules"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// PackagesEnv selects the packages to dispatch. Empty means dispatch is off
// and toolexec keeps its zero-cost exec path.
const PackagesEnv = "GOBUILDD_DISPATCH_PACKAGES"

// DefaultTimeout bounds queueing and execution of one dispatched compile.
const DefaultTimeout = 10 * time.Minute

// Config is the client's dispatch environment.
type Config struct {
	Packages rules.Rules `env:"GOBUILDD_DISPATCH_PACKAGES"`
	URL      string      `env:"GOBUILDD_EXEC_URL"` // GOBUILDD_EXEC_URL, defaulting to GOBUILDD_URL
	Token    string      `env:"GOBUILDD_TOKEN"`
	NodeTag  string      `env:"GOBUILDD_NODE_TAG"`
	Timeout  time.Duration
	// RecordDir is GOBUILDD_EXEC_DEBUG_RECORD: when set, every action that
	// ran remotely is recorded there for replay.
	RecordDir string `env:"GOBUILDD_EXEC_DEBUG_RECORD"`
}

// ConfigFromEnv reads Config from env. It returns ok=false when
// GOBUILDD_DISPATCH_PACKAGES is empty.
func ConfigFromEnv(env []string) (cfg Config, ok bool, err error) {
	if strings.TrimSpace(envx.Get(env, PackagesEnv)) == "" {
		return Config{}, false, nil
	}
	values := envx.Map(env)
	if err := envconf.ParseFromMap(&cfg, values); err != nil {
		return Config{}, false, err
	}
	if len(cfg.Packages) == 0 {
		return Config{}, false, nil
	}
	if cfg.URL == "" {
		cfg.URL = values["GOBUILDD_URL"]
	}
	cfg.Timeout = DefaultTimeout
	if s := values["GOBUILDD_DISPATCH_TIMEOUT"]; s != "" {
		var d envconf.Duration
		if err := d.UnmarshalText([]byte(s)); err != nil {
			return Config{}, false, fmt.Errorf("GOBUILDD_DISPATCH_TIMEOUT: %w", err)
		}
		cfg.Timeout = time.Duration(d)
	}
	return cfg, true, nil
}

// Dispatcher dispatches matching compiles.
type Dispatcher struct {
	cfg  Config
	exec executor.Executor
}

// New returns a Dispatcher for cfg.
func New(cfg Config) *Dispatcher {
	hc := &http.Client{Transport: wire.NodeTagTransport(cfg.NodeTag, nil)}
	return &Dispatcher{cfg: cfg, exec: remote.New(cfg.URL, cfg.Token, hc)}
}

// Interceptor dispatches eligible invocations and runs the next step once
// for local compiles and fallbacks. Decisions feed the go command's stats
// spool. Diagnostics go only to warn, never to the tool's streams.
func (d *Dispatcher) Interceptor(warn io.Writer, spoolPath string) tool.Interceptor {
	if warn == nil {
		warn = io.Discard
	}
	return func(ctx context.Context, inv tool.Invocation, next tool.Next) tool.Result {
		out := d.Try(ctx, inv.Args, inv.Env, inv.Stdout, inv.Stderr)
		decision := out.Decision()
		if out.Err != nil {
			fmt.Fprintf(warn, "gobuildd toolexec: dispatch %s: %v\n", decision, out.Err)
		}
		if decision != "local" {
			if err := AppendRecord(spoolPath, decision); err != nil {
				fmt.Fprintf(warn, "gobuildd toolexec: dispatch spool: %v\n", err)
			}
		}
		if out.Handled {
			return tool.Result{ExitCode: out.ExitCode, Dispatch: decision}
		}
		res := next(ctx, inv)
		res.Dispatch = decision
		return res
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

// Decision is the gobuildd.dispatch span attribute value and the spool
// record: "remote", "local" or "fallback:<reason>".
func (o Outcome) Decision() string {
	switch {
	case o.Handled:
		return "remote"
	case o.Reason == "local":
		return "local"
	}
	return "fallback:" + o.Reason
}

// Try dispatches the tool invocation args when it is a selected compile.
// stdout and stderr receive only the compile's own output.
func (d *Dispatcher) Try(ctx context.Context, args, env []string, stdout, stderr io.Writer) Outcome {
	ev := toolexec.Parse(args, envx.Get(env, "TOOLEXEC_IMPORTPATH"))
	if ev.Tool != executor.ToolCompile || ev.VersionProbe {
		return Outcome{Reason: "local"}
	}
	pkg := toolexec.MatchImportPath(ev.ImportPath)
	if !d.selected(pkg) {
		return Outcome{Reason: "local"}
	}
	if d.cfg.URL == "" {
		return Outcome{Reason: "no_url"}
	}
	p, err := plan(ev.Args)
	if err != nil {
		return Outcome{Reason: planReason(err), Err: err}
	}
	version, err := versionFull(ctx, args[0], env)
	if err != nil {
		return Outcome{Reason: "version_probe", Err: err}
	}
	p.action.Toolchain = version
	p.action.Env = allowedEnv(env)
	p.action.Platform = map[string]string{
		executor.PropTool:    executor.ToolCompile,
		executor.PropVersion: version,
		executor.PropGOOS:    envx.Get(env, "GOOS"),
		executor.PropGOARCH:  envx.Get(env, "GOARCH"),
		executor.PropPackage: pkg,
	}
	p.action.Timeout = d.cfg.Timeout

	ctx, cancel := context.WithTimeout(ctx, d.cfg.Timeout)
	defer cancel()
	res, err := d.run(ctx, p)
	if err != nil {
		return Outcome{Reason: "network", Err: err}
	}
	var recErr error
	if d.cfg.RecordDir != "" && (res.Status == "" || res.Status == executor.StatusCompileError) {
		if err := execrecord.Write(d.cfg.RecordDir, p.action, p.recordBlobs(), res); err != nil {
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
	case errors.Is(err, toolexec.ErrNoTrimpath):
		return "no_trimpath"
	case errors.Is(err, errOutsideTrimpath):
		return "outside_trimpath"
	}
	return "not_dispatchable"
}

func (d *Dispatcher) selected(importPath string) bool {
	i, ok := d.cfg.Packages.Match(importPath)
	return ok && !d.cfg.Packages[i].Neg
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

// recordBlobs returns every input blob of the plan, for the recorder.
func (p *dispatchPlan) recordBlobs() []execrecord.Blob {
	out := make([]execrecord.Blob, 0, len(p.blobs))
	for key, b := range p.blobs {
		dg, _ := executor.DecodeDigest(key)
		out = append(out, execrecord.Blob{Digest: dg, Open: func() (io.ReadCloser, error) {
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
		return e.Upload(ctx, dg, bytes.NewReader(data))
	}
	defer f.Close()
	return e.Upload(ctx, dg, f)
}

// writeOutputs writes each downloaded output to its local path, replacing
// the file atomically. The remote client has already checked each digest.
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
func versionFull(ctx context.Context, compile string, env []string) (string, error) {
	cmd := exec.CommandContext(ctx, compile, "-V=full")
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
		if v, ok := envx.Lookup(env, k); ok {
			out = append(out, k+"="+v)
		}
	}
	return out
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
