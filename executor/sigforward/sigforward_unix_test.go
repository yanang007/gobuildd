//go:build unix

package sigforward

import (
	"bufio"
	"context"
	"io"
	"syscall"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// A signal sent to this process while the tool runs reaches the tool and
// kills it, and this process survives to see Exec report 128+N.
func TestInterceptorForwardsSignalsToTheTool(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM} {
		t.Run(sig.String(), func(t *testing.T) {
			r, w := io.Pipe()
			inv := helperInvocation(t, "sleep", w)
			done := make(chan toolexec.Result, 1)
			go func() {
				res := toolexec.Chain(toolexec.Exec, Interceptor())(context.Background(), inv)
				w.Close()
				done <- res
			}()
			// The tool prints "ready" once it runs.
			if _, err := bufio.NewReader(r).ReadString('\n'); err != nil {
				t.Fatal(err)
			}
			go io.Copy(io.Discard, r)
			if err := syscall.Kill(syscall.Getpid(), sig); err != nil {
				t.Fatal(err)
			}
			select {
			case res := <-done:
				if res.Signal != sig || res.ExitCode != 128+int(sig) {
					t.Errorf("Result %+v, want signal %v and exit code %d", res, sig, 128+int(sig))
				}
			case <-time.After(30 * time.Second):
				t.Fatalf("%v did not stop the tool", sig)
			}
		})
	}
}
