package client

import (
	"time"

	"github.com/yanang007/gobuildd/internal/bundler"
	"github.com/yanang007/gobuildd/internal/conf"
)

// breakerMaxFailures is how many consecutive remote failures disable the
// remote for the rest of a go command.
const breakerMaxFailures = 3

// Config is the environment of `gobuildd prog`.
type Config struct {
	conf.CacheDirEnv
	URL           string        `env:"GOBUILDD_URL"` // empty means local only
	Token         string        `env:"GOBUILDD_TOKEN"`
	NodeTag       conf.NodeTag  `env:"GOBUILDD_NODE_TAG"`
	RemoteTimeout conf.Duration `env:"GOBUILDD_TIMEOUT" envDefault:"2s"`
	DrainTimeout  conf.Duration `env:"GOBUILDD_DRAIN_TIMEOUT"`
	Quiet         conf.Flag     `env:"GOBUILDD_QUIET"`
	// Trace turns on prog spans when set to any non-empty value (traceEnv).
	Trace string `env:"GOBUILDD_TRACE"`
	// SkipKinds lists the kinds not uploaded.
	conf.SkipKindsEnv
	// SkipCommands lists regex rules that, when matched against the parent
	// process command line, cause the session to bypass the remote backend.
	// "none" disables. The rule language is conf.Rules.
	SkipCommands conf.Rules[struct{}] `env:"GOBUILDD_SKIP_COMMANDS" envDefault:"!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)"`
	conf.BatchLimits
	SmallMax      conf.Count    `env:"GOBUILDD_UPLOAD_SMALL_MAX"`
	BatchDelay    conf.Duration `env:"GOBUILDD_UPLOAD_BATCH_DELAY"`
	Concurrency   conf.Count    `env:"GOBUILDD_UPLOAD_CONCURRENCY"`
	BufferBytes   conf.Count    `env:"GOBUILDD_UPLOAD_BUFFER_BYTES"`
	UploadTimeout conf.Duration `env:"GOBUILDD_UPLOAD_TIMEOUT"`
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
		DrainTimeout:  conf.Duration(DefaultDrainTimeout),
		BatchLimits:   conf.BatchLimits{BatchItems: conf.Count(d.MaxItems), BatchBytes: conf.Count(d.MaxBytes)},
		SmallMax:      conf.Count(d.Oversize),
		BatchDelay:    conf.Duration(d.MaxDelay),
		Concurrency:   conf.Count(d.Concurrency),
		BufferBytes:   conf.Count(d.BufferBytes),
		UploadTimeout: conf.Duration(DefaultUploadTimeout),
	}
}

// ConfigFromEnv is prog's assembly of Config: DefaultConfig, the process
// environment parsed into it, and the cache dir resolved. Any invalid value
// is an error naming the variable, and prog refuses to start.
func ConfigFromEnv() (Config, error) {
	cfg := DefaultConfig()
	if err := conf.Parse(&cfg); err != nil {
		return cfg, err
	}
	return cfg, cfg.Resolve()
}
