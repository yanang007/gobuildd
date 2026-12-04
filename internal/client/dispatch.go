package client

import (
	"io"
	"net/http"
	"os"

	"github.com/yanang007/gobuildd/executor"
	rdispatch "github.com/yanang007/gobuildd/executor/dispatch"
	"github.com/yanang007/gobuildd/executor/remote"
	"github.com/yanang007/gobuildd/internal/dispatch"
	"github.com/yanang007/gobuildd/internal/execrecord"
	"github.com/yanang007/gobuildd/internal/wire"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

// dispatchInterceptor builds the executor/dispatch interceptor (ADR 0010)
// once, when Toolexec assembles the chain: it reads the dispatch config
// from env and creates the executor client and the recorder. It returns nil,
// leaving dispatch out of the chain, when GOBUILDD_DISPATCH_PACKAGES selects
// nothing or a dispatch setting is bad. A bad setting is reported to warn,
// never to the tool's stderr, and the tool runs locally: toolexec fails
// open, as `gobuildd prog` has already failed the build at startup.
func dispatchInterceptor(env []string, warn io.Writer) ptoolexec.Interceptor {
	cfg, ok, err := dispatch.ConfigFromEnv(env)
	if err != nil {
		warnf(warn, "dispatch disabled: %v", err)
		return nil
	}
	if !ok {
		return nil
	}
	// go is the parent of prog and of every toolexec it runs.
	return newDispatcher(cfg, warn, dispatch.SpoolPath(os.Getppid())).Interceptor()
}

// newDispatcher returns the dispatcher for cfg. Each outcome's error goes
// to warn, and each decision other than local is appended to the dispatch
// spool at spool for `gobuildd prog`'s stats line. With
// GOBUILDD_EXEC_DEBUG_RECORD set, every action that ran remotely is
// recorded there by execrecord.
func newDispatcher(cfg dispatch.Config, warn io.Writer, spool string) *rdispatch.Dispatcher {
	o := rdispatch.Options{
		Select: func(pkg string) bool {
			_, ok := cfg.Packages.Select(pkg)
			return ok
		},
		Timeout: cfg.Timeout,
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
	if cfg.URL != "" {
		hc := &http.Client{Transport: wire.NodeTagTransport(cfg.NodeTag, nil)}
		o.Executor = remote.New(cfg.URL, cfg.Token, hc)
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
