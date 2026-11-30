// Package rules parses and matches comma-separated RE2 rule lists.
//
// The language is shared by GOBUILDD_SKIP_COMMANDS, GOBUILDD_DISPATCH_PACKAGES
// and the executor's resource rules (ADR 0009, ADR 0010):
//
//   - rules are separated by commas, and surrounding spaces are ignored;
//   - a "!" prefix marks a negative rule;
//   - the first matching rule wins;
//   - "none" and an empty value mean no rules.
//
// A rule's index is stable, so a caller can attach its own value to each rule
// and look it up from the index Match returns.
package rules

import (
	"fmt"
	"regexp"
	"strings"
)

// Rule is one entry of a rule list.
type Rule struct {
	Neg bool           // true for a "!"-prefixed rule
	Re  *regexp.Regexp // compiled pattern, without the "!" prefix
	Raw string         // original text, including the "!" prefix
}

// Rules is a parsed rule list. The zero value matches nothing, which is what
// "none" and an empty value parse to.
type Rules []Rule

// Parse parses a rule list. "none" and an empty or blank value return nil.
// A regex compile error names the failing rule as written, prefix included.
func Parse(v string) (Rules, error) {
	v = strings.TrimSpace(v)
	if v == "" || v == "none" {
		return nil, nil
	}
	var rs Rules
	for _, part := range strings.Split(v, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		neg := false
		pattern := part
		if strings.HasPrefix(part, "!") {
			neg = true
			pattern = part[1:]
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return nil, fmt.Errorf("invalid pattern %q: %w", part, err)
		}
		rs = append(rs, Rule{Neg: neg, Re: re, Raw: part})
	}
	return rs, nil
}

// Match returns the index of the first rule whose pattern matches s.
// ok is false when no rule matches.
func (rs Rules) Match(s string) (index int, ok bool) {
	for i, r := range rs {
		if r.Re.MatchString(s) {
			return i, true
		}
	}
	return 0, false
}
