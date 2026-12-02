package dispatch

import (
	"strings"
	"testing"
)

func TestConfigFromEnvDecodesPackages(t *testing.T) {
	cfg, ok, err := ConfigFromEnv([]string{PackagesEnv + "= !^example/skip$, ^example/"})
	if err != nil || !ok {
		t.Fatalf("ok = %t, err = %v", ok, err)
	}
	d := &Dispatcher{cfg: cfg}
	for pkg, want := range map[string]bool{
		"example/skip":  false,
		"example/build": true,
		"other/x":       false,
	} {
		if got := d.selected(pkg); got != want {
			t.Errorf("selected(%q) = %t, want %t", pkg, got, want)
		}
	}
}

func TestConfigFromEnvDisabled(t *testing.T) {
	for _, v := range []string{"", " ", "none", " , "} {
		env := []string{PackagesEnv + "=" + v, "GOBUILDD_DISPATCH_TIMEOUT=invalid"}
		if _, ok, err := ConfigFromEnv(env); ok || err != nil {
			t.Errorf("packages %q: ok = %t, err = %v", v, ok, err)
		}
	}
}

func TestConfigFromEnvRejectsABadPackageRule(t *testing.T) {
	_, _, err := ConfigFromEnv([]string{PackagesEnv + "=^example/,![bad"})
	if err == nil || !strings.Contains(err.Error(), PackagesEnv) || !strings.Contains(err.Error(), "![bad") {
		t.Errorf("err = %v, want one naming %s and ![bad", err, PackagesEnv)
	}
}
