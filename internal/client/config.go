package client

import (
	"time"

	"github.com/yanang007/gobuildd/internal/bundler"
	"github.com/yanang007/gobuildd/internal/envconf"
	"github.com/yanang007/gobuildd/internal/rules"
	"github.com/yanang007/gobuildd/internal/wire"
)

// breakerMaxFailures is how many consecutive remote failures disable the
// remote for the rest of a go command.
const breakerMaxFailures = 3

// Config is the environment of `gobuildd prog`.
type Config struct {
	envconf.CacheDirEnv
	URL           string           `env:"GOBUILDD_URL"` // empty means local only
	Token         string           `env:"GOBUILDD_TOKEN"`
	NodeTag       NodeTag          `env:"GOBUILDD_NODE_TAG"`
	RemoteTimeout envconf.Duration `env:"GOBUILDD_TIMEOUT" envDefault:"2s"`
	DrainTimeout  envconf.Duration `env:"GOBUILDD_DRAIN_TIMEOUT"`
	Quiet         envconf.Flag     `env:"GOBUILDD_QUIET"`
	// SkipKinds lists the kinds not uploaded.
	envconf.SkipKindsEnv
	// SkipCommands lists regex rules that, when matched against the parent
	// process command line, cause the session to bypass the remote backend.
	// "none" disables. The rule language is package rules.
	SkipCommands rules.Rules[struct{}] `env:"GOBUILDD_SKIP_COMMANDS" envDefault:"!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)"`
	envconf.BatchLimits
	SmallMax      envconf.Count    `env:"GOBUILDD_UPLOAD_SMALL_MAX"`
	BatchDelay    envconf.Duration `env:"GOBUILDD_UPLOAD_BATCH_DELAY"`
	Concurrency   envconf.Count    `env:"GOBUILDD_UPLOAD_CONCURRENCY"`
	BufferBytes   envconf.Count    `env:"GOBUILDD_UPLOAD_BUFFER_BYTES"`
	UploadTimeout envconf.Duration `env:"GOBUILDD_UPLOAD_TIMEOUT"`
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

// ConfigFromEnv reads Config from the environment and resolves the cache
// dir.
func ConfigFromEnv() (Config, error) {
	d := DefaultUpload
	cfg := Config{
		DrainTimeout:  envconf.Duration(DefaultDrainTimeout),
		BatchLimits:   envconf.BatchLimits{BatchItems: envconf.Count(d.MaxItems), BatchBytes: envconf.Count(d.MaxBytes)},
		SmallMax:      envconf.Count(d.Oversize),
		BatchDelay:    envconf.Duration(d.MaxDelay),
		Concurrency:   envconf.Count(d.Concurrency),
		BufferBytes:   envconf.Count(d.BufferBytes),
		UploadTimeout: envconf.Duration(DefaultUploadTimeout),
	}
	if err := envconf.Parse(&cfg); err != nil {
		return cfg, err
	}
	return cfg, cfg.Resolve()
}

// NodeTag is a node tag sent to the server (wire.ValidNodeTag).
type NodeTag string

// UnmarshalText sets t from text, rejecting a tag wire.ValidNodeTag refuses.
func (t *NodeTag) UnmarshalText(text []byte) error {
	if err := wire.ValidNodeTag(string(text)); err != nil {
		return err
	}
	*t = NodeTag(text)
	return nil
}
