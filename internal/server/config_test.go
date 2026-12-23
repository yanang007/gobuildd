package server_test

import (
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/executor/execserver"
	"github.com/yanang007/gobuildd/internal/server"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

func TestConfigDefaults(t *testing.T) {
	if got := server.DefaultConfig().BatchBytes; got != 16<<20 {
		t.Errorf("batch limit = %d, want 16 MiB", got)
	}
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_SKIP_KINDS", "")
	t.Setenv("GOBUILDD_ADDR", "")
	cfg, err := server.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if got := gocache.Set(cfg.SkipKinds).String(); got != "index" {
		t.Errorf("default skip kinds = %s, want index", got)
	}
	if cfg.Addr != ":8080" {
		t.Errorf("default addr = %q, want :8080", cfg.Addr)
	}
}

func TestConfigDecodesExecDemand(t *testing.T) {
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_EXEC_DEMAND", `!^example\.com/local$=>cpu=99;^example\.com/big$=>cpu=8,mem=32;^example\.com/=>cpu=2`)
	cfg, err := server.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	d := execserver.NewDemand(cfg.ExecDemand, execserver.Resources{"cpu": 1, "mem": 1})
	for pkg, want := range map[string]string{
		"example.com/local": "cpu=1,mem=1",
		"example.com/big":   "cpu=8,mem=32",
		"example.com/small": "cpu=2",
		"other.org/x":       "cpu=1,mem=1",
	} {
		if got := d.For(pkg).String(); got != want {
			t.Errorf("For(%q) = %s, want %s", pkg, got, want)
		}
	}
}

func TestConfigRejectsABadExecDemand(t *testing.T) {
	for _, v := range []string{`^a$=>cpu=x`, `![bad=>cpu=1`, `^a$`} {
		t.Setenv("GOBUILDD_DIR", t.TempDir())
		t.Setenv("GOBUILDD_SHARE", "")
		t.Setenv("GOBUILDD_EXEC_DEMAND", v)
		_, err := server.ConfigFromEnv()
		if err == nil || !strings.Contains(err.Error(), "GOBUILDD_EXEC_DEMAND") {
			t.Errorf("GOBUILDD_EXEC_DEMAND=%q: err = %v, want one naming the variable", v, err)
		}
	}
}

func TestConfigNamesABadVariable(t *testing.T) {
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_PUSH_INTERVAL", "0")
	_, err := server.ConfigFromEnv()
	if err == nil || !strings.Contains(err.Error(), "GOBUILDD_PUSH_INTERVAL") {
		t.Errorf("err = %v, want one naming GOBUILDD_PUSH_INTERVAL", err)
	}
}
