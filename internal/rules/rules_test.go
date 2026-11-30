package rules_test

import (
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/rules"
)

func TestParse_NegativeAndPositive(t *testing.T) {
	rs, err := rules.Parse(`!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`)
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

func TestParse_NoneAndEmpty(t *testing.T) {
	for _, v := range []string{"none", "", "   ", "none "} {
		rs, err := rules.Parse(v)
		if err != nil {
			t.Fatalf("Parse(%q): %v", v, err)
		}
		if len(rs) != 0 {
			t.Errorf("Parse(%q) = %d rules, want 0", v, len(rs))
		}
	}
}

func TestParse_InvalidPattern(t *testing.T) {
	_, err := rules.Parse(`[invalid`)
	if err == nil {
		t.Fatal("expected error for invalid regex")
	}
	if !strings.Contains(err.Error(), `[invalid`) {
		t.Errorf("error should name the failing rule, got: %v", err)
	}
}

func TestMatch_FirstMatchWins(t *testing.T) {
	// The negative rule is listed first, so it wins over the later positive one.
	rs, err := rules.Parse(`!^go list,^go list`)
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
	rs, _ := rules.Parse(`!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`)
	i, ok := rs.Match("go list ./...")
	if !ok || i != 1 {
		t.Errorf("plain go list: index %d ok %v, want 1 true", i, ok)
	}
	if _, ok := rs.Match("go build ./..."); ok {
		t.Error("go build should not match")
	}
}

func TestMatch_EmptyInput(t *testing.T) {
	rs, _ := rules.Parse(`^go list`)
	if _, ok := rs.Match(""); ok {
		t.Error("empty input should not match ^go list")
	}
	var zero rules.Rules
	if _, ok := zero.Match("go list"); ok {
		t.Error("zero rules should match nothing")
	}
}
