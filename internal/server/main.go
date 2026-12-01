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
	var h http.Handler = New(chain.New(cache), WithToken(cfg.Token), WithSkipKinds(gocache.Set(cfg.SkipKinds)),
		WithBatchLimits(int(cfg.BatchItems), int64(cfg.BatchBytes)))
	var extra []prometheus.Collector
	if cfg.Exec {
		tracer, stopTracing := StartExecTracing()
		defer stopTracing()
		eh, em, err := newExecutor(cfg, cache, tracer)
		if err != nil {
			return err
		}
		extra = em.collectors()
		mux := http.NewServeMux()
		mux.Handle("/exec/", eh)
		mux.Handle("/", h)
		h = mux
	}
	log.Printf("gobuildd-server: serving %s, refusing kinds %s, listening on http://%s", cache.Dir(), gocache.Set(cfg.SkipKinds), ln.Addr())
	return serveWithMetrics(ln, m, h, extra...)
}

// newExecutor builds the executor handler: blobs from the host GOCACHE and a
// size-capped scratch CAS, and the toolchains found under the GOROOT globs.
func newExecutor(cfg Config, host *disk.Cache, tracer trace.Tracer) (http.Handler, *execMetrics, error) {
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
		patterns = execserver.DefaultPatterns(hostLayout())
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
	adm, demand, err := execAdmission(cfg)
	if err != nil {
		return nil, nil, err
	}
	log.Printf("gobuildd-server: executor capacity %s", adm.Capacity())
	blobs := execserver.NewBlobs(host, cas)
	runner := execserver.NewRunner(blobs, tools, execserver.RunnerOptions{
		Root: actions, MaxOutputInline: 1 << 20, Admission: adm, Demand: demand,
	})
	log.Printf("gobuildd-server: executor on, scratch %s (cap %d bytes)", dir, int64(cfg.ExecCASBytes))
	em := newExecMetrics(adm)
	return execserver.NewHandler(runner, blobs, cfg.Token, execserver.WithObserver(em), execserver.WithTracer(tracer)), em, nil
}

// execAdmission parses the capacity and demand settings. Every demand must
// name only dimensions of the capacity.
func execAdmission(cfg Config) (*execserver.Admission, *execserver.Demand, error) {
	capSpec := cfg.ExecResources
	if strings.TrimSpace(capSpec) == "" {
		capSpec = fmt.Sprintf("cpu=%d", runtime.NumCPU())
	}
	capacity, err := execserver.ParseResources(capSpec)
	if err != nil || len(capacity) == 0 {
		return nil, nil, fmt.Errorf("GOBUILDD_EXEC_RESOURCES: %v", orEmpty(err))
	}
	def := execserver.Resources{}
	if strings.TrimSpace(cfg.ExecDefaultDemand) == "" {
		for k := range capacity {
			def[k] = 1
		}
	} else if def, err = execserver.ParseResources(cfg.ExecDefaultDemand); err != nil {
		return nil, nil, fmt.Errorf("GOBUILDD_EXEC_DEFAULT_DEMAND: %w", err)
	}
	demand, err := execserver.ParseDemand(cfg.ExecDemand, def)
	if err != nil {
		return nil, nil, fmt.Errorf("GOBUILDD_EXEC_DEMAND: %w", err)
	}
	if err := demand.Check(capacity); err != nil {
		return nil, nil, err
	}
	return execserver.NewAdmission(capacity), demand, nil
}

func orEmpty(err error) any {
	if err == nil {
		return "no dimensions"
	}
	return err
}

// hostLayout locates the default toolchain install places from the
// server's environment.
func hostLayout() execserver.Layout {
	home, _ := os.UserHomeDir()
	l := execserver.Layout{
		Home:         home,
		LocalAppData: os.Getenv("LOCALAPPDATA"),
		MiseData:     os.Getenv("MISE_DATA_DIR"),
		GOMODCACHE:   os.Getenv("GOMODCACHE"),
	}
	if l.GOMODCACHE == "" {
		gopath := os.Getenv("GOPATH")
		if gopath == "" && home != "" {
			gopath = filepath.Join(home, "go")
		}
		if gopath != "" {
			l.GOMODCACHE = filepath.Join(filepath.SplitList(gopath)[0], "pkg", "mod")
		}
	}
	return l
}

// serveWithMetrics serves cache on ln wrapped with /healthz and metrics per
// cfg. On SIGINT/SIGTERM it shuts the server down and performs the final
// metrics push before returning.
func serveWithMetrics(ln net.Listener, cfg MetricsConfig, cache http.Handler, extra ...prometheus.Collector) error {
	h, stopMetrics := StartMetrics(cfg, cache, extra...)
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
