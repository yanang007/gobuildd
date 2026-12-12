package executor_test

import (
	"testing"

	"github.com/yanang007/gobuildd/executor"
)

// TestInputRootPlaceholderIsTheWireSpelling pins the literal clients and
// servers of different releases agree on (ADR 0010).
func TestInputRootPlaceholderIsTheWireSpelling(t *testing.T) {
	if executor.InputRootPlaceholder != "${INPUT_ROOT}" {
		t.Fatalf("InputRootPlaceholder = %q, want ${INPUT_ROOT}", executor.InputRootPlaceholder)
	}
}

func TestCheckCompileInRootAcceptsAPlannedCommand(t *testing.T) {
	cmd := []string{
		"-o", "out/_pkg_.a", "-trimpath", executor.InputRootPlaceholder + "/src/0=>example.com/p;/client/src=>example.com/p",
		"-p", "example.com/p", "-lang=go1.25", "-complete", "-buildid", "a/a", "-goversion", "go1.25.12",
		"-c=4", "-nolocalimports", "-importcfg", "importcfg", "-embedcfg", "embedcfg",
		"-pgoprofile=files/0/default.pgo", "-asmhdr", "out/go_asm.h", "-dwarf=false", "-pack",
		"src/0/a.go", "src/0/b.go",
	}
	if err := executor.CheckCompileInRoot(cmd); err != nil {
		t.Fatalf("a planned command was refused: %v", err)
	}
}

func TestCheckCompileInRootRefusesPathsOutsideTheRoot(t *testing.T) {
	base := []string{"-p", "p", "-trimpath", executor.InputRootPlaceholder + "/src/0=>p", "-importcfg", "importcfg"}
	for name, extra := range map[string][]string{
		"absolute output":       {"-o", "/home/srv/.cache/go-build/ab/abc-d", "src/0/a.go"},
		"windows output":        {"-o", `C:\Users\srv\AppData\Local\go-build\x`, "src/0/a.go"},
		"escaping output":       {"-o", "../other-action/_pkg_.a", "src/0/a.go"},
		"absolute source":       {"-o", "out/a.a", "/etc/passwd"},
		"absolute input flag":   {"-o", "out/a.a", "-embedcfg=/srv/secret.json", "src/0/a.go"},
		"path flag":             {"-o", "out/a.a", "-cpuprofile", "out/cpu.prof", "src/0/a.go"},
		"second object":         {"-o", "out/a.a", "-linkobj", "out/a.o", "src/0/a.go"},
		"import dir":            {"-o", "out/a.a", "-I", "/srv", "src/0/a.go"},
		"placeholder in source": {"-o", "out/a.a", executor.InputRootPlaceholder + "/../x.go"},
		"placeholder in flag":   {"-o", "out/a.a", "-p", executor.InputRootPlaceholder, "src/0/a.go"},
		"unknown flag":          {"-o", "out/a.a", "-newflag", "src/0/a.go"},
	} {
		if err := executor.CheckCompileInRoot(append(append([]string{}, base...), extra...)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestCheckCompileInRootRefusesResponseFileArguments pins that no argv token
// starting with "@" reaches compile: compile expands every such token, a
// flag's separate value included, before it parses flags, so a staged input
// could otherwise smuggle in arguments that were never checked.
func TestCheckCompileInRootRefusesResponseFileArguments(t *testing.T) {
	base := []string{"-p", "p", "-importcfg", "importcfg", "-o", "out/a.a"}
	for name, extra := range map[string][]string{
		"source":         {"@files/0/args"},
		"value flag":     {"-lang", "@files/0/args", "src/0/a.go"},
		"input flag":     {"-embedcfg", "@files/0/args", "src/0/a.go"},
		"output flag":    {"-asmhdr", "@out/args", "src/0/a.go"},
		"trimpath value": {"-trimpath", "@files/0/args", "src/0/a.go"},
		"only argument":  {"@importcfg"},
	} {
		if err := executor.CheckCompileInRoot(append(append([]string{}, base...), extra...)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}

	// A single -flag=@x token starts with "-", so compile does not expand it;
	// it only opens a file of that literal name inside the root.
	ok := append(append([]string{}, base...), "-pgoprofile=files/0/@default.pgo", "src/0/a.go")
	if err := executor.CheckCompileInRoot(ok); err != nil {
		t.Errorf("an @ inside a joined flag value was refused: %v", err)
	}
}
