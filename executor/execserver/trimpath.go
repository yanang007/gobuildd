package execserver

import (
	"bytes"
	"fmt"
	"go/scanner"
	"go/token"
	"iter"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"

	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// compileEvent parses an action's compile command, which comes without the
// tool path, into an Event for stageCommand.
func compileEvent(command []string) toolexec.Event {
	return toolexec.Parse(append([]string{executor.ToolCompile}, command...), "")
}

// stageCommand fills the input root into the -trimpath of the compile ev,
// adding rules for foreign line directives. A command without -trimpath
// passes through unchanged.
func stageCommand(ev toolexec.Event, root string) ([]string, error) {
	command := ev.Args
	c, err := ev.Compile()
	if err != nil {
		return nil, err
	}
	if c == nil || len(c.Trimpath) == 0 {
		return command, nil
	}
	var foreign []toolexec.TrimpathRule
	for _, rule := range c.Trimpath {
		if foreignAbsolute(rule.Prefix) {
			foreign = append(foreign, rule)
		}
	}

	var aliases []toolexec.TrimpathRule
	if len(foreign) > 0 {
		aliases, err = lineDirectiveRules(root, c.Sources, foreign)
		if err != nil {
			return nil, err
		}
	}
	return toolexec.RewriteCompileArgs(command, func(flag, value string) (string, error) {
		if flag == "-trimpath" {
			value = strings.ReplaceAll(value, executor.InputRootPlaceholder, root)
			if len(aliases) > 0 {
				value = toolexec.FormatTrimpath(aliases) + ";" + value
			}
		}
		return value, nil
	})
}

func foreignAbsolute(name string) bool {
	if runtime.GOOS == "windows" {
		return strings.HasPrefix(name, "/") && !filepath.IsAbs(name)
	}
	return (len(name) >= 3 && name[1] == ':' && (name[2] == '/' || name[2] == '\\')) ||
		strings.HasPrefix(name, "\\\\")
}

var directiveFilename = regexp.MustCompile(`^(?://line |/\*line )([^\r\n]+?):[0-9]+(?::[0-9]+)?$`)

// Go 1.25 trims the filename in a line directive as written. Newer
// compilers first resolve it relative to the source if the executor OS
// doesn't recognize it as absolute. Also, only a Windows compiler converts
// backslashes left after trimming to slashes. Map both compiler spellings
// to the client's trimmed filename without changing source bytes or columns.
func lineDirectiveRules(root string, sources []string, foreign []toolexec.TrimpathRule) ([]toolexec.TrimpathRule, error) {
	var aliases []toolexec.TrimpathRule
	seen := make(map[string]string)
	for _, source := range sources {
		if !localPath(source) {
			return nil, fmt.Errorf("invalid staged source %q", source)
		}
		data, err := os.ReadFile(filepath.Join(root, source))
		if err != nil {
			return nil, err
		}
		for name := range directiveNames(source, data) {
			if !foreignAbsolute(name) {
				continue
			}
			rule := foreignLineRule(name, foreign)
			for _, spelling := range []string{rule.Prefix, filepath.Join(filepath.Dir(source), rule.Prefix)} {
				if strings.Contains(spelling, ";") || strings.Contains(rule.Replacement, ";") || strings.Contains(rule.Replacement, "=>") {
					return nil, fmt.Errorf("cannot encode line directive %q in -trimpath", name)
				}
				key := strings.Map(func(r rune) rune {
					switch {
					case r == '\\':
						return '/'
					case 'A' <= r && r <= 'Z':
						return r + ('a' - 'A')
					}
					return r
				}, spelling)
				if prev, found := seen[key]; found {
					if prev != rule.Replacement {
						return nil, fmt.Errorf("conflicting -trimpath rules for %q", spelling)
					}
					continue
				}
				seen[key] = rule.Replacement
				aliases = append(aliases, toolexec.TrimpathRule{Prefix: spelling, Replacement: rule.Replacement})
			}
		}
	}
	// A more specific selected prefix must win even when we scanned a
	// source using the enclosing prefix first.
	sort.SliceStable(aliases, func(i, j int) bool { return len(aliases[i].Prefix) > len(aliases[j].Prefix) })
	return aliases, nil
}

func foreignLineRule(name string, rules []toolexec.TrimpathRule) toolexec.TrimpathRule {
	for _, rule := range rules {
		suffix, ok := rule.CutPathPrefix(name)
		if !ok {
			continue
		}
		// On Windows the compiler slash-normalizes the suffix itself.
		// One prefix therefore covers all files, preserving their case.
		if runtime.GOOS == "windows" {
			return rule
		}
		rule.Replacement = strings.ReplaceAll(rule.Replacement, "\\", "/")
		if !strings.Contains(suffix, "\\") {
			return rule
		}
		if rule.Replacement == "" && suffix != "" {
			suffix = suffix[1:]
		}
		return toolexec.TrimpathRule{Prefix: name, Replacement: strings.ReplaceAll(rule.Replacement+suffix, "\\", "/")}
	}
	// A generator may refer to a file outside the build's trimpath.
	return toolexec.TrimpathRule{Prefix: name, Replacement: strings.ReplaceAll(name, "\\", "/")}
}

func directiveNames(source string, data []byte) iter.Seq[string] {
	return func(yield func(string) bool) {
		if !bytes.Contains(data, []byte("//line ")) && !bytes.Contains(data, []byte("/*line ")) {
			return
		}
		file := token.NewFileSet().AddFile(source, -1, len(data))
		var s scanner.Scanner
		s.Init(file, data, func(token.Position, string) {}, scanner.ScanComments)
		for {
			pos, tok, lit := s.Scan()
			switch tok {
			case token.EOF:
				return
			case token.COMMENT:
				if strings.HasPrefix(lit, "//") {
					if file.PositionFor(pos, false).Column != 1 {
						continue
					}
				} else {
					lit = strings.TrimSuffix(lit, "*/")
				}
				match := directiveFilename.FindStringSubmatch(lit)
				if match != nil && !yield(match[1]) {
					return
				}
			}
		}
	}
}
