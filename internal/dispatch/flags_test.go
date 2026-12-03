package dispatch

import (
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// planArgs plans the compile go runs with args, parsed as the wrapper does.
func planArgs(args []string) (*dispatchPlan, error) {
	ev := toolexec.Parse(append([]string{"compile"}, args...), "example.com/p")
	return plan(&ev)
}

func TestPlanDispatchesValueFlagsFromTheProtocolTable(t *testing.T) {
	args, _, _ := layout(t)
	// -memprofilerate names no file; the copy of the flag table dispatch
	// used to keep missed it.
	args = append([]string{"-memprofilerate=1"}, args...)
	p, err := planArgs(args)
	if err != nil {
		t.Fatalf("plan: %v; a flag without a path must dispatch", err)
	}
	if p.action.Command[0] != "-memprofilerate=1" {
		t.Errorf("command = %q, want -memprofilerate=1 passed through", p.action.Command)
	}
}

func TestPlanFallsBackWithoutTrimpath(t *testing.T) {
	_, err := planArgs([]string{"-o", "x.a", "-p", "p", "a.go"})
	if got := planReason(err); got != "no_trimpath" {
		t.Errorf("reason = %q (%v), want no_trimpath", got, err)
	}
}

func TestPlanFallsBackOnUnknownFlagFromTheCachedParse(t *testing.T) {
	args, _, _ := layout(t)
	_, err := planArgs(append([]string{"-newflag"}, args...))
	if got := planReason(err); got != "unknown_flag:-newflag" {
		t.Errorf("reason = %q (%v), want unknown_flag:-newflag", got, err)
	}
}
