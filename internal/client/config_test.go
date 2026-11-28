package client_test

import (
	"strings"
	"testing"

	"github.com/yanang007/gocached/internal/client"
	"github.com/yanang007/gocached/protocol/gocache"
)

func TestConfigSkipsIndexByDefault(t *testing.T) {
	t.Setenv("GOCACHED_DIR", t.TempDir())
	t.Setenv("GOCACHED_SHARE", "")
	t.Setenv("GOCACHED_SKIP_KINDS", "")
	cfg, err := client.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if got := gocache.Set(cfg.SkipKinds).String(); got != "index" {
		t.Errorf("default skip kinds = %s, want index", got)
	}
}

func TestConfigNamesABadVariable(t *testing.T) {
	t.Setenv("GOCACHED_DIR", t.TempDir())
	t.Setenv("GOCACHED_SHARE", "")
	t.Setenv("GOCACHED_UPLOAD_BATCH_BYTES", "4MiB")
	_, err := client.ConfigFromEnv()
	if err == nil || !strings.Contains(err.Error(), "GOCACHED_UPLOAD_BATCH_BYTES") {
		t.Errorf("err = %v, want one naming GOCACHED_UPLOAD_BATCH_BYTES", err)
	}
}
