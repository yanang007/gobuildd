package server_test

import (
	"context"
	"github.com/yanang007/gobuildd/internal/server"
	"net"
	"net/http"
	"testing"
	"time"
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
