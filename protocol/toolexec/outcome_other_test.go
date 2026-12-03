//go:build !unix

package toolexec_test

import (
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// killedBySignal skips: there are no signals to kill a process with here.
func killedBySignal(t *testing.T) toolexec.Result {
	t.Skip("no signals on this platform")
	return toolexec.Result{}
}
