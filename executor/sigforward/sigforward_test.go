package sigforward

import (
	"context"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// helperEnv makes the test binary act as the tool:
//
//	sleep  print "ready" and sleep until killed
//	exit3  exit with code 3
const helperEnv = "GOBUILDD_SIGFORWARD_TEST_HELPER"

func TestMain(m *testing.M) {
	switch os.Getenv(helperEnv) {
	case "sleep":
		fmt.Println("ready")
		time.Sleep(time.Minute)
		os.Exit(0)
	case "exit3":
		os.Exit(3)
	}
	os.Exit(m.Run())
}

// helperInvocation is an invocation of the test binary in mode, with its
// stdout written to stdout.
func helperInvocation(t *testing.T, mode string, stdout io.Writer) *toolexec.Invocation {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), helperEnv+"="+mode)
	return toolexec.NewInvocation(toolexec.Event{Path: exe}, env, "", nil, stdout, io.Discard)
}

type sent struct {
	p   *os.Process
	sig os.Signal
}

// recorder returns a send function that records what it is asked to send.
func recorder() (func(*os.Process, os.Signal) error, chan sent) {
	ch := make(chan sent, 4)
	return func(p *os.Process, s os.Signal) error {
		ch <- sent{p, s}
		return nil
	}, ch
}

func wantSent(t *testing.T, got chan sent, p *os.Process, sig os.Signal) {
	t.Helper()
	select {
	case s := <-got:
		if s.p != p || s.sig != sig {
			t.Errorf("sent %v to %p, want %v to %p", s.sig, s.p, sig, p)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%v was not forwarded", sig)
	}
}

func wantNothingSent(t *testing.T, got chan sent) {
	t.Helper()
	select {
	case s := <-got:
		t.Errorf("sent %v, want nothing", s.sig)
	case <-time.After(50 * time.Millisecond):
	}
}

func TestHookForwardsCaughtSignalsUntilTheProcessIsWaitedFor(t *testing.T) {
	send, got := recorder()
	h := newHook(send)
	p := &os.Process{Pid: 1}
	h.AfterStart(p)
	h.sigs <- os.Interrupt
	wantSent(t, got, p, os.Interrupt)
	h.AfterWait(nil, nil)
	h.sigs <- os.Interrupt
	wantNothingSent(t, got)
	h.stop()
}

func TestHookForwardsASignalCaughtBeforeStartOnceItStarts(t *testing.T) {
	send, got := recorder()
	h := newHook(send)
	h.sigs <- os.Interrupt
	p := &os.Process{Pid: 1}
	h.AfterStart(p)
	wantSent(t, got, p, os.Interrupt)
	h.AfterWait(nil, nil)
	h.stop()
}

func TestHookDropsSignalsWhenTheToolNeverStarts(t *testing.T) {
	send, got := recorder()
	h := newHook(send)
	h.sigs <- os.Interrupt
	h.stop() // as after a BeforeStart or Start failure: no other hook call
	wantNothingSent(t, got)
}

func TestInterceptorPassesTheToolResultThrough(t *testing.T) {
	send, got := recorder()
	inv := helperInvocation(t, "exit3", io.Discard)
	res := toolexec.Chain(toolexec.Exec, interceptor(nil, send))(context.Background(), inv)
	if res.ExitCode != 3 || res.Err != nil || res.Signal != nil {
		t.Errorf("Result %+v, want exit code 3 and nothing else", res)
	}
	wantNothingSent(t, got)
}

func TestInterceptorStopsWhenTheToolCannotStart(t *testing.T) {
	send, _ := recorder()
	inv := toolexec.NewInvocation(toolexec.Event{Path: "gobuildd-sigforward-no-such-tool"}, os.Environ(), "", nil, io.Discard, io.Discard)
	done := make(chan toolexec.Result, 1)
	go func() { done <- toolexec.Chain(toolexec.Exec, interceptor(nil, send))(context.Background(), inv) }()
	select {
	case res := <-done:
		if res.ExitCode != 127 || res.Err == nil {
			t.Errorf("Result %+v, want exit code 127 with an error", res)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("interceptor did not return after a start failure")
	}
}
