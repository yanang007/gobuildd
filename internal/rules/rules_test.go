package rules_test

import (
	"testing"

	"github.com/yanang007/gobuildd/internal/rules"
)

func TestDisabledRules(t *testing.T) {
	for _, text := range []string{"", " ,  , ", " none "} {
		set, err := rules.Parse(text)
		if err != nil || len(set) != 0 || set.FirstMatch("none") != -1 {
			t.Errorf("Parse(%q) = %v, %v; want no rules", text, set, err)
		}
	}
}

func TestInvalidPatternKeepsPreviousRules(t *testing.T) {
	var set rules.Set
	if err := set.UnmarshalText([]byte("old")); err != nil {
		t.Fatal(err)
	}
	err := set.UnmarshalText([]byte("new, ![bad "))
	want := "invalid pattern \"![bad\": error parsing regexp: missing closing ]: `[bad`"
	if err == nil || err.Error() != want {
		t.Fatalf("UnmarshalText error = %v, want %q", err, want)
	}
	if len(set) != 1 || set.FirstMatch("old") != 0 {
		t.Fatalf("failed parse replaced previous rules: %v", set)
	}
}

func TestFirstMatch(t *testing.T) {
	set, err := rules.Parse(" ^stdlib$, , !^example/private , ^example/ ")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path     string
		index    int
		negative bool
		raw      string
	}{
		{"stdlib", 0, false, "^stdlib$"},
		{"example/private/pkg", 1, true, "!^example/private"},
		{"example/public", 2, false, "^example/"},
		{"unmatched", -1, false, ""},
	} {
		i := set.FirstMatch(tc.path)
		if i != tc.index {
			t.Errorf("FirstMatch(%q) = %d, want %d", tc.path, i, tc.index)
			continue
		}
		if i >= 0 && (set[i].Negative != tc.negative || set[i].Raw != tc.raw) {
			t.Errorf("matching rule for %q = %q (negative %t), want %q (negative %t)", tc.path, set[i].Raw, set[i].Negative, tc.raw, tc.negative)
		}
	}
}
