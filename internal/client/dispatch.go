package client

import (
	"io"
	"net/http"
	"time"

	"github.com/yanang007/gobuildd/executor"
	rdispatch "github.com/yanang007/gobuildd/executor/dispatch"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/execrecord"
	"github.com/yanang007/gobuildd/internal/wire"
)

// newDispatcher returns the dispatcher (ADR 0010) for cfg, a config that
// loadDispatch has already validated. Toolexec builds it once, when it
// assembles the chain. Each outcome's error goes to warn, and each decision
// other than local is appended to the dispatch spool at spool for `gobuildd
// prog`'s stats line. With GOBUILDD_EXEC_DEBUG_RECORD set, every action that
// ran remotely is recorded there by execrecord.
func newDispatcher(cfg dispatch.Config, warn io.Writer, spool string) *rdispatch.Dispatcher {
	o := rdispatch.Options{
		Select: func(pkg string) bool {
			_, ok := cfg.Packages.Select(pkg)
			return ok
		},
		Timeout:      time.Duration(cfg.Timeout),
		QueueTimeout: time.Duration(cfg.QueueTimeout),
		Report: func(out rdispatch.Outcome) {
			decision := out.Decision()
			if out.Err != nil {
				warnf(warn, "dispatch %s: %v", decision, out.Err)
			}
			if decision != "local" {
				if err := dispatch.AppendRecord(spool, decision); err != nil {
					warnf(warn, "dispatch spool: %v", err)
				}
			}
		},
	}
	if url := cfg.ExecutorURL(); url != "" {
		hc := &http.Client{Transport: wire.TraceContextTransport(wire.NodeTagTransport(string(cfg.NodeTag), nil))}
		o.Executor = remote.New(url, cfg.Token, hc)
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
