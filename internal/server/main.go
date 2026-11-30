package server

import (
	"context"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// Main reads Config from the environment and serves the cache until
// SIGINT or SIGTERM.
func Main() error {
	cfg, err := ConfigFromEnv()
	if err != nil {
		return err
	}
	m, err := cfg.metrics()
	if err != nil {
		return err
	}
	cache, err := disk.New(cfg.Dir)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	if cfg.Token == "" {
		log.Printf("gobuildd-server: WARNING: GOBUILDD_TOKEN is not set; /cache/* accepts unauthenticated reads and writes")
	}
	log.Printf("gobuildd-server: serving %s, refusing kinds %s, listening on http://%s", cache.Dir(), gocache.Set(cfg.SkipKinds), ln.Addr())
	return serveWithMetrics(ln, m, New(chain.New(cache), WithToken(cfg.Token), WithSkipKinds(gocache.Set(cfg.SkipKinds)),
		WithBatchLimits(int(cfg.BatchItems), int64(cfg.BatchBytes))))
}

// serveWithMetrics serves cache on ln wrapped with /healthz and metrics per
// cfg. On SIGINT/SIGTERM it shuts the server down and performs the final
// metrics push before returning.
func serveWithMetrics(ln net.Listener, cfg MetricsConfig, cache http.Handler) error {
	h, stopMetrics := StartMetrics(cfg, cache)
	defer stopMetrics()

	srv := &http.Server{Handler: h}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	log.Printf("gobuildd-server: shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutCtx)
}
