package client

import "github.com/yanang007/gobuildd/internal/rules"

// The original parser tests inspect the private neg field on parsed rules.
// Adapt their view here so they continue to exercise the shared matcher.
type skipRules = rules.Set

type skipRule struct {
	rule rules.Rule
	neg  bool
}

func parseSkipCommands(text string) ([]skipRule, error) {
	set, err := rules.Parse(text)
	if err != nil {
		return nil, err
	}
	var parsed []skipRule
	for _, rule := range set {
		parsed = append(parsed, skipRule{rule: rule, neg: rule.Negative})
	}
	return parsed, nil
}

func matchSkipCommand(parsed []skipRule, cmd string) bool {
	var set rules.Set
	for _, r := range parsed {
		set = append(set, r.rule)
	}
	return matchingSkipRule(set, cmd) != ""
}
