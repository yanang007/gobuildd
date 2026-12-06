package server

import (
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestTraceSkipDefaultIsCache(t *testing.T) {
	f, ok := reflect.TypeOf(Config{}).FieldByName("TraceSkip")
	if !ok {
		t.Fatal("Config has no TraceSkip field")
	}
	if got := f.Tag.Get("env"); got != traceSkipVar {
		t.Errorf("env tag = %q; want %q", got, traceSkipVar)
	}
	if got := f.Tag.Get("envDefault"); got != "cache" {
		t.Errorf("envDefault = %q; want %q", got, "cache")
	}
}

func TestTraceSkipParse(t *testing.T) {
	for _, tc := range []struct {
		value       string
		cache, exec bool
	}{
		{"cache", true, false},
		{"none", false, false},
		{"", false, false},
		{"exec", false, true},
		{"cache,exec", true, true},
		{" cache , ", true, false},
		{" none ", false, false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			var s TraceSkip
			if err := s.UnmarshalText([]byte(tc.value)); err != nil {
				t.Fatalf("UnmarshalText(%q) = %v", tc.value, err)
			}
			skip := s.Skip()
			if got := skip(httptest.NewRequest("POST", "/cache/batch-get", nil)); got != tc.cache {
				t.Errorf("skip /cache/batch-get = %v; want %v", got, tc.cache)
			}
			if got := skip(httptest.NewRequest("GET", "/exec/status", nil)); got != tc.exec {
				t.Errorf("skip /exec/status = %v; want %v", got, tc.exec)
			}
			if skip(httptest.NewRequest("GET", "/nope", nil)) {
				t.Error("skip /nope = true; want false")
			}
		})
	}
}

func TestTraceSkipPrefixIsExact(t *testing.T) {
	var s TraceSkip
	if err := s.UnmarshalText([]byte("cache,exec")); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/cache", "/cachex/batch", "/exec", "/executor/x"} {
		if s.Skip()(httptest.NewRequest("GET", path, nil)) {
			t.Errorf("skip %s = true; want false", path)
		}
	}
}

func TestTraceSkipParseErrors(t *testing.T) {
	for _, tc := range []struct {
		value string
		want  []string
	}{
		{"none,cache", []string{traceSkipVar, "none"}},
		{"bogus", []string{traceSkipVar, `"bogus"`, "cache", "exec", "none"}},
		{"Cache", []string{traceSkipVar, `"Cache"`}},
	} {
		t.Run(tc.value, func(t *testing.T) {
			var s TraceSkip
			err := s.UnmarshalText([]byte(tc.value))
			if err == nil {
				t.Fatalf("UnmarshalText(%q) = nil; want an error", tc.value)
			}
			for _, w := range tc.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q does not mention %q", err, w)
				}
			}
		})
	}
}

// A set but empty GOBUILDD_SERVER_TRACE_SKIP keeps the default, as conf.Parse
// does for every variable: cache is skipped and exec is traced.
func TestConfigFromEnvEmptyTraceSkipKeepsTheDefault(t *testing.T) {
	t.Setenv(traceSkipVar, "")
	cfg, err := ConfigFromEnv()
	if err != nil {
		t.Fatalf("ConfigFromEnv = %v", err)
	}
	skip := cfg.TraceSkip.Skip()
	if !skip(httptest.NewRequest("POST", "/cache/batch-get", nil)) {
		t.Error("skip /cache/batch-get = false; want true (default cache)")
	}
	if skip(httptest.NewRequest("GET", "/exec/status", nil)) {
		t.Error("skip /exec/status = true; want false")
	}
}

func TestConfigFromEnvRejectsABadTraceSkip(t *testing.T) {
	t.Setenv(traceSkipVar, "bogus")
	_, err := ConfigFromEnv()
	if err == nil || !strings.Contains(err.Error(), traceSkipVar) {
		t.Errorf("ConfigFromEnv = %v; want an error naming %s", err, traceSkipVar)
	}
}
