package client

import (
	"strings"
	"testing"
)

func TestParseSkipCommands_Default(t *testing.T) {
	rules, err := parseSkipCommands(`!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`)
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 2 {
		t.Fatalf("len = %d, want 2", len(rules))
	}
	if !rules[0].neg {
		t.Error("rules[0] should be negative")
	}
	if rules[1].neg {
		t.Error("rules[1] should be positive")
	}
}

func TestParseSkipCommands_None(t *testing.T) {
	rules, err := parseSkipCommands("none")
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 0 {
		t.Errorf("none should give empty rules, got %d", len(rules))
	}
}

func TestParseSkipCommands_Empty(t *testing.T) {
	rules, err := parseSkipCommands("")
	if err != nil {
		t.Fatal(err)
	}
	if len(rules) != 0 {
		t.Errorf("empty should give empty rules, got %d", len(rules))
	}
}

func TestParseSkipCommands_InvalidRegex(t *testing.T) {
	_, err := parseSkipCommands(`[invalid`)
	if err == nil {
		t.Fatal("expected error for invalid regex")
	}
	if !strings.Contains(err.Error(), `[invalid`) {
		t.Errorf("error should name the failing rule, got: %v", err)
	}
}

func TestMatchSkipCommand_PlainGoList(t *testing.T) {
	rules, _ := parseSkipCommands(`!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`)
	if !matchSkipCommand(rules, "go list ./...") {
		t.Error("plain go list should match")
	}
}

func TestMatchSkipCommand_ExportTrue(t *testing.T) {
	rules, _ := parseSkipCommands(`!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`)
	if matchSkipCommand(rules, "go list -e -json=Name -export=true -deps=true -- ./...") {
		t.Error("go list -export=true should NOT match (negative rule wins first)")
	}
}

func TestMatchSkipCommand_CompiledTrue(t *testing.T) {
	rules, _ := parseSkipCommands(`!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`)
	if matchSkipCommand(rules, "go list -compiled=true -export=false") {
		t.Error("go list -compiled=true should NOT match")
	}
}

func TestMatchSkipCommand_ExportFalse(t *testing.T) {
	rules, _ := parseSkipCommands(`!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`)
	if !matchSkipCommand(rules, "go list -e -compiled=false -export=false") {
		t.Error("go list -export=false should match (negative rule doesn't fire)")
	}
}

func TestMatchSkipCommand_GoBuild(t *testing.T) {
	rules, _ := parseSkipCommands(`!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`)
	if matchSkipCommand(rules, "go build ./...") {
		t.Error("go build should NOT match")
	}
}

func TestMatchSkipCommand_None(t *testing.T) {
	rules, _ := parseSkipCommands("none")
	if matchSkipCommand(rules, "go list ./...") {
		t.Error("none rules should never match")
	}
}

func TestMatchSkipCommand_FirstMatchWins(t *testing.T) {
	// Positive rule first, then negative — positive wins for "go list".
	rules, _ := parseSkipCommands(`^go list( |$),!^go list`)
	if !matchSkipCommand(rules, "go list ./...") {
		t.Error("first positive rule should win")
	}
}
