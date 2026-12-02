// Package rules parses and matches RE2 rule lists.
//
// The language is shared by GOBUILDD_SKIP_COMMANDS, GOBUILDD_DISPATCH_PACKAGES
// and the executor's demand rules (ADR 0009, ADR 0010):
//
//   - a "!" prefix marks a negative rule;
//   - the first matching rule wins;
//   - "none" and an empty value mean no rules;
//   - surrounding spaces are ignored.
//
// A Rules[T] is its own encoding.TextUnmarshaler, so the env parser decodes a
// variable straight into it. When *T is not a text unmarshaler (use
// struct{}), rules carry no value and are separated by commas. When *T is a
// text unmarshaler, each rule is pattern=>value, rules are separated by
// semicolons, an entry is split at its last "=>", and the value is decoded by
// T's own UnmarshalText. A valued pattern cannot hold "," or ";": write \x2c
// or \x3b.
package rules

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

// Rules is a decoded rule list. The zero value matches nothing, which is
// what "none" and an empty value decode to.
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

// Select returns the first rule matching s when it is positive. ok is false
// when no rule matches or the first match is a negative rule.
func (rs Rules[T]) Select(s string) (Rule[T], bool) {
	if i, ok := rs.Match(s); ok && !rs[i].Neg {
		return rs[i], true
	}
	return Rule[T]{}, false
}
