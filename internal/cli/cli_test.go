package cli_test

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/cli"
)

// recorder is a command Run that records its arguments and returns code.
type recorder struct {
	args   []string
	called bool
	code   int
}

func (r *recorder) run(args []string) int {
	r.called, r.args = true, args
	return r.code
}

// def is a default Run that records the call and returns code.
func (r *recorder) def() int {
	r.called = true
	return r.code
}

// app returns an app named tool with the given commands, writing to the
// returned buffers.
func app(def func() int, cmds ...cli.Command) (*cli.App, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	return &cli.App{
		Name:     "tool",
		Version:  "1.2.3",
		Summary:  "tool does things.",
		Commands: cmds,
		Default:  def,
		Stdout:   &stdout,
		Stderr:   &stderr,
	}, &stdout, &stderr
}

func TestCommandGetsItsArgumentsUnchanged(t *testing.T) {
	for _, args := range [][]string{
		{},
		{"compile", "-V=full"},
		{"compile", "--", "-h"},
		{"compile", "-h", "--help", "-o", "x.a", "--", "a.go"},
		{"-h"},
		{"--"},
		{"help"},
		{"version"},
	} {
		r := &recorder{code: 7}
		a, _, _ := app(nil, cli.Command{Name: "toolexec", Run: r.run})
		code := a.Run(append([]string{"toolexec"}, args...))
		if code != 7 || !r.called {
			t.Fatalf("toolexec %q: exit %d, called %v; want 7, true", args, code, r.called)
		}
		if !reflect.DeepEqual(r.args, args) {
			t.Errorf("toolexec %q: command got %q", args, r.args)
		}
	}
}

func TestHelpPrintsUsageToStdout(t *testing.T) {
	for _, args := range [][]string{{"help"}, {"-h"}, {"--help"}, {"-help"}} {
		a, stdout, stderr := app(nil,
			cli.Command{Name: "prog", Summary: "run the client", Run: (&recorder{}).run},
			cli.Command{Name: "toolexec", Args: "<tool> [args...]", Summary: "wrap a tool", Run: (&recorder{}).run},
		)
		if code := a.Run(args); code != 0 {
			t.Errorf("%q: exit %d, want 0", args, code)
		}
		out := stdout.String()
		for _, want := range []string{"tool does things.", "usage: tool <command>", "prog", "run the client", "toolexec <tool> [args...]", "wrap a tool", "help", "version"} {
			if !strings.Contains(out, want) {
				t.Errorf("%q: help does not contain %q:\n%s", args, want, out)
			}
		}
		if stderr.Len() != 0 {
			t.Errorf("%q: wrote to stderr: %q", args, stderr)
		}
	}
}

func TestVersionPrintsNameAndVersion(t *testing.T) {
	a, stdout, _ := app(nil)
	if code := a.Run([]string{"version"}); code != 0 {
		t.Fatalf("exit %d, want 0", code)
	}
	if got := stdout.String(); got != "tool 1.2.3\n" {
		t.Errorf("version printed %q, want %q", got, "tool 1.2.3\n")
	}
}

func TestDefaultRunsWithoutACommand(t *testing.T) {
	r := &recorder{code: 3}
	a, _, _ := app(r.def)
	if code := a.Run(nil); code != 3 || !r.called {
		t.Fatalf("exit %d, called %v; want 3, true", code, r.called)
	}
	r = &recorder{}
	a, _, stderr := app(r.def)
	if code := a.Run([]string{"serve"}); code != 2 || r.called {
		t.Errorf("unknown command with a default: exit %d, ran default %v; want 2, false", code, r.called)
	}
	if !strings.Contains(stderr.String(), "usage: tool") {
		t.Errorf("no usage on stderr:\n%s", stderr)
	}
}

func TestFailPrintsErrorWithName(t *testing.T) {
	a, _, stderr := app(nil)
	if code := a.Fail(nil); code != 0 {
		t.Errorf("Fail(nil) = %d, want 0", code)
	}
	if code := a.Fail(errors.New("boom")); code != 1 {
		t.Errorf("Fail(err) = %d, want 1", code)
	}
	if got := stderr.String(); got != "tool: boom\n" {
		t.Errorf("stderr %q, want %q", got, "tool: boom\n")
	}
}

func TestUnknownCommandIsNamedWithHint(t *testing.T) {
	r := &recorder{}
	a, _, stderr := app(nil, cli.Command{Name: "prog", Run: r.run})
	a.Hint = func(name string) string {
		if name == "/x/compile" {
			return "a hint"
		}
		return ""
	}
	if code := a.Run([]string{"/x/compile", "-V=full"}); code != 2 || r.called {
		t.Fatalf("exit %d, ran prog %v; want 2, false", code, r.called)
	}
	out := stderr.String()
	for _, want := range []string{"tool: unknown command \"/x/compile\"\n", "tool: a hint\n", "usage: tool <command>"} {
		if !strings.Contains(out, want) {
			t.Errorf("stderr does not contain %q:\n%s", want, out)
		}
	}

	stderr.Reset()
	a.Run([]string{"bogus"})
	if out := stderr.String(); !strings.Contains(out, "tool: unknown command \"bogus\"\n") || strings.Contains(out, "a hint") {
		t.Errorf("bogus: want the unknown command line and no hint:\n%s", out)
	}
}

func TestUnknownOrMissingCommandPrintsUsageAndExits2(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}, {"-x"}} {
		r := &recorder{}
		a, stdout, stderr := app(nil, cli.Command{Name: "prog", Summary: "run the client", Run: r.run})
		if code := a.Run(args); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
		if r.called {
			t.Errorf("%q: ran prog", args)
		}
		if stdout.Len() != 0 {
			t.Errorf("%q: wrote to stdout: %q", args, stdout)
		}
		if !strings.Contains(stderr.String(), "usage: tool <command>") || !strings.Contains(stderr.String(), "prog") {
			t.Errorf("%q: stderr has no usage listing prog:\n%s", args, stderr)
		}
	}
}
