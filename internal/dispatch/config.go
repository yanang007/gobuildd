// Package dispatch defines the client's dispatch configuration and carries
// the dispatch spool from `gobuildd toolexec` to `gobuildd prog` (ADR
// 0010). The dispatch interceptor itself is the public executor/dispatch,
// which the client builds from Config once, when it assembles the chain.
// The package reads no environment: the client's assembly code parses it
// into Config with envx.ParseEnviron.
package dispatch

import (
	"time"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/internal/conf"
	"github.com/yanang007/gobuildd/internal/wire"
)

// PackagesEnv selects the packages to dispatch. Empty, none, or only
// spaces and commas means dispatch is off and toolexec keeps its zero-cost
// exec path.
const PackagesEnv = "GOBUILDD_DISPATCH_PACKAGES"

// DefaultTimeout bounds queueing and execution of one dispatched compile.
const DefaultTimeout = 10 * time.Minute

// Config is the client's dispatch environment.
type Config struct {
	conf.SkipKindsEnv
	// Packages selects the import paths to dispatch; no rules means
	// dispatch is off.
	Packages envx.Rules[struct{}] `env:"GOBUILDD_DISPATCH_PACKAGES"`
	// ExecURL is the executor; empty means URL.
	ExecURL string       `env:"GOBUILDD_EXEC_URL"`
	URL     string       `env:"GOBUILDD_URL"`
	Token   string       `env:"GOBUILDD_TOKEN"`
	NodeTag wire.NodeTag `env:"GOBUILDD_NODE_TAG"`
	// Timeout bounds queueing and execution of one dispatched compile.
	Timeout envx.Duration `env:"GOBUILDD_DISPATCH_TIMEOUT"`
	// QueueTimeout optionally limits the wait for executor resources.
	QueueTimeout envx.Duration `env:"GOBUILDD_DISPATCH_QUEUE_TIMEOUT"`
	// RecordDir, when set, records every action that ran remotely there
	// for replay.
	RecordDir string `env:"GOBUILDD_EXEC_DEBUG_RECORD"`
}

// DefaultConfig is Config before the environment is parsed into it.
func DefaultConfig() Config {
	return Config{SkipKindsEnv: conf.DefaultSkipKinds(), Timeout: envx.Duration(DefaultTimeout)}
}

// On reports whether any package is selected for dispatch.
func (c Config) On() bool { return len(c.Packages) > 0 }

// ExecutorURL is the executor's address: GOBUILDD_EXEC_URL, falling back
// to GOBUILDD_URL.
func (c Config) ExecutorURL() string {
	if c.ExecURL != "" {
		return c.ExecURL
	}
	return c.URL
}
