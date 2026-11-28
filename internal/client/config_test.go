package client_test

import (
	"strings"
	"testing"

	"github.com/yanang007/gobuildd/internal/client"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

func TestConfigSkipsIndexByDefault(t *testing.T) {
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_SKIP_KINDS", "")
	cfg, err := client.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if got := gocache.Set(cfg.SkipKinds).String(); got != "index" {
		t.Errorf("default skip kinds = %s, want index", got)
	}
}

func TestConfigRejectsABadSkipCommand(t *testing.T) {
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_SKIP_COMMANDS", "[bad")
	_, err := client.ConfigFromEnv()
	if err == nil || !strings.Contains(err.Error(), "GOBUILDD_SKIP_COMMANDS") {
		t.Errorf("err = %v, want one naming GOBUILDD_SKIP_COMMANDS", err)
	}
}

func TestConfigNamesABadVariable(t *testing.T) {
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_UPLOAD_BATCH_BYTES", "4MiB")
	_, err := client.ConfigFromEnv()
	if err == nil || !strings.Contains(err.Error(), "GOBUILDD_UPLOAD_BATCH_BYTES") {
		t.Errorf("err = %v, want one naming GOBUILDD_UPLOAD_BATCH_BYTES", err)
	}
}
