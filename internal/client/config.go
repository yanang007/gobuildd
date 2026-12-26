package client

import (
	"fmt"
	"time"

	"github.com/yanang007/gobuildd/envx"
	"github.com/yanang007/gobuildd/internal/bundler"
	"github.com/yanang007/gobuildd/internal/conf"
	"github.com/yanang007/gobuildd/internal/wire"
)

// breakerMaxFailures is how many consecutive remote failures disable the
// remote for the rest of a go command.
const breakerMaxFailures = 3

// Config is the environment of `gobuildd prog`.
type Config struct {
	conf.CacheDirEnv
	WriteBufferBytes int `env:"GOBUILDD_WRITE_BUFFER_BYTES"`

	URL           string        `env:"GOBUILDD_URL"` // empty means local only
	Token         string        `env:"GOBUILDD_TOKEN"`
	NodeTag       wire.NodeTag  `env:"GOBUILDD_NODE_TAG"`
	RemoteTimeout envx.Duration `env:"GOBUILDD_TIMEOUT" envDefault:"2s"`
	DrainTimeout  envx.Duration `env:"GOBUILDD_DRAIN_TIMEOUT"`
	Quiet         envx.Flag     `env:"GOBUILDD_QUIET"`
	// Trace turns on prog spans when set to any non-empty value (traceEnv).
	Trace string `env:"GOBUILDD_TRACE"`
	// SkipKinds lists the kinds not uploaded.
	conf.SkipKindsEnv
	// SkipCommands lists regex rules that, when matched against the parent
	// process command line, cause the session to bypass the remote backend.
	// "none" disables. The rule language is envx.Rules.
	SkipCommands envx.Rules[struct{}] `env:"GOBUILDD_SKIP_COMMANDS" envDefault:"!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)"`
	conf.BatchLimits
	SmallMax      envx.Count    `env:"GOBUILDD_UPLOAD_SMALL_MAX"`
	BatchDelay    envx.Duration `env:"GOBUILDD_UPLOAD_BATCH_DELAY"`
	Concurrency   envx.Count    `env:"GOBUILDD_UPLOAD_CONCURRENCY"`
	BufferBytes   envx.Count    `env:"GOBUILDD_UPLOAD_BUFFER_BYTES"`
	UploadTimeout envx.Duration `env:"GOBUILDD_UPLOAD_TIMEOUT"`
}

// upload returns the client's upload batching options.
func (c Config) upload() bundler.Options {
	return bundler.Options{
		MaxItems:    int(c.BatchItems),
		MaxBytes:    int64(c.BatchBytes),
		Oversize:    int64(c.SmallMax),
		MaxDelay:    time.Duration(c.BatchDelay),
		Concurrency: int(c.Concurrency),
		BufferBytes: int64(c.BufferBytes),
	}
}

// DefaultConfig is Config before the environment is parsed into it: the
// defaults that are not envDefault tags.
func DefaultConfig() Config {
	d := DefaultUpload
	return Config{
		WriteBufferBytes: 16 << 20,

		SkipKindsEnv:  conf.DefaultSkipKinds(),
		DrainTimeout:  envx.Duration(DefaultDrainTimeout),
		BatchLimits:   conf.BatchLimits{BatchItems: envx.Count(d.MaxItems), BatchBytes: envx.Count(d.MaxBytes)},
		SmallMax:      envx.Count(d.Oversize),
		BatchDelay:    envx.Duration(d.MaxDelay),
		Concurrency:   envx.Count(d.Concurrency),
		BufferBytes:   envx.Count(d.BufferBytes),
		UploadTimeout: envx.Duration(DefaultUploadTimeout),
	}
}

// ConfigFromEnv is prog's assembly of Config: DefaultConfig, the process
// environment parsed into it, and the cache dir resolved. Any invalid value
// is an error naming the variable, and prog refuses to start.
func ConfigFromEnv() (Config, error) {
	cfg := DefaultConfig()
	if err := envx.Parse(&cfg); err != nil {
		return cfg, err
	}
	if cfg.WriteBufferBytes < 0 {
		return cfg, fmt.Errorf("GOBUILDD_WRITE_BUFFER_BYTES %d: must be nonnegative", cfg.WriteBufferBytes)
	}
	return cfg, cfg.Resolve()
}
