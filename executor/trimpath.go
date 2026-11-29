package executor

import (
	"strings"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// ExpandInputRoot resolves generated trimpath prefixes against the absolute
// action directory. Replacements and all other arguments are compiler data.
func ExpandInputRoot(c *toolexec.CompileInvocation, root string) {
	const placeholder = "${INPUT_ROOT}"
	var parts []string
	for i := range c.Trimpath {
		rule := &c.Trimpath[i]
		if rule.Prefix == placeholder || strings.HasPrefix(rule.Prefix, placeholder+"/") {
			rule.Prefix = root + strings.TrimPrefix(rule.Prefix, placeholder)
		}
		parts = append(parts, rule.Prefix+"=>"+rule.Replacement)
	}
	for i := range c.Args {
		if c.Args[i].Flag == "-trimpath" {
			c.Args[i].Value = strings.Join(parts, ";")
		}
	}
}
