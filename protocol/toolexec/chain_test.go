package toolexec_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// recorder returns an interceptor that appends name+" before" and
// name+" after" to *log around next.
func recorder(log *[]string, name string) toolexec.Interceptor {
	return func(ctx context.Context, inv *toolexec.Invocation, next toolexec.Handler) toolexec.Result {
		*log = append(*log, name+" before")
		res := next(ctx, inv)
		*log = append(*log, name+" after")
		return res
	}
}

func TestChainRunsFirstInterceptorOutermost(t *testing.T) {
	var log []string
	terminal := func(ctx context.Context, inv *toolexec.Invocation) toolexec.Result {
		log = append(log, "terminal")
		return toolexec.Result{ExitCode: 3}
	}
	h := toolexec.Chain(terminal, recorder(&log, "a"), recorder(&log, "b"))
	res := h(context.Background(), &toolexec.Invocation{})
	if res.ExitCode != 3 {
		t.Errorf("ExitCode = %d, want 3", res.ExitCode)
	}
	want := []string{"a before", "b before", "terminal", "b after", "a after"}
	if !reflect.DeepEqual(log, want) {
		t.Errorf("calls = %q, want %q", log, want)
	}
}
