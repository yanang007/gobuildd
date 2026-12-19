package client

import (
	"strings"
	"unicode"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/internal/dispatch"
)

// dispatchOn reports whether GOBUILDD_DISPATCH_PACKAGES turns dispatch on,
// reading only that variable. It is off when the variable is unset, empty,
// "none", or holds only spaces and commas: exactly when envx.Rules decodes
// it to no rules. It is the cheap check toolexec makes before it reads any
// other config (ADR 0006).
func dispatchOn(env []string) bool {
	return packageRulesOn(env, dispatch.PackagesEnv)
}

// packageRulesOn mirrors the empty cases of envx.Rules without parsing the
// environment on the fast path (ADR 0006).
func packageRulesOn(env []string, key string) bool {
	v := strings.TrimSpace(envx.Get(env, key))
	if v == "none" {
		return false
	}
	return strings.TrimFunc(v, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) != ""
}

// loadDispatch is the assembly of dispatch.Config from env, a list of
// KEY=value pairs. ok is false when dispatch is off (dispatchOn). Then no
// setting is parsed, so none can fail a build that does not dispatch.
// Otherwise every dispatch setting is decoded once, and any invalid value
// is an error naming the variable.
func loadDispatch(env []string) (cfg dispatch.Config, ok bool, err error) {
	if !dispatchOn(env) {
		return dispatch.Config{}, false, nil
	}
	cfg = dispatch.DefaultConfig()
	if err := envx.ParseEnviron(&cfg, env); err != nil {
		return dispatch.Config{}, false, err
	}
	return cfg, cfg.On(), nil
}
