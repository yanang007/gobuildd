package client

import (
	"context"
	"errors"
	"testing"

	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/envx"
	backend "github.com/yanang007/gobuildd/internal/legacycache"
	"github.com/yanang007/gobuildd/internal/legacycache/disk"
	"github.com/yanang007/gobuildd/internal/procx"
)

// stubBackend is a minimal backend.Backend for tests that only check
// whether the chain was replaced.
type stubBackend struct{}

func (stubBackend) Get(_ context.Context, ids [][]byte) ([]backend.GetResult, error) {
	r := make([]backend.GetResult, len(ids))
	for i := range r {
		r[i].Err = backend.ErrMiss
	}
	return r, nil
}
func (stubBackend) Put(_ context.Context, items []backend.PutItem) ([]error, error) {
	return make([]error, len(items)), nil
}

var errFake = errors.New("fake parent error")

func testChain(t *testing.T) *chain.Chain {
	t.Helper()
	local, err := disk.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return chain.New(local, stubBackend{})
}

func mustRules(t *testing.T, v string) envx.Rules[struct{}] {
	t.Helper()
	var rs envx.Rules[struct{}]
	if err := rs.UnmarshalText([]byte(v)); err != nil {
		t.Fatal(err)
	}
	return rs
}

// withParent replaces parentProcess for the duration of the test.
func withParent(t *testing.T, p procx.Process) {
	t.Helper()
	orig := parentProcess
	parentProcess = func() (procx.Process, error) { return p, nil }
	t.Cleanup(func() { parentProcess = orig })
}

func TestApplySkipCommand_MatchingParentBypassesRemote(t *testing.T) {
	withParent(t, procx.Process{Exe: "/usr/local/go/bin/go", Args: []string{"go", "list", "./..."}})

	s := &session{opts: Options{
		Chain:        testChain(t),
		SkipCommands: mustRules(t, `^go list( |$)`),
	}}
	s.applySkipCommand()

	if s.opts.Chain.Len() != 1 {
		t.Errorf("chain len = %d, want 1 (local only)", s.opts.Chain.Len())
	}
}

func TestApplySkipCommand_NonMatchingParentKeepsRemote(t *testing.T) {
	withParent(t, procx.Process{Exe: "/usr/local/go/bin/go", Args: []string{"go", "build", "./..."}})

	s := &session{opts: Options{
		Chain:        testChain(t),
		SkipCommands: mustRules(t, `^go list( |$)`),
	}}
	s.applySkipCommand()

	if s.opts.Chain.Len() != 2 {
		t.Errorf("chain len = %d, want 2 (local + remote)", s.opts.Chain.Len())
	}
}

func TestApplySkipCommand_NegativeRuleWins(t *testing.T) {
	withParent(t, procx.Process{Exe: "/usr/local/go/bin/go", Args: []string{"go", "list", "-export=true", "./..."}})

	s := &session{opts: Options{
		Chain:        testChain(t),
		SkipCommands: mustRules(t, `!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`),
	}}
	s.applySkipCommand()

	if s.opts.Chain.Len() != 2 {
		t.Errorf("chain len = %d, want 2 (negative rule should keep remote)", s.opts.Chain.Len())
	}
}

func TestApplySkipCommand_NoneDisables(t *testing.T) {
	withParent(t, procx.Process{Exe: "/usr/local/go/bin/go", Args: []string{"go", "list", "./..."}})

	s := &session{opts: Options{
		Chain:        testChain(t),
		SkipCommands: mustRules(t, "none"),
	}}
	s.applySkipCommand()

	if s.opts.Chain.Len() != 2 {
		t.Errorf("chain len = %d, want 2 (none should keep remote)", s.opts.Chain.Len())
	}
}

func TestApplySkipCommand_ParentErrorIsSilent(t *testing.T) {
	orig := parentProcess
	parentProcess = func() (procx.Process, error) { return procx.Process{}, errFake }
	t.Cleanup(func() { parentProcess = orig })

	s := &session{opts: Options{
		Chain:        testChain(t),
		SkipCommands: mustRules(t, `^go list( |$)`),
	}, tr: &tracer{}}
	s.applySkipCommand()

	if s.opts.Chain.Len() != 2 {
		t.Errorf("chain len = %d, want 2 (error should keep remote)", s.opts.Chain.Len())
	}
	if len(s.tr.session.Events) != 1 || s.tr.session.Events[0].Name != "parentproc failed" {
		t.Fatalf("events = %+v, want one parentproc failed event", s.tr.session.Events)
	}
	if got := s.tr.session.Events[0].Attrs[0].Value.String(); got != errFake.Error() {
		t.Errorf("exception.message = %q, want %q", got, errFake.Error())
	}
}

func TestApplySkipCommand_MatchSetsSpanAttribute(t *testing.T) {
	withParent(t, procx.Process{Exe: "/usr/local/go/bin/go", Args: []string{"go", "list", "./..."}})

	s := &session{opts: Options{
		Chain:        testChain(t),
		SkipCommands: mustRules(t, `^go list( |$)`),
	}, tr: &tracer{}}
	s.applySkipCommand()

	if len(s.tr.session.Attrs) != 1 || s.tr.session.Attrs[0].Key != "gobuildd.skip_command" {
		t.Fatalf("attrs = %+v, want gobuildd.skip_command", s.tr.session.Attrs)
	}
	if got := s.tr.session.Attrs[0].Value.String(); got != `^go list( |$)` {
		t.Errorf("gobuildd.skip_command = %q", got)
	}
}
