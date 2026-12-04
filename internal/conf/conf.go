// Package conf holds the configuration shared by every gobuildd process:
// the env parser that names a bad variable (Parse, ParseEnviron, ParseMap),
// the generic value types config fields are made of (Duration, Count, Flag,
// Toggle, KindSet, NameSet, NodeTag, Rules), and the settings both the
// client and the server read. Each type validates in its own UnmarshalText,
// so a field is valid once parsed. Packages define their own env-tagged
// config structs from these types. Some library packages also provide the
// assembly of their config from a KEY=value list, such as
// tracing.ConfigFromEnviron, which the commands call; the decoding itself
// always goes through this package's parser.
package conf

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/caarlos0/env/v11"

	"github.com/yanang007/gobuildd/internal/envx"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// CacheDirEnv is the environment shared by the client and the server that
// selects the cache dir. Both resolve it with gocache.Resolve (ADR 0003).
type CacheDirEnv struct {
	Dir    string `env:"GOBUILDD_DIR"`
	Shared Flag   `env:"GOBUILDD_SHARE"`
	// GOCACHE is go's own variable, the shared-mode fallback when `go env
	// GOCACHE` fails.
	GOCACHE string `env:"GOCACHE"`
}

// Resolve replaces Dir with the resolved cache dir.
func (e *CacheDirEnv) Resolve() error {
	dir, err := gocache.Resolve(gocache.ResolveOptions{
		Dir:    e.Dir,
		Shared: bool(e.Shared),
		// Resolve reads only GOCACHE, already parsed here.
		Getenv: func(string) string { return e.GOCACHE },
	})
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

// Parse fills cfg from the environment. An unset or empty variable keeps
// the field's envDefault or preset value. A value that fails to parse is an
// error naming the variable.
func Parse(cfg any) error {
	return ParseMap(cfg, nil)
}

// ParseEnviron is Parse reading from environ, a list of KEY=value pairs such
// as os.Environ or exec.Cmd.Env, resolved as os/exec does (envx.Map).
func ParseEnviron(cfg any, environ []string) error {
	return ParseMap(cfg, envx.Map(environ))
}

// ParseMap is Parse reading from values instead of the process environment.
// A nil map reads the process environment.
func ParseMap(cfg any, values map[string]string) error {
	err := env.ParseWithOptions(cfg, env.Options{Environment: values})
	var agg env.AggregateError
	if !errors.As(err, &agg) {
		return err
	}
	value := func(name string) string {
		if values == nil {
			// The parser itself reads the process environment when no map
			// is given; this only echoes the value it already read.
			return os.Getenv(name)
		}
		return values[name]
	}
	errs := make([]error, len(agg.Errors))
	for i, e := range agg.Errors {
		errs[i] = e
		var pe env.ParseError
		if errors.As(e, &pe) {
			name := envName(reflect.TypeOf(cfg).Elem(), pe.Name)
			errs[i] = fmt.Errorf("%s %q: %w", name, value(name), pe.Err)
		}
	}
	return errors.Join(errs...)
}

// envName returns the variable in the env tag of the field called name in
// struct type t, searching embedded structs too.
func envName(t reflect.Type, name string) string {
	if f, ok := t.FieldByName(name); ok {
		if tag, _, _ := strings.Cut(f.Tag.Get("env"), ","); tag != "" {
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
			return errors.New("want a duration such as 2s or a number of seconds")
		}
		p = time.Duration(secs * float64(time.Second))
	}
	if p <= 0 {
		return errors.New("must be positive")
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
		return errors.New("want a whole number")
	}
	if n <= 0 {
		return errors.New("must be positive")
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
			return fmt.Errorf("unknown kind %q, want none, all or a list of %s", k, kindNames())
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

// Flag is a strict switch: it is on only when set to exactly "1". Every
// other value, "true" and "yes" included, is off, and so is an unset or
// empty variable. Compare Toggle, which is on for most values.
type Flag bool

// UnmarshalText sets f to whether text is exactly "1".
func (f *Flag) UnmarshalText(text []byte) error {
	*f = string(text) == "1"
	return nil
}
