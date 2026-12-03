package toolexec_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// hookLog is a ProcessHook that records which of its methods were called,
// with "(nil)" appended when a method got a nil argument.
type hookLog struct {
	calls     []string
	beforeErr error // returned by BeforeStart
}

func (h *hookLog) record(name string, isNil bool) {
	if isNil {
		name += "(nil)"
	}
	h.calls = append(h.calls, name)
}

func (h *hookLog) BeforeStart(cmd *exec.Cmd) error {
	h.record("BeforeStart", cmd == nil)
	return h.beforeErr
}

func (h *hookLog) AfterStart(p *os.Process) { h.record("AfterStart", p == nil) }

func (h *hookLog) AfterWait(ps *os.ProcessState, err error) { h.record("AfterWait", ps == nil) }

func TestExecAbortsWhenBeforeStartFails(t *testing.T) {
	inv, stdout, _ := helperInvocation(t, "exit3")
	boom := errors.New("boom")
	failing, later := &hookLog{beforeErr: boom}, &hookLog{}
	inv.AddProcessHook(failing)
	inv.AddProcessHook(later)
	res := toolexec.Exec(context.Background(), inv)
	if res.ExitCode != 1 || !errors.Is(res.Err, boom) {
		t.Errorf("Exec = %+v, want exit code 1 and an error wrapping %v", res, boom)
	}
	if stdout.Len() != 0 {
		t.Errorf("tool ran: stdout = %q", stdout.String())
	}
	if want := []string{"BeforeStart"}; !reflect.DeepEqual(failing.calls, want) {
		t.Errorf("failing hook calls = %q, want %q", failing.calls, want)
	}
	if len(later.calls) != 0 {
		t.Errorf("later hook calls = %q, want none", later.calls)
	}
}

func TestExecSkipsAfterStartWhenStartFails(t *testing.T) {
	inv := toolInvocation(filepath.Join(t.TempDir(), "no-such-tool"))
	h := &hookLog{}
	inv.AddProcessHook(h)
	res := toolexec.Exec(context.Background(), inv)
	if res.ExitCode != 127 || res.Err == nil {
		t.Errorf("Exec = %+v, want exit code 127 with an error", res)
	}
	if want := []string{"BeforeStart"}; !reflect.DeepEqual(h.calls, want) {
		t.Errorf("hook calls = %q, want %q", h.calls, want)
	}
}

func TestExecCallsProcessHooksInOrder(t *testing.T) {
	inv, _, _ := helperInvocation(t, "exit3")
	h := &hookLog{}
	inv.AddProcessHook(h)
	res := toolexec.Exec(context.Background(), inv)
	if res.ExitCode != 3 || res.Err != nil {
		t.Errorf("Exec = %+v, want exit code 3, no error", res)
	}
	want := []string{"BeforeStart", "AfterStart", "AfterWait"}
	if !reflect.DeepEqual(h.calls, want) {
		t.Errorf("hook calls = %q, want %q", h.calls, want)
	}
}
