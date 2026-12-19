package envx

import (
	"encoding"
	"fmt"
	"regexp"
	"strings"
)

// Rule is one entry of a rule list.
type Rule[T any] struct {
	Neg   bool           // true for a "!"-prefixed rule
	Re    *regexp.Regexp // compiled pattern, without the "!" prefix
	Raw   string         // the pattern as written, "!" included, without the value
	Value T              // the rule's value; zero for an unvalued rule (Select never returns a negative rule)
}

// Rules is an ordered list of regular expressions. The first matching rule
// wins. A leading "!" excludes a match. Surrounding spaces are ignored.
// The zero value, an empty string and "none" all select nothing.
//
// Use Rules[struct{}] for comma-separated patterns without values.
// If *T implements [encoding.TextUnmarshaler], use semicolon-separated
// pattern=>value pairs. Each pair splits at the last "=>" and T decodes the
// value. Write \x2c and \x3b for literal commas and semicolons in the pattern.
type Rules[T any] []Rule[T]

// UnmarshalText replaces the rule list with text. An empty value or "none"
// clears it. An invalid entry is an error naming it, and leaves the list
// unchanged.
func (r *Rules[T]) UnmarshalText(text []byte) error {
	v := strings.TrimSpace(string(text))
	if v == "" || v == "none" {
		*r = nil
		return nil
	}
	var zero T
	_, valued := any(&zero).(encoding.TextUnmarshaler)
	sep := ","
	if valued {
		sep = ";"
	}
	var rs Rules[T]
	for entry := range strings.SplitSeq(v, sep) {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		rule, err := parseRule[T](entry, valued)
		if err != nil {
			return err
		}
		rs = append(rs, rule)
	}
	*r = rs
	return nil
}

// parseRule parses one entry, pattern=>value when valued.
func parseRule[T any](entry string, valued bool) (Rule[T], error) {
	var rule Rule[T]
	pattern := entry
	if valued {
		j := strings.LastIndex(entry, "=>")
		if j < 0 {
			return rule, fmt.Errorf("rule %q: want pattern=>value", entry)
		}
		pattern = strings.TrimSpace(entry[:j])
		if pattern == "" {
			return rule, fmt.Errorf("rule %q: empty pattern", entry)
		}
		if strings.Contains(pattern, ",") {
			return rule, fmt.Errorf("rule %q: write a comma in the pattern as \\x2c", entry)
		}
		u := any(&rule.Value).(encoding.TextUnmarshaler)
		if err := u.UnmarshalText([]byte(strings.TrimSpace(entry[j+len("=>"):]))); err != nil {
			return rule, fmt.Errorf("rule %q: %w", entry, err)
		}
	}
	body, neg := strings.CutPrefix(pattern, "!")
	re, err := regexp.Compile(body)
	if err != nil {
		return rule, fmt.Errorf("invalid pattern %q: %w", pattern, err)
	}
	rule.Neg, rule.Re, rule.Raw = neg, re, pattern
	return rule, nil
}

// Match returns the index of the first rule whose pattern matches s.
// ok is false when no rule matches.
func (rs Rules[T]) Match(s string) (index int, ok bool) {
	for i, r := range rs {
		if r.Re.MatchString(s) {
			return i, true
		}
	}
	return 0, false
}

// SelectIndex returns the index of the first matching rule if it is
// positive. A negative first match excludes s from all later rules.
func (rs Rules[T]) SelectIndex(s string) (int, bool) {
	i, ok := rs.Match(s)
	return i, ok && !rs[i].Neg
}

// Select returns the rule selected by SelectIndex.
func (rs Rules[T]) Select(s string) (Rule[T], bool) {
	if i, ok := rs.SelectIndex(s); ok {
		return rs[i], true
	}
	return Rule[T]{}, false
}
