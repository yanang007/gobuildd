package dispatch

import (
	"bytes"
	"context"
	"io"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// fakeExec answers every Execute with res and has every blob.
type fakeExec struct{ res executor.Result }

func (f fakeExec) Execute(context.Context, executor.Action) (executor.Result, error) {
	return f.res, nil
}
func (fakeExec) Missing(context.Context, []executor.Digest) ([]executor.Digest, error) {
	return nil, nil
}
func (fakeExec) Upload(context.Context, executor.Digest, int64, io.Reader) error { return nil }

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

// recExec is a fakeExec that records each action it is asked to execute.
type recExec struct {
	fakeExec
	actions []executor.Action
}

func (r *recExec) Execute(_ context.Context, a executor.Action) (executor.Result, error) {
	r.actions = append(r.actions, a)
	return r.res, nil
}

// The action sent for a test variant names its package both ways: PropPackage
// as toolexec.MatchImportPath returns it, for the resource rules, and
// PropImportPath as TOOLEXEC_IMPORTPATH, with the " [p.test]" suffix, for
// the remote tool span's name.
func TestActionOfATestVariantCarriesBothImportPaths(t *testing.T) {
	args, _, _ := layout(t)
	const pkg = "example.com/p"
	variant := pkg + " [" + pkg + ".test]"
	rec := &recExec{fakeExec: fakeExec{executor.Result{Status: executor.StatusExecFailed, Fallback: true}}}
	got := intercept(New(Options{Executor: rec, Select: all}), args, variant)
	if !got.next {
		t.Error("an exec_failed fallback did not compile locally")
	}
	if len(rec.actions) != 1 {
		t.Fatalf("executed %d actions; want 1", len(rec.actions))
	}
	p := rec.actions[0].Platform
	if p[executor.PropImportPath] != variant {
		t.Errorf("%s = %q; want %q", executor.PropImportPath, p[executor.PropImportPath], variant)
	}
	if want := toolexec.MatchImportPath(variant); want != pkg || p[executor.PropPackage] != want {
		t.Errorf("%s = %q; want the MatchImportPath form %q (%q)", executor.PropPackage, p[executor.PropPackage], want, pkg)
	}
}
