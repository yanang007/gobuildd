package envx

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"github.com/caarlos0/env/v11"
)

// Parse fills cfg from the environment. An unset or empty variable keeps
// the field's envDefault or preset value. A value that fails to parse is an
// error naming the variable.
func Parse(cfg any) error {
	return ParseMap(cfg, nil)
}

// ParseEnviron is Parse reading from environ, a list of KEY=value pairs such
// as os.Environ or exec.Cmd.Env, resolved as os/exec does (Map).
func ParseEnviron(cfg any, environ []string) error {
	return ParseMap(cfg, Map(environ))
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
