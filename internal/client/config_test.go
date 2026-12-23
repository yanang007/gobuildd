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

func TestConfigDefaultSkipCommands(t *testing.T) {
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_SKIP_COMMANDS", "")
	cfg, err := client.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		cmd  string
		skip bool
	}{
		{"go list ./...", true},
		{"go list -e -export=true -deps=true ./...", false},
		{"go list -compiled=true -export=false", false},
		{"go list -e -compiled=false -export=false", true},
		{"go build ./...", false},
	} {
		r, ok := cfg.SkipCommands.Select(tc.cmd)
		if ok != tc.skip {
			t.Errorf("skip %q = %t, want %t", tc.cmd, ok, tc.skip)
		}
		if ok && r.Raw != `^go list( |$)` {
			t.Errorf("skip %q rule = %q", tc.cmd, r.Raw)
		}
	}
}

func TestConfigDisablesSkipCommands(t *testing.T) {
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_SKIP_COMMANDS", "none")
	cfg, err := client.ConfigFromEnv()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := cfg.SkipCommands.Select("go list ./..."); ok {
		t.Error("disabled skip commands selected go list")
	}
}

func TestConfigRejectsABadSkipCommand(t *testing.T) {
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_SKIP_COMMANDS", "^go list,![bad")
	_, err := client.ConfigFromEnv()
	if err == nil || !strings.Contains(err.Error(), "GOBUILDD_SKIP_COMMANDS") || !strings.Contains(err.Error(), "![bad") {
		t.Errorf("err = %v, want one naming GOBUILDD_SKIP_COMMANDS and ![bad", err)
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

func TestUploadLimits(t *testing.T) {
	c := client.DefaultConfig()
	if c.SmallMax != 8<<20 || c.BatchBytes != 16<<20 {
		t.Fatalf("cutoff=%d, limit=%d", c.SmallMax, c.BatchBytes)
	}
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_UPLOAD_SMALL_MAX", "17")
	t.Setenv("GOBUILDD_UPLOAD_BATCH_BYTES", "29")
	cfg, err := client.ConfigFromEnv()
	if err != nil || cfg.SmallMax != 17 || cfg.BatchBytes != 29 {
		t.Fatalf("custom limits: %d %d %v", cfg.SmallMax, cfg.BatchBytes, err)
	}
}
