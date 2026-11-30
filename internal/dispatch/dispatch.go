// Package dispatch sends the compile of selected packages from
// `gobuildd toolexec` to an executor (ADR 0010). It never writes gobuildd
// text to the tool's stdout or stderr: any failure falls back to a local
// compile, and only the compile's own output is replayed.
package dispatch

import (
	"bytes"
	"context"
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
	"github.com/yanang007/gobuildd/internal/envconf"
	"github.com/yanang007/gobuildd/internal/envx"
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
	Packages rules.Rules
	URL      string // GOBUILDD_EXEC_URL, defaulting to GOBUILDD_URL
	Token    string
	NodeTag  string
	Timeout  time.Duration
}

// ConfigFromEnv reads Config from env. It returns ok=false when
// GOBUILDD_DISPATCH_PACKAGES is empty.
func ConfigFromEnv(env []string) (cfg Config, ok bool, err error) {
	v := envx.Get(env, PackagesEnv)
	if strings.TrimSpace(v) == "" {
		return Config{}, false, nil
	}
	cfg.Packages, err = rules.Parse(v)
	if err != nil {
		return Config{}, false, fmt.Errorf("%s: %w", PackagesEnv, err)
	}
	if len(cfg.Packages) == 0 {
		return Config{}, false, nil
	}
	cfg.URL = envx.Get(env, "GOBUILDD_EXEC_URL")
	if cfg.URL == "" {
		cfg.URL = envx.Get(env, "GOBUILDD_URL")
	}
	cfg.Token = envx.Get(env, "GOBUILDD_TOKEN")
	cfg.NodeTag = envx.Get(env, "GOBUILDD_NODE_TAG")
	cfg.Timeout = DefaultTimeout
	if s := envx.Get(env, "GOBUILDD_DISPATCH_TIMEOUT"); s != "" {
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

// Outcome is what a dispatch attempt did.
type Outcome struct {
	// Handled reports that the compile ran remotely (successfully or with a
	// compile error) and ExitCode is final. When false the caller compiles
	// locally.
	Handled  bool
	ExitCode int
	// Reason is empty for a remote compile, "local" when the package is not
	// selected, and otherwise the fallback reason.
	Reason string
}

// Try dispatches the tool invocation args when it is a selected compile.
// stdout and stderr receive only the compile's own output.
func (d *Dispatcher) Try(args, env []string, stdout, stderr io.Writer) Outcome {
	ev := toolexec.Parse(args, envx.Get(env, "TOOLEXEC_IMPORTPATH"))
	if ev.Tool != executor.ToolCompile || ev.VersionProbe {
		return Outcome{Reason: "local"}
	}
	if !d.selected(toolexec.MatchImportPath(ev.ImportPath)) {
		return Outcome{Reason: "local"}
	}
	if d.cfg.URL == "" {
		return Outcome{Reason: "no_executor_url"}
	}
	p, err := plan(ev.Args)
	if err != nil {
		return Outcome{Reason: "not_dispatchable: " + err.Error()}
	}
	version, err := versionFull(args[0], env)
	if err != nil {
		return Outcome{Reason: "version: " + err.Error()}
	}
	p.action.Toolchain = version
	p.action.Env = allowedEnv(env)
	p.action.Platform = map[string]string{
		executor.PropTool:    executor.ToolCompile,
		executor.PropVersion: version,
		executor.PropGOOS:    envx.Get(env, "GOOS"),
		executor.PropGOARCH:  envx.Get(env, "GOARCH"),
		executor.PropPackage: toolexec.MatchImportPath(ev.ImportPath),
	}
	p.action.Timeout = d.cfg.Timeout

	ctx, cancel := context.WithTimeout(context.Background(), d.cfg.Timeout)
	defer cancel()
	res, err := d.run(ctx, p)
	if err != nil {
		return Outcome{Reason: "error: " + err.Error()}
	}
	return d.finish(p, res, stdout, stderr)
}

// finish obeys the server's result: it writes the outputs and replays the
// compile's own output when the compile ran remotely, and asks for a local
// compile when the server allows fallback.
func (d *Dispatcher) finish(p *dispatchPlan, res executor.Result, stdout, stderr io.Writer) Outcome {
	switch {
	case res.Status == "" && res.ExitCode == 0:
		if err := p.writeOutputs(res.Outputs); err != nil {
			return Outcome{Reason: "write_output: " + err.Error()}
		}
	case res.Status == executor.StatusCompileError && !res.Fallback:
	default:
		return Outcome{Reason: fallbackReason(res)}
	}
	stdout.Write(p.mapOutput(res.Stdout))
	stderr.Write(p.mapOutput(res.Stderr))
	return Outcome{Handled: true, ExitCode: res.ExitCode}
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
		if v, ok := envx.Lookup(env, k); ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func fallbackReason(res executor.Result) string {
	if res.Status == "" {
		return fmt.Sprintf("exit_%d", res.ExitCode)
	}
	return res.Status
}
