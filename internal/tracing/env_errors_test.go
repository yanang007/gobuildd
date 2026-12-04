package tracing_test

import (
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/tracing"
)

func TestParseErrorsNameTheVariableAndValue(t *testing.T) {
	_, err := tracing.ConfigFromEnviron([]string{"GOBUILDD_TRACE_ATTRS=novalue"}, nil)
	if err == nil {
		t.Fatal("no error")
	}
	if got := err.Error(); !strings.Contains(got, `GOBUILDD_TRACE_ATTRS "novalue"`) || !strings.Contains(got, "want key=value") {
		t.Errorf("err = %q, want it to name GOBUILDD_TRACE_ATTRS, its value and the problem", got)
	}
}
