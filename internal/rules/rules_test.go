package rules_test

import (
	"encoding"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/rules"
)

func TestUnmarshalText_NegativeAndPositive(t *testing.T) {
	var rs rules.Rules
	err := rs.UnmarshalText([]byte(`!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`))
	if err != nil {
		t.Fatal(err)
	}
	if len(rs) != 2 {
		t.Fatalf("len = %d, want 2", len(rs))
	}
	if !rs[0].Neg {
		t.Error("rules[0] should be negative")
	}
	if rs[1].Neg {
		t.Error("rules[1] should be positive")
	}
	if rs[0].Raw != `!^go list .*-(export|compiled)(=true)?( |$)` {
		t.Errorf("rules[0].Raw = %q", rs[0].Raw)
	}
}

func TestUnmarshalText_NoneAndEmpty(t *testing.T) {
	for _, v := range []string{"none", "", "   ", "none "} {
		var rs rules.Rules
		if err := rs.UnmarshalText([]byte("previous")); err != nil {
			t.Fatal(err)
		}
		err := rs.UnmarshalText([]byte(v))
		if err != nil {
			t.Fatalf("UnmarshalText(%q): %v", v, err)
		}
		if len(rs) != 0 {
			t.Errorf("UnmarshalText(%q) = %d rules, want 0", v, len(rs))
		}
	}
}

func TestMatch_FirstMatchWins(t *testing.T) {
	// The negative rule is listed first, so it wins over the later positive one.
	var rs rules.Rules
	err := rs.UnmarshalText([]byte(`!^go list,^go list`))
	if err != nil {
		t.Fatal(err)
	}
	i, ok := rs.Match("go list ./...")
	if !ok {
		t.Fatal("expected a match")
	}
	if i != 0 {
		t.Errorf("match index = %d, want 0 (first rule wins)", i)
	}
	if !rs[i].Neg {
		t.Error("the winning rule should be the negative one")
	}
}

func TestMatch_IndexOfPositiveRule(t *testing.T) {
	var rs rules.Rules
	if err := rs.UnmarshalText([]byte(`!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`)); err != nil {
		t.Fatal(err)
	}
	i, ok := rs.Match("go list ./...")
	if !ok || i != 1 {
		t.Errorf("plain go list: index %d ok %v, want 1 true", i, ok)
	}
	if _, ok := rs.Match("go build ./..."); ok {
		t.Error("go build should not match")
	}
}

func TestMatch_EmptyInput(t *testing.T) {
	var rs rules.Rules
	if err := rs.UnmarshalText([]byte(`^go list`)); err != nil {
		t.Fatal(err)
	}
	if _, ok := rs.Match(""); ok {
		t.Error("empty input should not match ^go list")
	}
	var zero rules.Rules
	if _, ok := zero.Match("go list"); ok {
		t.Error("zero rules should match nothing")
	}
}

func TestUnmarshalText_InvalidPatternPreservesRules(t *testing.T) {
	var rs rules.Rules
	var decoder encoding.TextUnmarshaler = &rs
	if err := decoder.UnmarshalText([]byte("!^keep$")); err != nil {
		t.Fatal(err)
	}
	err := decoder.UnmarshalText([]byte("^new$,![bad"))
	if err == nil || !strings.Contains(err.Error(), "![bad") {
		t.Fatalf("error = %v, want the offending rule", err)
	}
	i, ok := rs.Match("keep")
	if !ok || rs[i].Raw != "!^keep$" || !rs[i].Neg || len(rs) != 1 {
		t.Errorf("rules after failed unmarshal = %v, want original negative rule", rs)
	}
}
