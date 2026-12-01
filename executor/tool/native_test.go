package tool_test

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/yanang007/gobuildd/executor/tool"
)

func TestCanceledInvocationDoesNotStartANativeTool(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stderr bytes.Buffer
	res := tool.Native(ctx, tool.Invocation{Args: []string{"go", "version"}, Stderr: &stderr})
	if !errors.Is(res.Err, context.Canceled) || res.ExitCode != 1 || stderr.Len() == 0 {
		t.Fatalf("result %+v, stderr %q", res, stderr.String())
	}
}

func TestMissingToolReturnsUsageError(t *testing.T) {
	var stderr bytes.Buffer
	res := tool.Native(t.Context(), tool.Invocation{Stderr: &stderr})
	if res.ExitCode != 2 || stderr.String() != "gobuildd toolexec: missing tool\n" {
		t.Fatalf("exit %d, stderr %q", res.ExitCode, stderr.String())
	}
}
