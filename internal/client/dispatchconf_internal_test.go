package client

import (
	"strings"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/internal/conf"
	"github.com/yanang007/gobuildd/internal/dispatch"
)

func TestLoadDispatchDecodesPackages(t *testing.T) {
	cfg, ok, err := loadDispatch([]string{dispatch.PackagesEnv + "= !^example/skip$, ^example/"})
	if err != nil || !ok {
		t.Fatalf("ok = %t, err = %v", ok, err)
	}
	for pkg, want := range map[string]bool{
		"example/skip":  false,
		"example/build": true,
		"other/x":       false,
	} {
		if _, got := cfg.Packages.Select(pkg); got != want {
			t.Errorf("selected(%q) = %t, want %t", pkg, got, want)
		}
	}
	if cfg.QueueTimeout != 0 {
		t.Errorf("QueueTimeout = %v, want disabled by default", cfg.QueueTimeout)
	}
	if time.Duration(cfg.Timeout) != dispatch.DefaultTimeout {
		t.Errorf("Timeout = %v, want default %v", time.Duration(cfg.Timeout), dispatch.DefaultTimeout)
	}
}

func TestLoadDispatchReadsSettings(t *testing.T) {
	cfg, ok, err := loadDispatch([]string{
		dispatch.PackagesEnv + "=^example/",
		"GOBUILDD_URL=http://cache",
		"GOBUILDD_TOKEN=secret",
		"GOBUILDD_DISPATCH_TIMEOUT=30s",
		"GOBUILDD_DISPATCH_QUEUE_TIMEOUT=0.5",
		"GOBUILDD_EXEC_DEBUG_RECORD=/tmp/rec",
	})
	if err != nil || !ok {
		t.Fatalf("ok = %t, err = %v", ok, err)
	}
	if got := cfg.ExecutorURL(); got != "http://cache" {
		t.Errorf("ExecutorURL() = %q, want the GOBUILDD_URL fallback", got)
	}
	if time.Duration(cfg.QueueTimeout) != 500*time.Millisecond {
		t.Errorf("QueueTimeout = %v, want 500ms", cfg.QueueTimeout)
	}
	if cfg.Token != "secret" || time.Duration(cfg.Timeout) != 30*time.Second || cfg.RecordDir != "/tmp/rec" {
		t.Errorf("cfg = %+v", cfg)
	}
}

func TestLoadDispatchDisabled(t *testing.T) {
	for _, v := range []string{"", " ", "none", " , "} {
		env := []string{dispatch.PackagesEnv + "=" + v, "GOBUILDD_DISPATCH_TIMEOUT=invalid"}
		if _, ok, err := loadDispatch(env); ok || err != nil {
			t.Errorf("packages %q: ok = %t, err = %v", v, ok, err)
		}
	}
}

// TestDispatchOnAgreesWithTheRuleParser checks that the raw switch is off
// exactly when GOBUILDD_DISPATCH_PACKAGES decodes to no rules.
func TestDispatchOnAgreesWithTheRuleParser(t *testing.T) {
	for _, v := range []string{"", " ", "none", " none ", " , ", ",,", "\t,\n", "^a$", "none,", " , ^a", "!^a$"} {
		var rs conf.Rules[struct{}]
		if err := rs.UnmarshalText([]byte(v)); err != nil {
			t.Fatalf("%q: %v", v, err)
		}
		if got, want := dispatchOn([]string{dispatch.PackagesEnv + "=" + v}), len(rs) > 0; got != want {
			t.Errorf("dispatchOn(%q) = %t, want %t", v, got, want)
		}
	}
	if dispatchOn(nil) {
		t.Error("dispatchOn with the variable unset = true")
	}
}

func TestLoadDispatchRejectsABadPackageRule(t *testing.T) {
	_, _, err := loadDispatch([]string{dispatch.PackagesEnv + "=^example/,![bad"})
	if err == nil || !strings.Contains(err.Error(), dispatch.PackagesEnv) || !strings.Contains(err.Error(), "![bad") {
		t.Errorf("err = %v, want one naming %s and ![bad", err, dispatch.PackagesEnv)
	}
}

func TestLoadDispatchRejectsABadSettingWhenOn(t *testing.T) {
	for _, kv := range []string{"GOBUILDD_DISPATCH_QUEUE_TIMEOUT=0", "GOBUILDD_DISPATCH_TIMEOUT=invalid", "GOBUILDD_NODE_TAG=bad tag"} {
		name, _, _ := strings.Cut(kv, "=")
		_, _, err := loadDispatch([]string{dispatch.PackagesEnv + "=^example/", kv})
		if err == nil || !strings.Contains(err.Error(), name) {
			t.Errorf("%s: err = %v, want one naming %s", kv, err, name)
		}
	}
}
