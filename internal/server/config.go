package server

import (
	"fmt"
	"os"
	"time"

	"github.com/yanang007/gocached/internal/envconf"
)

// Config is the environment of `gocached-server`.
type Config struct {
	envconf.CacheDirEnv
	Addr         string           `env:"GOCACHED_ADDR" envDefault:":8080"`
	Token        string           `env:"GOCACHED_TOKEN"` // empty means no authentication
	MetricsPull  envconf.Flag     `env:"GOCACHED_METRICS_PULL"`
	Pushgateway  string           `env:"GOCACHED_PUSHGATEWAY"`
	PushInterval envconf.Duration `env:"GOCACHED_PUSH_INTERVAL"`
	SkipKinds    envconf.KindSet  `env:"GOCACHED_SKIP_KINDS" envDefault:"index"` // refused on put
	envconf.BatchLimits
}

// ConfigFromEnv reads Config from the environment and resolves the cache
// dir.
func ConfigFromEnv() (Config, error) {
	cfg := Config{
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
