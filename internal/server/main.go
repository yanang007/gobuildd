package server

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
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
	var h http.Handler = New(chain.New(cache), WithToken(cfg.Token), WithSkipKinds(gocache.Set(cfg.SkipKinds)),
		WithBatchLimits(int(cfg.BatchItems), int64(cfg.BatchBytes)))
	if cfg.Exec {
		eh, err := newExecutor(cfg, cache)
		if err != nil {
			return err
		}
		mux := http.NewServeMux()
		mux.Handle("/exec/", eh)
		mux.Handle("/", h)
		h = mux
	}
	return serveWithMetrics(ln, m, h)
}

// newExecutor builds the executor handler: blobs from the host GOCACHE and a
// scratch CAS, and the compile of each configured GOROOT.
func newExecutor(cfg Config, host *disk.Cache) (http.Handler, error) {
	dir := cfg.ExecDir
	if dir == "" {
		dir = filepath.Join(filepath.Dir(host.Dir()), "gobuildd-exec")
	}
	cas, err := executor.OpenCAS(filepath.Join(dir, "cas"))
	if err != nil {
		return nil, err
	}
	actions := filepath.Join(dir, "actions")
	if err := os.MkdirAll(actions, 0o777); err != nil {
		return nil, err
	}
	tools := execserver.NewToolchains()
	for _, root := range cfg.ExecGoroots {
		root = strings.TrimSpace(root)
		if root == "" {
			continue
		}
		compile := filepath.Join(root, "pkg", "tool", runtime.GOOS+"_"+runtime.GOARCH, "compile")
		if runtime.GOOS == "windows" {
			compile += ".exe"
		}
		if err := tools.Register(compile); err != nil {
			return nil, fmt.Errorf("GOBUILDD_EXEC_GOROOTS: %w", err)
		}
	}
	for version, path := range tools.Keys() {
		log.Printf("gobuildd-server: executor toolchain %s: %s", version, path)
	}
	if tools.Len() == 0 {
		log.Printf("gobuildd-server: WARNING: executor has no toolchains; set GOBUILDD_EXEC_GOROOTS")
	}
	blobs := execserver.NewBlobs(host, cas)
	runner := execserver.NewRunner(blobs, tools, execserver.RunnerOptions{Root: actions, MaxOutputInline: 1 << 20})
	log.Printf("gobuildd-server: executor on, scratch %s", dir)
	return execserver.NewHandler(runner, blobs, cfg.Token), nil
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
