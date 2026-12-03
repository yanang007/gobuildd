package toolexec_test

import (
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

func TestClassify(t *testing.T) {
	stopped := errors.New("tool stopped: context canceled")
	notFound := &exec.Error{Name: "compile", Err: exec.ErrNotFound}
	sig := "signal: " + os.Kill.String()
	fixed := func(res toolexec.Result) func(*testing.T) toolexec.Result {
		return func(*testing.T) toolexec.Result { return res }
	}
	cases := []struct {
		name   string
		res    func(*testing.T) toolexec.Result
		exited bool
		code   int
		msg    string // Err's text, "" for no Err
		wraps  error  // an error Err must still wrap
	}{
		{"signal only", fixed(toolexec.Result{ExitCode: 137, Signal: os.Kill}), false, 0, sig, nil},
		{"signal and a distinct error", fixed(toolexec.Result{ExitCode: 137, Signal: os.Kill, Err: stopped}), false, 0, sig + "\n" + stopped.Error(), stopped},
		{"signal and its own ExitError", killedBySignal, false, 0, sig, nil},
		{"start error", fixed(toolexec.Result{ExitCode: 127, Err: notFound}), false, 0, notFound.Error(), exec.ErrNotFound},
		{"exit 0", fixed(toolexec.Result{}), true, 0, "", nil},
		{"exit N", fixed(toolexec.Result{ExitCode: 3}), true, 3, "exit status 3", nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			o := toolexec.Classify(c.res(t))
			if o.Exited != c.exited || o.ExitCode != c.code {
				t.Errorf("exited %v code %d, want %v %d", o.Exited, o.ExitCode, c.exited, c.code)
			}
			switch {
			case c.msg == "" && o.Err != nil:
				t.Errorf("Err %q, want nil", o.Err)
			case c.msg != "" && (o.Err == nil || o.Err.Error() != c.msg):
				t.Errorf("Err %v, want %q", o.Err, c.msg)
			}
			if c.wraps != nil && !errors.Is(o.Err, c.wraps) {
				t.Errorf("Err %v does not wrap %v", o.Err, c.wraps)
			}
		})
	}
}

func TestExitStatus(t *testing.T) {
	if got := toolexec.ExitStatus(2).Error(); got != "exit status 2" {
		t.Errorf("ExitStatus(2) = %q", got)
	}
}
