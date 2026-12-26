package server_test

import (
	"context"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yanang007/gobuildd/internal/server"
)

func TestRunUntilCancelled(t *testing.T) {
	t.Setenv("GOBUILDD_DIR", t.TempDir())
	t.Setenv("GOBUILDD_ADDR", "127.0.0.1:0")
	t.Setenv("GOBUILDD_SHARE", "0")
	t.Setenv("GOBUILDD_EXEC", "0")
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	ready := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() { done <- server.Run(ctx, func(a net.Addr) { ready <- a }) }()
	select {
	case addr := <-ready:
		req, _ := http.NewRequestWithContext(ctx, "GET", "http://"+addr.String()+"/healthz", nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal(resp.Status)
		}
	case err := <-done:
		t.Fatalf("startup failed: %v", err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("stop timed out")
	}
	t.Setenv("GOBUILDD_ADDR", "invalid")
	if err := server.Run(t.Context(), func(net.Addr) { t.Error("unexpected ready") }); err == nil {
		t.Fatal("expected startup failure")
	}
}

func TestServerRefusesToEvictOrCleanCacheDirectories(t *testing.T) {
	for _, name := range []string{"host is scratch", "scratch links to host", "host under actions", "actions links above host", "scratch links below actions", "siblings"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			host := filepath.Join(dir, "cache", "host")
			actions := filepath.Join(dir, "actions")
			scratch := filepath.Join(dir, "cas")
			link := func(target, path string) {
				t.Helper()
				if err := os.MkdirAll(target, 0o777); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Skip(err)
				}
			}
			protected := host
			switch name {
			case "host is scratch":
				host, protected = scratch, scratch
			case "scratch links to host":
				link(host, scratch)
			case "host under actions":
				host = filepath.Join(actions, "nested", "host")
				protected = host
			case "actions links above host":
				link(filepath.Dir(host), actions)
			case "scratch links below actions":
				protected = filepath.Join(actions, "nested", "scratch")
				link(protected, scratch)
			}
			if err := os.MkdirAll(protected, 0o777); err != nil {
				t.Fatal(err)
			}
			marker := filepath.Join(protected, "marker")
			if err := os.WriteFile(marker, []byte("keep"), 0o666); err != nil {
				t.Fatal(err)
			}
			t.Setenv("GOBUILDD_DIR", host)
			t.Setenv("GOBUILDD_ADDR", "127.0.0.1:0")
			t.Setenv("GOBUILDD_SHARE", "0")
			t.Setenv("GOBUILDD_EXEC", "1")
			t.Setenv("GOBUILDD_EXEC_DIR", dir)
			t.Setenv("GOBUILDD_EXEC_DEFAULT_GOROOTS", "0")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			err := server.Run(ctx, func(net.Addr) { cancel() })
			if name == "siblings" {
				if err != nil {
					t.Fatalf("ordinary startup: %v", err)
				}
			} else if err == nil || !strings.Contains(err.Error(), "GOBUILDD_EXEC_DIR") {
				t.Errorf("expected cache directory collision, got %v", err)
			}
			if got, err := os.ReadFile(marker); err != nil || string(got) != "keep" {
				t.Fatalf("cache marker changed: %q, %v", got, err)
			}
		})
	}
}
