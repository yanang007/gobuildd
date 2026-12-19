package envx_test

import (
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/envx"
)

// values is a config made of every generic value type.
type values struct {
	Duration envx.Duration `env:"T_DURATION"`
	Count    envx.Count    `env:"T_COUNT"`
	Flag     envx.Flag     `env:"T_FLAG"`
	Toggle   envx.Toggle   `env:"T_TOGGLE"`
	Set      envx.NameSet  `env:"T_SET"`
}

func parse(t *testing.T, env map[string]string) (values, error) {
	t.Helper()
	var v values
	err := envx.ParseMap(&v, env)
	return v, err
}

func TestValueTypesParse(t *testing.T) {
	for _, tc := range []struct {
		env   map[string]string
		check func(values) bool
	}{
		{map[string]string{"T_DURATION": "2s"}, func(v values) bool { return time.Duration(v.Duration) == 2*time.Second }},
		{map[string]string{"T_DURATION": "1.5"}, func(v values) bool { return time.Duration(v.Duration) == 1500*time.Millisecond }},
		{map[string]string{"T_COUNT": "7"}, func(v values) bool { return v.Count == 7 }},
		{map[string]string{"T_FLAG": "1"}, func(v values) bool { return bool(v.Flag) }},
		{map[string]string{"T_FLAG": "true"}, func(v values) bool { return !bool(v.Flag) }},
		{map[string]string{"T_FLAG": "0"}, func(v values) bool { return !bool(v.Flag) }},
		{map[string]string{"T_TOGGLE": "1"}, func(v values) bool { return bool(v.Toggle) }},
		{map[string]string{"T_TOGGLE": "true"}, func(v values) bool { return bool(v.Toggle) }},
		{map[string]string{"T_TOGGLE": "yes"}, func(v values) bool { return bool(v.Toggle) }},
		{map[string]string{"T_TOGGLE": "0"}, func(v values) bool { return !bool(v.Toggle) }},
		{map[string]string{"T_TOGGLE": "false"}, func(v values) bool { return !bool(v.Toggle) }},
		{map[string]string{"T_TOGGLE": "FALSE"}, func(v values) bool { return !bool(v.Toggle) }},
		{map[string]string{"T_TOGGLE": ""}, func(v values) bool { return !bool(v.Toggle) }},
		{map[string]string{"T_SET": " a ,b,,"}, func(v values) bool {
			return maps.Equal(map[string]bool(v.Set), map[string]bool{"a": true, "b": true}) && v.Set.Has("a") && !v.Set.Has("c")
		}},
		{map[string]string{"T_SET": ""}, func(v values) bool { return len(v.Set) == 0 }},
		// Unset or empty keeps the zero value.
		{nil, func(v values) bool {
			return v.Duration == 0 && v.Count == 0 && !bool(v.Flag) && !bool(v.Toggle)
		}},
		{map[string]string{"T_DURATION": "", "T_COUNT": ""}, func(v values) bool { return v.Duration == 0 && v.Count == 0 }},
	} {
		v, err := parse(t, tc.env)
		if err != nil {
			t.Errorf("%v: %v", tc.env, err)
			continue
		}
		if !tc.check(v) {
			t.Errorf("%v: got %+v", tc.env, v)
		}
	}
}

func TestValueTypesErrorsNameTheVariableAndValue(t *testing.T) {
	for _, tc := range []struct {
		key, value, want string
	}{
		{"T_DURATION", "x", `T_DURATION "x": want a duration such as 2s or a number of seconds`},
		{"T_DURATION", "0", `T_DURATION "0": must be positive`},
		{"T_DURATION", "-1s", `T_DURATION "-1s": must be positive`},
		{"T_COUNT", "x", `T_COUNT "x": want a whole number`},
		{"T_COUNT", "0", `T_COUNT "0": must be positive`},
		{"T_COUNT", "-1", `T_COUNT "-1": must be positive`},
	} {
		_, err := parse(t, map[string]string{tc.key: tc.value})
		if err == nil || !strings.HasPrefix(err.Error(), tc.want) {
			t.Errorf("%s=%s: err = %v, want it to start with %q", tc.key, tc.value, err, tc.want)
		}
	}
}

func TestParseErrorEchoesTheProcessEnvironment(t *testing.T) {
	t.Setenv("T_COUNT", "0")
	var v values
	err := envx.Parse(&v)
	if err == nil || err.Error() != `T_COUNT "0": must be positive` {
		t.Errorf("err = %v, want T_COUNT \"0\": must be positive", err)
	}
}

func TestParseReportsEveryInvalidVariable(t *testing.T) {
	_, err := parse(t, map[string]string{"T_COUNT": "x", "T_DURATION": "0"})
	if err == nil || !strings.Contains(err.Error(), "T_COUNT") || !strings.Contains(err.Error(), "T_DURATION") {
		t.Errorf("err = %v, want both variables named", err)
	}
}
