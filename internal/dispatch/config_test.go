package dispatch

import (
	"testing"
	"time"
)

func TestDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()
	if time.Duration(cfg.Timeout) != DefaultTimeout {
		t.Errorf("Timeout = %v, want %v", time.Duration(cfg.Timeout), DefaultTimeout)
	}
	if cfg.On() {
		t.Error("On() = true with no package rules")
	}
}

func TestExecutorURLFallsBackToURL(t *testing.T) {
	for _, tc := range []struct{ exec, url, want string }{
		{"", "", ""},
		{"", "http://cache", "http://cache"},
		{"http://exec", "http://cache", "http://exec"},
		{"http://exec", "", "http://exec"},
	} {
		cfg := Config{ExecURL: tc.exec, URL: tc.url}
		if got := cfg.ExecutorURL(); got != tc.want {
			t.Errorf("ExecutorURL(exec=%q, url=%q) = %q, want %q", tc.exec, tc.url, got, tc.want)
		}
	}
}
