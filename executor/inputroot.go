package executor

import (
	"fmt"
	"path"
	"strings"

	"github.com/yanang007/gobuildd/protocol/toolexec"
)

// InputRootPlaceholder is the literal a client writes for the input root in
// a -trimpath prefix of a dispatched compile. Only the executor fills it in,
// and only inside -trimpath (ADR 0010), so a source file or another flag
// value cannot smuggle in a server path.
const InputRootPlaceholder = "${INPUT_ROOT}"

// CheckCompileInRoot reports whether a compile command line, as an executor
// receives it, names only files inside the input root it runs in: every
// source and every input or output flag value must be a relative,
// "/"-separated path that stays inside it. A flag whose value names other
// files (toolexec.FlagPath) or an unknown flag is refused. -trimpath may
// hold any prefixes, since it only rewrites recorded names;
// InputRootPlaceholder is allowed only there. No argument may start with
// "@": compile expands every such token, a flag's separate value included,
// as a response file before it parses flags, so a staged input could
// otherwise carry arguments this check never sees.
func CheckCompileInRoot(args []string) error {
	for _, a := range args {
		if strings.HasPrefix(a, "@") {
			return fmt.Errorf("response file argument %q", a)
		}
	}
	_, err := toolexec.RewriteCompileArgs(args, func(flag, v string) (string, error) {
		kind, known := toolexec.CompileFlagKind(flag)
		switch {
		case flag != "" && !known:
			return "", fmt.Errorf("unknown flag %q", flag)
		case flag == "-trimpath":
			return v, nil
		case strings.Contains(v, InputRootPlaceholder):
			return "", fmt.Errorf("%s: placeholder outside -trimpath", flagOrSource(flag))
		case flag == "", kind == toolexec.FlagInput, kind == toolexec.FlagOutput:
			if !inRoot(v) {
				return "", fmt.Errorf("%s %q is not a path inside the input root", flagOrSource(flag), v)
			}
		case kind == toolexec.FlagPath:
			return "", fmt.Errorf("flag %s names files outside the model", flag)
		}
		return v, nil
	})
	return err
}

func flagOrSource(flag string) string {
	if flag == "" {
		return "source"
	}
	return "flag " + flag
}

// inRoot reports whether rel is a relative "/"-separated path that stays
// inside its root on every OS.
func inRoot(rel string) bool {
	if rel == "" || strings.ContainsAny(rel, `\:`) || strings.HasPrefix(rel, "/") {
		return false
	}
	return path.Clean(rel) == rel && rel != "." && rel != ".." && !strings.HasPrefix(rel, "../")
}
