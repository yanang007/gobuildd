//go:build linux || darwin || windows

package e2e_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/joho/godotenv"
	"github.com/kardianos/service"

	"github.com/yanang007/gobuildd/cache/remote"
	"github.com/yanang007/gobuildd/internal/legacycache"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// This test owns the machine-wide service name. Never run in parallel.
func TestServiceLifecycle(t *testing.T) {
	if os.Getenv("GOBUILDD_E2E_SERVICE") != "1" {
		t.Skip("requires GOBUILDD_E2E_SERVICE=1 on a disposable machine")
	}
	dir := t.TempDir()
	config := filepath.Join(dir, "service settings.env")
	bin, flags, cacheDir := serviceFixture(t, dir)
	run := func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		cmd := serviceCommand(ctx, bin, args...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := run(args...)
		if err != nil {
			t.Fatalf("service %v: %v\n%s", args, err, out)
		}
		return out
	}
	absent := func() bool {
		out, err := run("status")
		return err != nil && strings.Contains(out, service.ErrNotInstalled.Error())
	}
	if !absent() {
		t.Fatal("cannot confirm gobuildd-server is absent; refusing to install")
	}
	install := append([]string{"install", "--env-file", config}, flags...)
	out := must(install...)
	if !strings.Contains(out, config) {
		t.Fatalf("expected a new registration for %s: %s", config, out)
	}
	installed := true
	t.Cleanup(func() {
		if t.Failed() {
			serviceDiagnostics(t)
		}
		if installed {
			if out, err := run("uninstall"); err != nil {
				t.Errorf("cleanup: %v: %s", err, out)
			}
		}
	})
	values, err := godotenv.Read(config)
	if err != nil || values["GOBUILDD_ADDR"] != "127.0.0.1:8080" {
		t.Fatalf("expected a new loopback configuration: %v", err)
	}
	configure := func() string {
		t.Helper()
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := ln.Addr().String()
		ln.Close()
		// Rewrite in place to retain the installed file permissions.
		data := fmt.Sprintf("GOBUILDD_ADDR=%s\nGOBUILDD_DIR='%s'\n", addr, cacheDir)
		if err := os.WriteFile(config, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return addr
	}
	first := configure()
	must(append(install, "--start")...)
	waitListener(t, first, true)
	must("status")

	client := &http.Client{Timeout: 5 * time.Second}
	const payload = "service cache probe"
	id := sha256.Sum256([]byte("service action"))
	sum := sha256.Sum256([]byte(payload))
	item := cache.PutItem{ActionID: id[:], Object: cache.Object{OutputID: sum[:], Size: int64(len(payload)), Kind: gocache.Other},
		Open: func() (io.ReadCloser, error) { return io.NopCloser(strings.NewReader(payload)), nil }}
	errs, err := remote.New("http://"+first, client).Put(t.Context(), []cache.PutItem{item})
	if err != nil || len(errs) != 1 || errs[0] != nil {
		t.Fatalf("cache write: %v %v", err, errs)
	}
	second := configure()
	must("restart")
	waitListener(t, first, false)
	waitListener(t, second, true)
	results, err := remote.New("http://"+second, client).Get(t.Context(), [][]byte{id[:]})
	if err != nil || len(results) != 1 || results[0].Err != nil {
		t.Fatalf("cache read after restart: %v %v", err, results)
	}
	body, err := io.ReadAll(results[0].Body)
	results[0].Close()
	if err != nil || string(body) != payload {
		t.Fatalf("cache body: %q, %v", body, err)
	}

	must("stop")
	waitListener(t, second, false)
	if out, err := run("status"); err == nil || !strings.Contains(out, "has stopped") {
		t.Fatalf("stopped status: %q %v", out, err)
	}
	must("start")
	waitListener(t, second, true)
	must("uninstall")
	installed = false
	waitListener(t, second, false)
	if !absent() {
		t.Fatal("service still registered")
	}
	values, err = godotenv.Read(config)
	if err != nil || values["GOBUILDD_ADDR"] != second {
		t.Fatalf("lost configuration: %v", err)
	}
	cacheOnDisk, err := gocache.Open(cacheDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := cacheOnDisk.Lookup(id[:]); err != nil {
		t.Fatalf("lost cache after uninstall: %v", err)
	}
}

func waitListener(t *testing.T, addr string, up bool) {
	t.Helper()
	client := &http.Client{Timeout: time.Second, Transport: &http.Transport{DisableKeepAlives: true}}
	deadline := time.Now().Add(45 * time.Second)
	for {
		resp, err := client.Get("http://" + addr + "/healthz")
		if err == nil {
			resp.Body.Close()
			if up && resp.StatusCode == http.StatusOK {
				return
			}
		} else if !up {
			conn, dialErr := net.DialTimeout("tcp", addr, time.Second)
			if dialErr != nil {
				return
			}
			conn.Close()
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s up=%v: %v", addr, up, err)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func diagnostic(t *testing.T, command string, args ...string) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, command, args...).CombinedOutput()
	t.Logf("%s %v: %v\n%s", command, args, err, out)
}
