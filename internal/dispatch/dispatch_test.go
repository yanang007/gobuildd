package dispatch

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/yanang007/gobuildd/executor"
)

// fakeExec answers every Execute with res and has every blob.
type fakeExec struct{ res executor.Result }

func (f fakeExec) Execute(context.Context, executor.Action) (executor.Result, error) {
	return f.res, nil
}
func (fakeExec) Missing(context.Context, []executor.Digest) ([]executor.Digest, error) {
	return nil, nil
}
func (fakeExec) Upload(context.Context, executor.Digest, io.Reader) error { return nil }

func TestRunObeysServerFallback(t *testing.T) {
	args, _, _ := layout(t)
	for _, c := range []struct {
		res      executor.Result
		fallback bool
	}{
		{executor.Result{Status: executor.StatusExecFailed, Fallback: true}, true},
		{executor.Result{Status: executor.StatusRejectedResources, Fallback: true}, true},
		{executor.Result{Status: executor.StatusQueueTimeout, Fallback: true}, true},
		{executor.Result{Status: executor.StatusNoToolchain, Fallback: true}, true},
		{executor.Result{Status: executor.StatusCompileError, ExitCode: 2, Stderr: []byte("src/0/a.go:1: bad\n")}, false},
	} {
		p, err := planArgs(args)
		if err != nil {
			t.Fatal(err)
		}
		d := &Dispatcher{exec: fakeExec{c.res}}
		res, err := d.run(context.Background(), p)
		if err != nil {
			t.Fatal(err)
		}
		var stdout, stderr bytes.Buffer
		out := d.finish(p, res, &stdout, &stderr)
		if out.Handled == c.fallback {
			t.Errorf("%s: handled=%v, want fallback=%v", c.res.Status, out.Handled, c.fallback)
		}
		if c.fallback && (stdout.Len() > 0 || stderr.Len() > 0) {
			t.Errorf("%s: a fallback wrote to the tool's output", c.res.Status)
		}
		if !c.fallback && (out.ExitCode != 2 || !bytes.Contains(stderr.Bytes(), []byte("a.go:1: bad"))) {
			t.Errorf("compile_error: exit %d stderr %q", out.ExitCode, stderr.String())
		}
	}
}
