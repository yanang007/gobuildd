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

	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/trace"

	"github.com/yanang007/gobuildd/cache/chain"
	"github.com/yanang007/gobuildd/cache/disk"
	"github.com/yanang007/gobuildd/executor"
	"github.com/yanang007/gobuildd/executor/execserver"
	legacydisk "github.com/yanang007/gobuildd/internal/legacycache/disk"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// Main reads Config from the environment and serves the cache until
// SIGINT or SIGTERM.
func Main() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return Run(ctx, nil)
}

// Run calls ready after successful initialization and drains HTTP, metrics
// and tracing on cancellation. A nil callback is valid for foreground use.
func Run(ctx context.Context, ready func(net.Addr)) error {
	cfg, err := ConfigFromEnv()
	if err != nil {
		return err
	}
	m, err := cfg.metrics()
	if err != nil {
		return err
	}
	// Created before listening, so a bad OTEL_* setting fails at startup.
	// The deferred flush runs after serveWithMetrics has shut the HTTP
	// server down, and on every error return.
	tp, shutdownTracing, err := newTracerProvider(context.Background())
	if err != nil {
		return err
	}
	defer flushTracing(shutdownTracing)
	cache, err := disk.New(cfg.Dir)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", cfg.Addr)
	if err != nil {
		return err
	}
	defer ln.Close()
	if cfg.Token == "" {
		log.Printf("gobuildd-server: WARNING: GOBUILDD_TOKEN is not set; /cache/* accepts unauthenticated reads and writes")
	}
	var h http.Handler = New(chain.New(cache), WithToken(cfg.Token), WithSkipKinds(gocache.Set(cfg.SkipKinds)),
		WithBatchLimits(int(cfg.BatchItems), int64(cfg.BatchBytes)))
	var extra []prometheus.Collector
	if cfg.Exec {
		eh, em, err := newExecutor(cfg, cache, tp)
		if err != nil {
			return err
		}
		extra = em.collectors()
		mux := http.NewServeMux()
		mux.Handle("/exec/", eh)
		mux.Handle("/", h)
		h = mux
	}
	// Only the cache and executor routes can get request spans, those
	// GOBUILDD_SERVER_TRACE_SKIP does not skip; /healthz and /metrics are
	// added outside by StartMetrics and are never traced.
	h = instrument(tp, cfg.TraceSkip.Skip(), h)
	log.Printf("gobuildd-server: serving %s, refusing kinds %s, listening on http://%s", cache.Dir(), gocache.Set(cfg.SkipKinds), ln.Addr())
	if ready != nil {
		ready(ln.Addr())
	}
	return serveWithMetrics(ctx, ln, m, h, extra...)
}

// newExecutor builds the executor handler: blobs from the host GOCACHE and a
// size-capped scratch CAS, and the toolchains found under the GOROOT globs.
// Each compile runs through the interceptor chain the client uses, tracing then rusage
// then Exec, recorded through tp: its span is a child of the request span,
// with the client tool span's name and attributes plus CPU and peak memory.
// Neither interceptor writes to the compile's stdout or stderr, which go back
// to the client.
func newExecutor(cfg Config, host *disk.Backend, tp trace.TracerProvider) (http.Handler, *execMetrics, error) {
	dir := cfg.ExecDir
	if dir == "" {
		dir = filepath.Join(filepath.Dir(host.Dir()), "gobuildd-exec")
	}
	cas, err := executor.OpenCASLimit(filepath.Join(dir, "cas"), int64(cfg.ExecCASBytes))
	if err != nil {
		return nil, nil, err
	}
	actions := filepath.Join(dir, "actions")
	if err := os.MkdirAll(actions, 0o777); err != nil {
		return nil, nil, err
	}
	if n, err := execserver.CleanActions(actions); err != nil {
		return nil, nil, fmt.Errorf("clean %s: %w", actions, err)
	} else if n > 0 {
		log.Printf("gobuildd-server: executor: removed %d leftover action directories", n)
	}

	var patterns []string
	if cfg.ExecDefaultGoroots {
		patterns = execserver.DefaultPatterns(cfg.exec.layout)
	}
	for _, p := range cfg.ExecGoroots {
		if p = strings.TrimSpace(p); p != "" {
			patterns = append(patterns, p)
		}
	}
	found, errs := execserver.Discover(patterns, runtime.GOOS, runtime.GOARCH, execserver.ProbeCompile)
	for _, err := range errs {
		log.Printf("gobuildd-server: executor: %v", err)
	}
	tools := execserver.NewToolchains()
	for _, f := range found {
		if err := tools.Add(f.Version, f.Compile); err != nil {
			return nil, nil, err
		}
		log.Printf("gobuildd-server: executor toolchain %s: %s", f.Version, f.Compile)
	}
	if tools.Len() == 0 {
		log.Printf("gobuildd-server: WARNING: executor found no toolchains; install Go or set GOBUILDD_EXEC_GOROOTS")
	}
	adm, demand := execserver.NewAdmission(cfg.exec.capacity), cfg.exec.demand
	log.Printf("gobuildd-server: executor capacity %s", adm.Capacity())
	blobs, err := execserver.NewBlobs(&legacydisk.Cache{Backend: host}, cas)
	if err != nil {
		return nil, nil, err
	}
	runner := execserver.NewRunner(blobs, tools, execserver.RunnerOptions{
		Root: actions, MaxOutputInline: 1 << 20, Admission: adm, Demand: demand,
		Handler:        execserver.CompileHandler(tp),
		TracerProvider: tp,
	})
	log.Printf("gobuildd-server: executor on, scratch %s (cap %d bytes)", dir, int64(cfg.ExecCASBytes))
	em := newExecMetrics(adm)
	skipArchives := gocache.Set(cfg.SkipKinds).Has(gocache.Archive)
	return execserver.NewHandler(runner, blobs, cfg.Token, execserver.WithObserver(em), execserver.WithSkipArchives(skipArchives)), em, nil
}

// serveWithMetrics serves cache on ln wrapped with /healthz and metrics per
// cfg. On cancellation it shuts the server down and performs the final
// metrics push before returning.
func serveWithMetrics(ctx context.Context, ln net.Listener, cfg MetricsConfig, cache http.Handler, extra ...prometheus.Collector) error {
	h, stopMetrics := StartMetrics(cfg, cache, extra...)
	defer stopMetrics()

	srv := &http.Server{Handler: h}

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
