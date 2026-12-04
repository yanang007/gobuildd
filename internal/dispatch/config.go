// Package dispatch reads the client's dispatch configuration and carries
// the dispatch spool from `gobuildd toolexec` to `gobuildd prog` (ADR
// 0010). The dispatch interceptor itself is the public executor/dispatch,
// which the client builds from Config once, when it assembles the chain.
package dispatch

import (
	"fmt"
	"strings"
	"time"

	"github.com/yanang007/gobuildd/internal/envconf"
	"github.com/yanang007/gobuildd/internal/envx"
	"github.com/yanang007/gobuildd/internal/rules"
)

// PackagesEnv selects the packages to dispatch. Empty means dispatch is off
// and toolexec keeps its zero-cost exec path.
const PackagesEnv = "GOBUILDD_DISPATCH_PACKAGES"

// DefaultTimeout bounds queueing and execution of one dispatched compile.
const DefaultTimeout = 10 * time.Minute

// Config is the client's dispatch environment.
type Config struct {
	// Packages is GOBUILDD_DISPATCH_PACKAGES, decoded once by the env parser
	// in ConfigFromEnv.
	Packages rules.Rules[struct{}]
	URL      string // GOBUILDD_EXEC_URL, defaulting to GOBUILDD_URL
	Token    string
	NodeTag  string
	Timeout  time.Duration
	// RecordDir is GOBUILDD_EXEC_DEBUG_RECORD: when set, every action that
	// ran remotely is recorded there for replay.
	RecordDir string
}

// ConfigFromEnv reads Config from env. It returns ok=false when
// GOBUILDD_DISPATCH_PACKAGES is empty.
func ConfigFromEnv(env []string) (cfg Config, ok bool, err error) {
	if strings.TrimSpace(envx.Get(env, PackagesEnv)) == "" {
		return Config{}, false, nil
	}
	// Only the package rules are decoded by the env parser for now; the
	// other fields move to it with the dispatch config unification (#144).
	var decoded struct {
		Packages rules.Rules[struct{}] `env:"GOBUILDD_DISPATCH_PACKAGES"`
	}
	if err := envconf.ParseMap(&decoded, envx.Map(env)); err != nil {
		return Config{}, false, err
	}
	cfg.Packages = decoded.Packages
	if len(cfg.Packages) == 0 {
		return Config{}, false, nil
	}
	cfg.URL = envx.Get(env, "GOBUILDD_EXEC_URL")
	if cfg.URL == "" {
		cfg.URL = envx.Get(env, "GOBUILDD_URL")
	}
	cfg.Token = envx.Get(env, "GOBUILDD_TOKEN")
	cfg.NodeTag = envx.Get(env, "GOBUILDD_NODE_TAG")
	cfg.RecordDir = envx.Get(env, "GOBUILDD_EXEC_DEBUG_RECORD")
	cfg.Timeout = DefaultTimeout
	if s := envx.Get(env, "GOBUILDD_DISPATCH_TIMEOUT"); s != "" {
		var d envconf.Duration
		if err := d.UnmarshalText([]byte(s)); err != nil {
			return Config{}, false, fmt.Errorf("GOBUILDD_DISPATCH_TIMEOUT: %w", err)
		}
		cfg.Timeout = time.Duration(d)
	}
	return cfg, true, nil
}
