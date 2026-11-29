package dispatch

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/envconf"
	"github.com/yanang007/gobuildd/internal/envx"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/gocache/fsx"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// Try returns a tool exit code on success or a compile error. A non-nil Go
// error permits local fallback and leaves the tool's output streams untouched.
func Try(ctx context.Context, ev toolexec.Event, env []string, stdout, stderr io.Writer) (int, error) {
	get := func(k string) string { return envx.Get(env, k) }
	base := get("GOBUILDD_EXEC_URL")
	if base == "" {
		base = get("GOBUILDD_URL")
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return 0, fmt.Errorf("invalid executor URL")
	}
	tag := get("GOBUILDD_NODE_TAG")
	if tag != "" {
		if err := wire.ValidNodeTag(tag); err != nil {
			return 0, err
		}
	}
	timeout := envconf.Duration(10 * time.Minute)
	if v := get("GOBUILDD_DISPATCH_TIMEOUT"); v != "" {
		if err := timeout.UnmarshalText([]byte(v)); err != nil {
			return 0, err
		}
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(timeout))
	defer cancel()
	p, err := prepare(ctx, ev, env)
	if err != nil {
		return 0, err
	}
	client := remote.New(base, &http.Client{Transport: wire.NodeTagTransport(tag, wire.BearerTransport(get("GOBUILDD_TOKEN"), nil))})
	missing, err := client.FindMissing(ctx, slices.Collect(maps.Keys(p.blobs)))
	if err != nil {
		return 0, err
	}
	if err := p.upload(ctx, client, missing); err != nil {
		return 0, err
	}
	result, err := client.Execute(ctx, p.action)
	if err == nil && result.Status == executor.MissingInputs && result.Fallback {
		if len(result.Missing) == 0 {
			return 0, fmt.Errorf("missing_inputs without digests")
		}
		if err := p.upload(ctx, client, result.Missing); err != nil {
			return 0, err
		}
		result, err = client.Execute(ctx, p.action)
	}
	if err != nil {
		return 0, err
	}
	if result.Fallback {
		return 0, fmt.Errorf("executor %s: %s", result.Status, result.Message)
	}
	if len(result.Stdout) > executor.MaxDiagnosticBytes || len(result.Stderr) > executor.MaxDiagnosticBytes {
		return 0, fmt.Errorf("oversize diagnostics")
	}
	switch result.Status {
	case executor.OK:
		if result.ExitCode != 0 || len(result.Outputs) != len(p.outputs) {
			return 0, fmt.Errorf("invalid successful result")
		}
		if err := p.download(ctx, client, result.Outputs); err != nil {
			return 0, err
		}
	case executor.CompileError:
		if result.ExitCode <= 0 || result.ExitCode > 255 {
			return 0, fmt.Errorf("invalid compiler exit code")
		}
	default:
		return 0, fmt.Errorf("unrecognized executor result %q", result.Status)
	}
	names := strings.NewReplacer(p.diagnostics...)
	names.WriteString(stdout, string(result.Stdout))
	names.WriteString(stderr, string(result.Stderr))
	return result.ExitCode, nil
}

func (p *prepared) upload(ctx context.Context, c *remote.Client, digests []executor.Digest) error {
	for _, d := range digests {
		b, ok := p.blobs[d]
		if !ok {
			return fmt.Errorf("executor requested undeclared blob")
		}
		r, err := b.open()
		if err != nil {
			return err
		}
		err = c.Upload(ctx, d, r)
		r.Close()
		if err != nil {
			return err
		}
	}
	return nil
}

func (p *prepared) download(ctx context.Context, c *remote.Client, outputs map[string]executor.Digest) error {
	// Verify all files before publishing any of them to the Go work directory.
	staged := make(map[string]string)
	for _, name := range p.action.Outputs {
		d := outputs[name]
		if !d.Valid() {
			return fmt.Errorf("missing or invalid output digest for %s", name)
		}
		dst := p.outputs[name]
		f, err := os.CreateTemp(filepath.Dir(dst), ".gobuildd-")
		if err != nil {
			return err
		}
		defer os.Remove(f.Name())
		err = c.Download(ctx, d, f)
		closeErr := f.Close()
		if err != nil {
			return err
		}
		if closeErr != nil {
			return closeErr
		}
		staged[name] = f.Name()
	}
	for _, name := range p.action.Outputs {
		if err := fsx.Rename(staged[name], p.outputs[name]); err != nil {
			return err
		}
	}
	return nil
}
