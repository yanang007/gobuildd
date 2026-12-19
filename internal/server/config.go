package server

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/internal/conf"
)

// Config is the environment of `gobuildd-server`.
type Config struct {
	conf.CacheDirEnv
	Addr         string        `env:"GOBUILDD_ADDR" envDefault:":8080"`
	Token        string        `env:"GOBUILDD_TOKEN"` // empty means no authentication
	MetricsPull  envx.Flag     `env:"GOBUILDD_METRICS_PULL"`
	Pushgateway  string        `env:"GOBUILDD_PUSHGATEWAY"`
	PushInterval envx.Duration `env:"GOBUILDD_PUSH_INTERVAL"`
	// SkipKinds lists the kinds refused on put.
	conf.SkipKindsEnv
	conf.BatchLimits
	// TraceSkip lists the request groups that get no server span.
	TraceSkip TraceSkip `env:"GOBUILDD_SERVER_TRACE_SKIP" envDefault:"cache"`

	// Exec turns on the executor for remote compile dispatch (ADR 0010).
	Exec envx.Flag `env:"GOBUILDD_EXEC"`
	// ExecDir holds the scratch CAS and the action directories; empty means
	// "exec" under the cache dir's parent.
	ExecDir string `env:"GOBUILDD_EXEC_DIR"`
	// ExecGoroots lists GOROOT globs searched for toolchains, after the
	// default ones unless ExecDefaultGoroots is off.
	ExecGoroots []string `env:"GOBUILDD_EXEC_GOROOTS" envSeparator:","`
	// ExecDefaultGoroots searches the default GOROOT globs (mise, ~/sdk,
	// GOMODCACHE toolchains, /usr/local/go). Any value but "1" turns it off.
	ExecDefaultGoroots envx.Flag `env:"GOBUILDD_EXEC_DEFAULT_GOROOTS" envDefault:"1"`
	// ExecCASBytes caps the scratch CAS; least recently used blobs are
	// evicted beyond it.
	ExecCASBytes envx.Count `env:"GOBUILDD_EXEC_CAS_BYTES"`
	// ExecResources is the capacity in abstract units, e.g. cpu=32,mem=64;
	// unset means cpu=<number of CPUs>.
	ExecResources execCapacity `env:"GOBUILDD_EXEC_RESOURCES"`
	// ExecDemand maps import paths to demand: regex=>name=n,…;regex=>….
	ExecDemand envx.Rules[execserver.Resources] `env:"GOBUILDD_EXEC_DEMAND"`
	// ExecDefaultDemand is the demand of a package no rule matches; unset
	// means one unit of every capacity dimension.
	ExecDefaultDemand execserver.Resources `env:"GOBUILDD_EXEC_DEFAULT_DEMAND"`
	// HostEnv locates the default toolchain install places.
	HostEnv

	// exec is resolved from the Exec* settings and HostEnv by
	// ConfigFromEnv when Exec is on.
	exec execSetup
}

// execCapacity is GOBUILDD_EXEC_RESOURCES: execserver.Resources with at
// least one dimension. A blank value leaves it nil, which resolveExec reads
// as cpu=<number of CPUs>.
type execCapacity execserver.Resources

// UnmarshalText parses text as execserver.ParseResources does, and rejects
// a value with no dimensions, such as ",".
func (c *execCapacity) UnmarshalText(text []byte) error {
	if strings.TrimSpace(string(text)) == "" {
		*c = nil
		return nil
	}
	r, err := execserver.ParseResources(string(text))
	if err != nil {
		return err
	}
	if len(r) == 0 {
		return errors.New("no dimensions")
	}
	*c = execCapacity(r)
	return nil
}

// HostEnv is the host environment the executor reads to locate the default
// toolchain install places (ADR 0010).
type HostEnv struct {
	LocalAppData string `env:"LOCALAPPDATA"` // Windows only
	MiseData     string `env:"MISE_DATA_DIR"`
	GOMODCACHE   string `env:"GOMODCACHE"`
	// GOPATH locates the module cache when GOMODCACHE is unset.
	GOPATH string `env:"GOPATH"`
}

// execSetup is the executor setup read once, when the config loads.
type execSetup struct {
	capacity execserver.Resources
	demand   *execserver.Demand
	layout   execserver.Layout // default toolchain install places
}

// DefaultExecCASBytes is the default scratch CAS cap, 10 GiB.
const DefaultExecCASBytes = 10 << 30

// ConfigFromEnv reads Config from the environment, resolves the cache dir
// and, when Exec is on, the executor setup. Any invalid value is an error
// naming the variable, so the server refuses to start.
func ConfigFromEnv() (Config, error) {
	cfg := Config{
		PushInterval: envx.Duration(DefaultPushInterval),
		BatchLimits:  conf.BatchLimits{BatchItems: DefaultMaxBatchItems, BatchBytes: DefaultMaxBatchBytes},
		ExecCASBytes: DefaultExecCASBytes,
	}
	if err := envx.Parse(&cfg); err != nil {
		return cfg, err
	}
	if err := cfg.Resolve(); err != nil {
		return cfg, err
	}
	if cfg.Exec {
		home, _ := os.UserHomeDir()
		if err := cfg.resolveExec(runtime.NumCPU(), home); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

// resolveExec applies the defaults to the parsed capacity and demand
// settings, checks them against each other and locates the default
// toolchain install places from HostEnv and home. An unset capacity is
// cpu=numCPU, and an unset default demand one unit of every capacity
// dimension. Every demand must name only dimensions of the capacity; an
// error names the variable that does not.
func (c *Config) resolveExec(numCPU int, home string) error {
	capacity := execserver.Resources(c.ExecResources)
	if capacity == nil {
		capacity = execserver.Resources{"cpu": int64(numCPU)}
	}
	def := c.ExecDefaultDemand
	if def == nil {
		def = execserver.Resources{}
		for k := range capacity {
			def[k] = 1
		}
	} else if err := execserver.NewDemand(nil, def).Check(capacity); err != nil {
		return fmt.Errorf("GOBUILDD_EXEC_DEFAULT_DEMAND %q: %w", def.String(), err)
	}
	// The default demand has passed, so a failure here is a demand rule's.
	demand := execserver.NewDemand(c.ExecDemand, def)
	if err := demand.Check(capacity); err != nil {
		return fmt.Errorf("GOBUILDD_EXEC_DEMAND: %w", err)
	}
	c.exec = execSetup{capacity: capacity, demand: demand, layout: c.HostEnv.layout(home)}
	return nil
}

// layout returns the default toolchain install places h and the home
// directory describe. The module cache is GOMODCACHE, else pkg/mod under
// the first GOPATH entry, which defaults to ~/go.
func (h HostEnv) layout(home string) execserver.Layout {
	l := execserver.Layout{
		Home:         home,
		LocalAppData: h.LocalAppData,
		MiseData:     h.MiseData,
		GOMODCACHE:   h.GOMODCACHE,
	}
	if l.GOMODCACHE == "" {
		gopath := h.GOPATH
		if gopath == "" && home != "" {
			gopath = filepath.Join(home, "go")
		}
		if gopath != "" {
			l.GOMODCACHE = filepath.Join(filepath.SplitList(gopath)[0], "pkg", "mod")
		}
	}
	return l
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
