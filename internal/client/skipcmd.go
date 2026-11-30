package client

import (
	"regexp"

	"github.com/yanang007/gobuildd/internal/rules"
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
	return fromRules(rules.Parse(v))
}

// skipRules is a parsed GOBUILDD_SKIP_COMMANDS value. The zero value skips
// nothing, which is what "none" and an empty value parse to.
type skipRules []skipRule

// UnmarshalText parses text as skip rules, so a bad regex fails configuration
// at startup and names the variable.
func (r *skipRules) UnmarshalText(text []byte) error {
	parsed, err := parseSkipCommands(string(text))
	if err != nil {
		return err
	}
	*r = parsed
	return nil
}

// matchSkipCommand reports whether cmd matches a skip rule.
// First match wins: a negative rule means "do not skip", a positive rule
// means "skip". No match means do not skip.
func matchSkipCommand(rs []skipRule, cmd string) bool {
	i := matchIndex(rs, cmd)
	return i >= 0 && !rs[i].neg
}

// matchedRule returns the raw text of the first matching rule, or "" when
// none match.
func matchedRule(rs []skipRule, cmd string) string {
	i := matchIndex(rs, cmd)
	if i < 0 {
		return ""
	}
	return rs[i].raw
}

// matchIndex returns the index of the first matching rule, or -1. Matching
// goes through the shared rule component, so every rule language behaves the
// same way.
func matchIndex(rs []skipRule, cmd string) int {
	shared := make(rules.Rules, len(rs))
	for i, r := range rs {
		shared[i] = rules.Rule{Neg: r.neg, Re: r.re, Raw: r.raw}
	}
	i, ok := shared.Match(cmd)
	if !ok {
		return -1
	}
	return i
}

func fromRules(parsed rules.Rules, err error) ([]skipRule, error) {
	if err != nil {
		return nil, err
	}
	out := make([]skipRule, len(parsed))
	for i, r := range parsed {
		out[i] = skipRule{neg: r.Neg, re: r.Re, raw: r.Raw}
	}
	return out, nil
}
