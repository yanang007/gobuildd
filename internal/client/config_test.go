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
		command  string
		matches  bool
		negative bool
	}{
		{"go list ./...", true, false},
		{"go list -e -export=true -deps=true ./...", true, true},
		{"go list -compiled=true -export=false", true, true},
		{"go list -e -compiled=false -export=false", true, false},
		{"go build ./...", false, false},
	} {
		i, ok := cfg.SkipCommands.Match(tc.command)
		if ok != tc.matches || ok && cfg.SkipCommands[i].Neg != tc.negative {
			t.Errorf("skip commands for %q: index %d, match %t", tc.command, i, ok)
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
	if _, ok := cfg.SkipCommands.Match("go list ./..."); ok {
		t.Error("disabled skip commands matched go list")
	}
}

func TestConfigRejectsABadSkipCommand(t *testing.T) {
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_SHARE", "")
	t.Setenv("GOBUILDD_SKIP_COMMANDS", "^go list,![bad")
	_, err := client.ConfigFromEnv()
	if err == nil || !strings.Contains(err.Error(), "GOBUILDD_SKIP_COMMANDS") || !strings.Contains(err.Error(), "![bad") {
		t.Errorf("err = %v, want GOBUILDD_SKIP_COMMANDS and ![bad", err)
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
