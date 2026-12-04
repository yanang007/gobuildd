//go:build windows

package sigforward

import (
	"os"
	"os/exec"
	"testing"
	"time"
)

// On Windows a console Ctrl+C reaches the tool by itself, and os.Process
// cannot send os.Interrupt: the hook tries, ignores the failure and leaves
// the tool running.
func TestForwardingInterruptFailsHarmlesslyOnWindows(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), helperEnv+"=sleep")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	errs := make(chan error, 1)
	h := newHook(func(p *os.Process, s os.Signal) error {
		err := p.Signal(s)
		errs <- err
		return err
	})
	h.AfterStart(cmd.Process)
	h.sigs <- os.Interrupt
	select {
	case err := <-errs:
		if err == nil {
			t.Errorf("sending os.Interrupt succeeded, want it unsupported on Windows")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("os.Interrupt was not forwarded")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Errorf("tool not running after the failed interrupt: %v", err)
	}
	werr := cmd.Wait()
	h.AfterWait(cmd.ProcessState, werr)
	h.stop()
}
