package executor

import (
	"fmt"
	"go/version"
	"maps"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// LineFilename follows the Go 1.27 parser's interpretation of a //line
// filename. Both ends must use their own OS and their own source argument.
func LineFilename(source, filename string) string {
	filename = filepath.Clean(filename)
	if !filepath.IsAbs(filename) {
		if dir := filepath.Dir(source); dir != "." {
			filename = filepath.Join(dir, filename)
		}
	}
	return filename
}

// ResolveLineDirectives adds exact rewrites for the filenames the local
// compiler derives from the staged sources. Go folds ASCII case and slashes
// when matching trimpath prefixes, so conflicting rewrites require fallback.
func (a Action) ResolveLineDirectives(inv *toolexec.CompileInvocation) error {
	if len(a.LineDirectives) == 0 {
		return nil
	}
	resolved := map[string]string{}
	resolve := version.Compare(GoVersion(a.Platform[Version]), "go1.27") >= 0
	for source, directives := range a.LineDirectives {
		if _, ok := a.Inputs[source]; !ok {
			return fmt.Errorf("undeclared line directive source %q", source)
		}
		for raw, logical := range directives {
			filename := raw
			if resolve {
				filename = LineFilename(source, raw)
			}
			prefix := []byte(filename)
			for i, c := range prefix {
				switch {
				case c == '\\':
					prefix[i] = '/'
				case 'A' <= c && c <= 'Z':
					prefix[i] = c + 'a' - 'A'
				}
			}
			key := string(prefix)
			if strings.Contains(key, ";") || strings.Contains(logical, "=>") || strings.ContainsAny(logical, ";\\") {
				return fmt.Errorf("unrepresentable line directive %q", raw)
			}
			if prev, ok := resolved[key]; ok && prev != logical {
				return fmt.Errorf("ambiguous line directive %q on this executor", raw)
			}
			resolved[key] = logical
		}
	}
	keys := slices.Sorted(maps.Keys(resolved))
	slices.Reverse(keys) // more specific paths before a matching prefix
	rules := make([]toolexec.TrimpathRule, 0, len(keys)+len(inv.Trimpath))
	for _, key := range keys {
		rules = append(rules, toolexec.TrimpathRule{Prefix: key, Replacement: resolved[key]})
	}
	inv.Trimpath = append(rules, inv.Trimpath...)
	return nil
}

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
