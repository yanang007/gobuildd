package client

import (
	"time"

	"github.com/yanang007/gocached/internal/bundler"
	"github.com/yanang007/gocached/internal/envconf"
	"github.com/yanang007/gocached/internal/wire"
)

// breakerMaxFailures is how many consecutive remote failures disable the
// remote for the rest of a go command.
const breakerMaxFailures = 3

// Config is the environment of `gocached prog`.
type Config struct {
	envconf.CacheDirEnv
	URL           string           `env:"GOCACHED_URL"` // empty means local only
	Token         string           `env:"GOCACHED_TOKEN"`
	NodeTag       NodeTag          `env:"GOCACHED_NODE_TAG"`
	RemoteTimeout envconf.Duration `env:"GOCACHED_TIMEOUT" envDefault:"2s"`
	DrainTimeout  envconf.Duration `env:"GOCACHED_DRAIN_TIMEOUT"`
	Quiet         envconf.Flag     `env:"GOCACHED_QUIET"`
	SkipKinds     envconf.KindSet  `env:"GOCACHED_SKIP_KINDS" envDefault:"index"` // not uploaded
	envconf.BatchLimits
	SmallMax      envconf.Count    `env:"GOCACHED_UPLOAD_SMALL_MAX"`
	BatchDelay    envconf.Duration `env:"GOCACHED_UPLOAD_BATCH_DELAY"`
	Concurrency   envconf.Count    `env:"GOCACHED_UPLOAD_CONCURRENCY"`
	BufferBytes   envconf.Count    `env:"GOCACHED_UPLOAD_BUFFER_BYTES"`
	UploadTimeout envconf.Duration `env:"GOCACHED_UPLOAD_TIMEOUT"`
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

func (t *NodeTag) UnmarshalText(text []byte) error {
	if err := wire.ValidNodeTag(string(text)); err != nil {
		return err
	}
	*t = NodeTag(text)
	return nil
}
