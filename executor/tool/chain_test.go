package tool_test

import (
	"bytes"
	"context"
	"fmt"
	"testing"

	"github.com/yanang007/gobuildd/executor/tool"
)

func TestChainPassesContextAndInvocationAndReturnsFinalResult(t *testing.T) {
	type key struct{}
	outer := func(ctx context.Context, inv tool.Invocation, next tool.Next) tool.Result {
		ctx = context.WithValue(ctx, key{}, "outer")
		res := next(ctx, inv)
		fmt.Fprint(inv.Stdout, " ", res.ExitCode)
		return res
	}
	inner := func(ctx context.Context, inv tool.Invocation, next tool.Next) tool.Result {
		fmt.Fprint(inv.Stdout, ctx.Value(key{}), " ")
		return next(ctx, inv)
	}
	terminal := func(ctx context.Context, inv tool.Invocation) tool.Result {
		fmt.Fprint(inv.Stdout, inv.Args[0])
		return tool.Result{ExitCode: 17}
	}
	var out bytes.Buffer
	run := tool.Chain(terminal, outer, inner)
	res := run(t.Context(), tool.Invocation{Args: []string{"compile"}, Stdout: &out})
	if res.ExitCode != 17 || out.String() != "outer compile 17" {
		t.Fatalf("exit %d, output %q", res.ExitCode, out.String())
	}
}
