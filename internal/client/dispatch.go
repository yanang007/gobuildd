package client

import (
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/yanang007/gobuildd/executor"
	rdispatch "github.com/yanang007/gobuildd/executor/dispatch"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/execrecord"
	"github.com/yanang007/gobuildd/internal/wire"
	"github.com/yanang007/gobuildd/protocol/gocache"
)

// goDispatchSpool uses the shared parent of prog and every toolexec.
// On Windows, looking up that PID takes a system process snapshot.
func goDispatchSpool() string {
	return dispatch.SpoolPath(os.Getppid())
}

// newDispatcher returns the dispatcher (ADR 0010) for cfg, a config that
// loadDispatch has already validated. Toolexec builds it once, when it
// assembles the chain. It appends each non-local decision to the dispatch
// spool for the stats line of `gobuildd prog`. With GOBUILDD_EXEC_DEBUG_RECORD
// set, every action that ran remotely is recorded there by execrecord.
func newDispatcher(cfg dispatch.Config, spoolPath func() string) *rdispatch.Dispatcher {
	o := rdispatch.Options{
		Select: func(pkg string) bool {
			_, ok := cfg.Packages.Select(pkg)
			return ok
		},
		Timeout:      time.Duration(cfg.Timeout),
		QueueTimeout: time.Duration(cfg.QueueTimeout),
		Report: func(out rdispatch.Outcome) {
			decision := out.Decision()
			if decision == "local" {
				return
			}
			if err := dispatch.AppendRecord(spoolPath(), decision); err != nil {
				slog.Warn("dispatch spool", "err", err)
			}
		},
	}
	if url := cfg.ExecutorURL(); url != "" {
		hc := &http.Client{Transport: wire.TraceContextTransport(wire.NodeTagTransport(string(cfg.NodeTag), nil))}
		client := remote.New(url, cfg.Token, hc)
		client.DisableCacheRefs = gocache.Set(cfg.SkipKinds).Has(gocache.Archive)
		o.Executor = client
	}
	if cfg.RecordDir != "" {
		o.Record = func(action executor.Action, blobs []rdispatch.Blob, res executor.Result) error {
			rec := make([]execrecord.Blob, len(blobs))
			for i, b := range blobs {
				rec[i] = execrecord.Blob{Digest: b.Digest, Open: b.Open}
			}
			return execrecord.Write(cfg.RecordDir, action, rec, res)
		}
	}
	return rdispatch.New(o)
}
