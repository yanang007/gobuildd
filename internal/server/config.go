package server

import (
	"fmt"
	"os"
	"time"

	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/internal/envconf"
	"github.com/yanang007/gobuildd/internal/rules"
)

// Config is the environment of `gobuildd-server`.
type Config struct {
	envconf.CacheDirEnv
	Addr         string           `env:"GOBUILDD_ADDR" envDefault:":8080"`
	Token        string           `env:"GOBUILDD_TOKEN"` // empty means no authentication
	MetricsPull  envconf.Flag     `env:"GOBUILDD_METRICS_PULL"`
	Pushgateway  string           `env:"GOBUILDD_PUSHGATEWAY"`
	PushInterval envconf.Duration `env:"GOBUILDD_PUSH_INTERVAL"`
	// SkipKinds lists the kinds refused on put.
	envconf.SkipKindsEnv
	envconf.BatchLimits

	// Exec turns on the executor for remote compile dispatch (ADR 0010).
	Exec envconf.Flag `env:"GOBUILDD_EXEC"`
	// ExecDir holds the scratch CAS and the action directories; empty means
	// "exec" under the cache dir's parent.
	ExecDir string `env:"GOBUILDD_EXEC_DIR"`
	// ExecGoroots lists GOROOT globs searched for toolchains, after the
	// default ones unless ExecDefaultGoroots is off.
	ExecGoroots []string `env:"GOBUILDD_EXEC_GOROOTS" envSeparator:","`
	// ExecDefaultGoroots searches the default GOROOT globs (mise, ~/sdk,
	// GOMODCACHE toolchains, /usr/local/go). "0" turns it off.
	ExecDefaultGoroots envconf.Flag `env:"GOBUILDD_EXEC_DEFAULT_GOROOTS" envDefault:"1"`
	// ExecCASBytes caps the scratch CAS; least recently used blobs are
	// evicted beyond it.
	ExecCASBytes envconf.Count `env:"GOBUILDD_EXEC_CAS_BYTES"`
	// ExecResources is the capacity in abstract units, e.g. cpu=32,mem=64;
	// empty means cpu=<number of CPUs>.
	ExecResources string `env:"GOBUILDD_EXEC_RESOURCES"`
	// ExecDemand maps import paths to demand: regex=>name=n,…;regex=>….
	ExecDemand rules.Rules[execserver.Resources] `env:"GOBUILDD_EXEC_DEMAND"`
	// ExecDefaultDemand is the demand of a package no rule matches; empty
	// means one unit of every dimension.
	ExecDefaultDemand string `env:"GOBUILDD_EXEC_DEFAULT_DEMAND"`
}

// DefaultExecCASBytes is the default scratch CAS cap, 10 GiB.
const DefaultExecCASBytes = 10 << 30

// ConfigFromEnv reads Config from the environment and resolves the cache
// dir.
func ConfigFromEnv() (Config, error) {
	cfg := Config{
		PushInterval: envconf.Duration(DefaultPushInterval),
		BatchLimits:  envconf.BatchLimits{BatchItems: DefaultMaxBatchItems, BatchBytes: DefaultMaxBatchBytes},
		ExecCASBytes: DefaultExecCASBytes,
	}
	if err := envconf.Parse(&cfg); err != nil {
		return cfg, err
	}
	return cfg, cfg.Resolve()
}

// metrics returns the metrics setup, naming the Pushgateway instance after
// the host.
func (c Config) metrics() (MetricsConfig, error) {
	m := MetricsConfig{
		Pull:         bool(c.MetricsPull),
		Pushgateway:  c.Pushgateway,
		PushInterval: time.Duration(c.PushInterval),
	}
	if m.Pushgateway != "" {
		host, err := os.Hostname()
		if err != nil {
			return m, fmt.Errorf("hostname for Pushgateway instance label: %w", err)
		}
		m.Instance = host
	}
	return m, nil
}
