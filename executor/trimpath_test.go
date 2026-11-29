package executor_test

import (
	"slices"
	"testing"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

func TestServerTrimpathLeavesOtherArgumentsAndReplacementsLiteral(t *testing.T) {
	args := []string{"-trimpath", "${INPUT_ROOT}/src=>example.org/${INPUT_ROOT};/other=>q", "-p", "${INPUT_ROOT}", "-o", "out/pkg.a", "-importcfg", "cfg/importcfg", "src/main.go"}
	inv, err := toolexec.ParseCompile("compile version go1.25.12", args)
	if err != nil {
		t.Fatal(err)
	}
	executor.ExpandInputRoot(&inv, "/stage")
	want := slices.Clone(args)
	want[1] = "/stage/src=>example.org/${INPUT_ROOT};/other=>q"
	if got := inv.Argv(); !slices.Equal(got, want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
}
