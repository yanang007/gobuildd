package server

import (
	"fmt"
	"os"
	"time"

	"github.com/yanang007/gobuildd/internal/envconf"
	"github.com/yanang007/gobuildd/internal/native"
)

// Config is the environment of `gobuildd-server`.
type Config struct {
	envconf.CacheDirEnv
	Addr              string           `env:"GOBUILDD_ADDR" envDefault:":8080"`
	Token             string           `env:"GOBUILDD_TOKEN"` // empty means no authentication
	Executor          envconf.Flag     `env:"GOBUILDD_EXECUTOR"`
	ExecGOROOTs       string           `env:"GOBUILDD_EXEC_GOROOTS"`
	ExecCASBytes      envconf.Count    `env:"GOBUILDD_EXEC_CAS_BYTES"`
	ExecDir           string           `env:"GOBUILDD_EXEC_DIR"`
	ExecCapacity      string           `env:"GOBUILDD_EXEC_CAPACITY"`
	ExecDefaultDemand string           `env:"GOBUILDD_EXEC_DEFAULT_DEMAND"`
	ExecDemandRules   string           `env:"GOBUILDD_EXEC_DEMAND_RULES"`
	MetricsPull       envconf.Flag     `env:"GOBUILDD_METRICS_PULL"`
	Pushgateway       string           `env:"GOBUILDD_PUSHGATEWAY"`
	PushInterval      envconf.Duration `env:"GOBUILDD_PUSH_INTERVAL"`
	// SkipKinds lists the kinds refused on put.
	envconf.SkipKindsEnv
	envconf.BatchLimits
}

// ConfigFromEnv reads Config from the environment and resolves the cache
// dir.
func ConfigFromEnv() (Config, error) {
	cfg := Config{
		ExecCASBytes: envconf.Count(native.DefaultScratchLimit),
		PushInterval: envconf.Duration(DefaultPushInterval),
		BatchLimits:  envconf.BatchLimits{BatchItems: DefaultMaxBatchItems, BatchBytes: DefaultMaxBatchBytes},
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
