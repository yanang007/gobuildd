package client

import (
	"fmt"
	"regexp"
	"strings"
)

// skipRule is one entry from GOBUILDD_SKIP_COMMANDS.
type skipRule struct {
	neg bool // true = negative (un-skip)
	re  *regexp.Regexp
	raw string // original text, for span attribute
}

// parseSkipCommands parses a GOBUILDD_SKIP_COMMANDS value into rules.
// "none" and empty string return nil (no rules = never skip).
// A regex compile error names the failing rule. The variable name is added by
// the environment parser, so this error does not repeat it.
func parseSkipCommands(v string) ([]skipRule, error) {
	v = strings.TrimSpace(v)
	if v == "" || v == "none" {
		return nil, nil
	}
	var rules []skipRule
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
		rules = append(rules, skipRule{neg: neg, re: re, raw: part})
	}
	return rules, nil
}

// skipRules is a parsed GOBUILDD_SKIP_COMMANDS value. The zero value skips
// nothing, which is what "none" and an empty value parse to.
type skipRules []skipRule

// UnmarshalText parses text as skip rules, so a bad regex fails configuration
// at startup and names the variable.
func (r *skipRules) UnmarshalText(text []byte) error {
	rules, err := parseSkipCommands(string(text))
	if err != nil {
		return err
	}
	*r = rules
	return nil
}

// matchSkipCommand reports whether cmd matches a skip rule.
// First match wins: a negative rule means "do not skip", a positive rule
// means "skip". No match means do not skip.
func matchSkipCommand(rules []skipRule, cmd string) bool {
	for _, r := range rules {
		if r.re.MatchString(cmd) {
			return !r.neg
		}
	}
	return false
}

// matchedRule returns the raw text of the first matching rule, or "" when
// none match.
func matchedRule(rules []skipRule, cmd string) string {
	for _, r := range rules {
		if r.re.MatchString(cmd) {
			return r.raw
		}
	}
	return ""
}
