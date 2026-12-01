// Package envconf holds the environment configuration shared by the client
// and the server: value types, the parser that names a bad variable, and
// the settings both roles read.
package envconf

import (
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"

	"github.com/yanang007/gobuildd/protocol/gocache"
)

// CacheDirEnv is the environment shared by the client and the server that
// selects the cache dir. Both resolve it with gocache.Resolve (ADR 0003).
type CacheDirEnv struct {
	Dir    string `env:"GOBUILDD_DIR"`
	Shared Flag   `env:"GOBUILDD_SHARE"`
}

// Resolve replaces Dir with the resolved cache dir.
func (e *CacheDirEnv) Resolve() error {
	dir, err := gocache.Resolve(gocache.ResolveOptions{Dir: e.Dir, Shared: bool(e.Shared)})
	e.Dir = dir
	return err
}

// BatchLimits is the environment shared by the client and the server that
// bounds one upload batch: the client's batching limits and the server's
// hard limits (ADR 0005).
type BatchLimits struct {
	BatchItems Count `env:"GOBUILDD_UPLOAD_BATCH_ITEMS"`
	BatchBytes Count `env:"GOBUILDD_UPLOAD_BATCH_BYTES"`
}

// SkipKindsEnv is the environment shared by the client and the server that
// names the entry kinds a role skips; it defaults to index. Each role's
// Config documents what skipping means for it.
type SkipKindsEnv struct {
	SkipKinds KindSet `env:"GOBUILDD_SKIP_KINDS" envDefault:"index"`
}

// OTLPTraceSetting resolves an exporter setting for traces. A signal-specific
// endpoint is a complete URL, while a generic endpoint is a base URL.
func OTLPTraceSetting(getenv func(string) string, name string) string {
	if v := getenv("OTEL_EXPORTER_OTLP_TRACES_" + name); v != "" {
		return v
	}
	v := getenv("OTEL_EXPORTER_OTLP_" + name)
	if name == "ENDPOINT" && v != "" {
		if endpoint, err := url.JoinPath(v, "v1/traces"); err == nil {
			return endpoint
		}
	}
	return v
}

// Parse fills cfg from the environment. An unset or empty variable keeps
// the field's envDefault or preset value. A value that fails to parse is an
// error naming the variable.
func Parse(cfg any) error {
	return ParseFromMap(cfg, nil)
}

// ParseFromMap reads cfg from the given environment. A nil map uses the
// process environment.
func ParseFromMap(cfg any, values map[string]string) error {
	err := env.ParseWithOptions(cfg, env.Options{Environment: values})
	var agg env.AggregateError
	if !errors.As(err, &agg) {
		return err
	}
	errs := make([]error, len(agg.Errors))
	for i, e := range agg.Errors {
		errs[i] = e
		var pe env.ParseError
		if errors.As(e, &pe) {
			errs[i] = fmt.Errorf("invalid %s %w", envName(reflect.TypeOf(cfg).Elem(), pe.Name), pe.Err)
		}
	}
	return errors.Join(errs...)
}

// envName returns the env tag of the field called name in struct type t,
// searching embedded structs too.
func envName(t reflect.Type, name string) string {
	if f, ok := t.FieldByName(name); ok {
		if tag := f.Tag.Get("env"); tag != "" {
			return tag
		}
	}
	return name
}

// Duration is a positive time.Duration written as a Go duration ("2s",
// "500ms") or a plain number of seconds ("1.5").
type Duration time.Duration

// UnmarshalText parses text as a positive Duration.
func (d *Duration) UnmarshalText(text []byte) error {
	v := string(text)
	p, err := time.ParseDuration(v)
	if err != nil {
		secs, ferr := strconv.ParseFloat(v, 64)
		if ferr != nil {
			return fmt.Errorf("%q: want a duration such as 2s or a number of seconds", v)
		}
		p = time.Duration(secs * float64(time.Second))
	}
	if p <= 0 {
		return fmt.Errorf("%q: must be positive", v)
	}
	*d = Duration(p)
	return nil
}

// Count is a positive integer, such as a number of items or bytes. Byte
// counts are plain integers (4194304, not 4MiB), like strconv parses them.
type Count int64

// UnmarshalText parses text as a positive Count.
func (c *Count) UnmarshalText(text []byte) error {
	v := string(text)
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return fmt.Errorf("%q: want a whole number", v)
	}
	if n <= 0 {
		return fmt.Errorf("%q: must be positive", v)
	}
	*c = Count(n)
	return nil
}

// KindSet is a GOBUILDD_SKIP_KINDS list: comma-separated kind names. "none"
// is the empty set and "all" is every kind, including other; neither
// combines with names.
type KindSet gocache.Set

// UnmarshalText parses text as a KindSet.
func (s *KindSet) UnmarshalText(text []byte) error {
	v := string(text)
	switch strings.TrimSpace(v) {
	case "none":
		*s = 0
		return nil
	case "all":
		*s = KindSet(gocache.SetOf(gocache.All[:]...))
		return nil
	}
	var set gocache.Set
	for _, name := range strings.Split(v, ",") {
		k := gocache.Kind(strings.TrimSpace(name))
		if !k.Known() {
			return fmt.Errorf("%q: unknown kind %q, want none, all or a list of %s", v, k, kindNames())
		}
		set = set.With(k)
	}
	*s = KindSet(set)
	return nil
}

// kindNames lists every kind, for error messages.
func kindNames() string {
	parts := make([]string, len(gocache.All))
	for i, k := range gocache.All {
		parts[i] = string(k)
	}
	return strings.Join(parts, ", ")
}

// Flag is a switch that is on only when set to "1".
type Flag bool

// UnmarshalText sets f to whether text is "1".
func (f *Flag) UnmarshalText(text []byte) error {
	*f = string(text) == "1"
	return nil
}
