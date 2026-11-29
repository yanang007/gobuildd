// Package rules matches ordered, comma-separated regular expressions.
package rules

import (
	"fmt"
	"regexp"
	"strings"
)

// Rule is a compiled pattern and its trimmed source text, including any ! prefix.
type Rule struct {
	Raw      string
	Negative bool
	re       *regexp.Regexp
}

// Set holds the non-empty rules in their original order.
type Set []Rule

// Parse compiles each non-empty part of text. A leading ! makes a rule negative.
// An empty string or the single value "none" disables the rules.
func Parse(text string) (Set, error) {
	if strings.TrimSpace(text) == "none" {
		return nil, nil
	}
	var set Set
	for part := range strings.SplitSeq(text, ",") {
		raw := strings.TrimSpace(part)
		if raw == "" {
			continue
		}
		pattern, neg := strings.CutPrefix(raw, "!")
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("invalid pattern %q: %w", raw, err)
		}
		set = append(set, Rule{Raw: raw, Negative: neg, re: re})
	}
	return set, nil
}

// UnmarshalText replaces the set only after every pattern compiles.
func (s *Set) UnmarshalText(text []byte) error {
	set, err := Parse(string(text))
	if err != nil {
		return err
	}
	*s = set
	return nil
}

// FirstMatch returns the index in the set of the first matching rule, or -1.
// Both positive and negative matches have an index.
func (s Set) FirstMatch(text string) int {
	for i, rule := range s {
		if rule.re.MatchString(text) {
			return i
		}
	}
	return -1
}
