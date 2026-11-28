package server_test

import (
	"strings"
	"testing"

	"github.com/yanang007/gocached/internal/server"
	"github.com/yanang007/gocached/protocol/gocache"
)

func TestConfigDefaults(t *testing.T) {
	t.Setenv("GOCACHED_DIR", t.TempDir())
	t.Setenv("GOCACHED_SHARE", "")
	t.Setenv("GOCACHED_SKIP_KINDS", "")
	t.Setenv("GOCACHED_ADDR", "")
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

func TestConfigNamesABadVariable(t *testing.T) {
	t.Setenv("GOCACHED_DIR", t.TempDir())
	t.Setenv("GOCACHED_SHARE", "")
	t.Setenv("GOCACHED_PUSH_INTERVAL", "0")
	_, err := server.ConfigFromEnv()
	if err == nil || !strings.Contains(err.Error(), "GOCACHED_PUSH_INTERVAL") {
		t.Errorf("err = %v, want one naming GOCACHED_PUSH_INTERVAL", err)
	}
}
