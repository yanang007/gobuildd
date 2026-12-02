package rules_test

import (
	"encoding"
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/rules"
)

const defaultSkip = `!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`

func plain(t *testing.T, v string) rules.Rules[struct{}] {
	t.Helper()
	var rs rules.Rules[struct{}]
	if err := rs.UnmarshalText([]byte(v)); err != nil {
		t.Fatal(err)
	}
	return rs
}

// weight is a valued rule type for tests: a whole number.
type weight int

func (w *weight) UnmarshalText(text []byte) error {
	n, err := strconv.Atoi(strings.TrimSpace(string(text)))
	if err != nil {
		return fmt.Errorf("weight %q: want a whole number", text)
	}
	*w = weight(n)
	return nil
}

var _ encoding.TextUnmarshaler = (*rules.Rules[struct{}])(nil)
var _ encoding.TextUnmarshaler = (*rules.Rules[weight])(nil)

func TestUnmarshalText_NegativeAndPositive(t *testing.T) {
	rs := plain(t, defaultSkip)
	if len(rs) != 2 || !rs[0].Neg || rs[1].Neg {
		t.Fatalf("rules = %+v, want negative then positive", rs)
	}
	if rs[0].Raw != `!^go list .*-(export|compiled)(=true)?( |$)` {
		t.Errorf("rules[0].Raw = %q", rs[0].Raw)
	}
}

func TestUnmarshalText_NoneAndEmpty(t *testing.T) {
	for _, v := range []string{"none", "", "   ", "none ", " , "} {
		rs := plain(t, "previous")
		if err := rs.UnmarshalText([]byte(v)); err != nil {
			t.Fatalf("UnmarshalText(%q): %v", v, err)
		}
		if len(rs) != 0 {
			t.Errorf("UnmarshalText(%q) = %d rules, want 0", v, len(rs))
		}
	}
}

func TestUnmarshalText_InvalidPatternNamesRuleAndKeepsRules(t *testing.T) {
	rs := plain(t, "!^keep$")
	err := rs.UnmarshalText([]byte("^new$,![bad"))
	if err == nil || !strings.Contains(err.Error(), "![bad") {
		t.Fatalf("err = %v, want one naming ![bad", err)
	}
	if len(rs) != 1 || rs[0].Raw != "!^keep$" {
		t.Errorf("rules after failed unmarshal = %+v, want the original", rs)
	}
}

func TestSelect_SkipCommandDefault(t *testing.T) {
	rs := plain(t, defaultSkip)
	for _, tc := range []struct {
		cmd  string
		skip bool
	}{
		{"go list ./...", true},
		{"go list -e -json=Name -export=true -deps=true -- ./...", false},
		{"go list -compiled=true -export=false", false},
		{"go list -e -compiled=false -export=false", true},
		{"go build ./...", false},
		{"", false},
	} {
		r, ok := rs.Select(tc.cmd)
		if ok != tc.skip {
			t.Errorf("Select(%q) = %t, want %t", tc.cmd, ok, tc.skip)
		}
		if ok && r.Raw != `^go list( |$)` {
			t.Errorf("Select(%q) rule = %q", tc.cmd, r.Raw)
		}
	}
}

func TestSelect_FirstMatchWins(t *testing.T) {
	if _, ok := plain(t, `!^go list,^go list`).Select("go list ./..."); ok {
		t.Error("leading negative rule should win")
	}
	if r, ok := plain(t, `^go list( |$),!^go list`).Select("go list ./..."); !ok || r.Raw != `^go list( |$)` {
		t.Errorf("leading positive rule should win, got %q %t", r.Raw, ok)
	}
	var zero rules.Rules[struct{}]
	if _, ok := zero.Select("go list"); ok {
		t.Error("zero rules should select nothing")
	}
}

func TestUnmarshalText_ValuedRules(t *testing.T) {
	var rs rules.Rules[weight]
	if err := rs.UnmarshalText([]byte(` !^example\.com/local$=>99 ; ^example\.com/big$=>8;^example\.com/=>2;`)); err != nil {
		t.Fatal(err)
	}
	for pkg, want := range map[string]int{
		"example.com/local": -1,
		"example.com/big":   8,
		"example.com/small": 2,
		"other.org/x":       -1,
	} {
		r, ok := rs.Select(pkg)
		got := -1
		if ok {
			got = int(r.Value)
		}
		if got != want {
			t.Errorf("Select(%q) = %d, want %d", pkg, got, want)
		}
	}
	if rs[1].Raw != `^example\.com/big$` {
		t.Errorf("Raw = %q, want the pattern without the value", rs[1].Raw)
	}
}

func TestUnmarshalText_ValuedRulesSplitAtLastArrow(t *testing.T) {
	var rs rules.Rules[weight]
	if err := rs.UnmarshalText([]byte(`^a=>b$=>3`)); err != nil {
		t.Fatal(err)
	}
	if r, ok := rs.Select("a=>b"); !ok || r.Value != 3 {
		t.Errorf("Select = %+v %t, want value 3", r, ok)
	}
}

func TestUnmarshalText_ValuedRulesRejectBadEntries(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{`^a$`, `^a$`},
		{`^a$=>x`, `^a$=>x`},
		{`^a,b$=>1`, `\x2c`},
		{`=>1`, `=>1`},
		{`![bad=>1`, `![bad`},
	} {
		var rs rules.Rules[weight]
		err := rs.UnmarshalText([]byte(tc.in))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("UnmarshalText(%q) err = %v, want one containing %q", tc.in, err, tc.want)
		}
	}
}
