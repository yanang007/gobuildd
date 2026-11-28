// Command gocached is the gocached client: the GOCACHEPROG program, the
// -toolexec wrapper and the build trace commands.
//
//	gocached prog      GOCACHEPROG client (set GOCACHEPROG="gocached prog")
//	gocached toolexec  -toolexec wrapper that runs each tool unchanged
//	                   (set GOFLAGS="'-toolexec=gocached toolexec'")
//	gocached trace     begin, end and export build trace spans, or exec a
//	                   command in one (ADR 0007); `trace exec --go` presets
//	                   tracing, GOCACHEPROG and toolexec for its go commands
//	gocached version   print the version
//	gocached help      list the commands
//
// The server is the separate gocached-server binary.
//
// Environment for trace (usage errors exit 2; on runtime errors begin, end
// and export warn and exit 0, and exec exits with its command; see README):
//
//	TRACEPARENT, TRACESTATE the current span; begin and end print the new one
//	GOCACHED_TRACE_KEY      derives the outermost span ID, the trace ID
//	                        without TRACEPARENT, and the session dir name
//	GOCACHED_TRACE_SESSION_DIR  session dir, used as is
//	GOCACHED_TRACE_BASE_DIR parent of session dirs (default <tmp>/gocached-trace)
//	GOCACHED_TRACE_FILE     export by appending OTLP JSON to this file
//	OTEL_EXPORTER_OTLP_*    export to an OTLP/HTTP endpoint
//	OTEL_SERVICE_NAME, GOCACHED_TRACE_ATTRS, GOCACHED_NODE_TAG  defaults
//	                        for new spans
//	GOCACHED_TRACE_RUSAGE   if set, exec and tool spans carry the child's CPU
//	                        time and peak memory
//
// Environment for toolexec:
//
//	GOCACHED_TRACE          if set (non-empty), each tool run is spooled as a
//	                        tool span "<tool> <package>" under TRACEPARENT,
//	                        with the trace variables above; no TRACEPARENT
//	                        records nothing. Warnings go to warnings.log in
//	                        the trace session dir, never to the tool's stderr.
//	                        Unset, the tool is run directly and nothing else
//	                        is read
//	GOCACHED_TRACE_SKIP     comma-separated skip keys of tool spans not to
//	                        record: tool.compile, tool.asm, tool.link,
//	                        tool.cgo, tool.vet, tool.other
//
// Environment for prog:
//
//	GOCACHED_DIR            cache dir; default <user cache dir>/gocached, or the
//	                        host GOCACHE in shared mode
//	GOCACHED_SHARE          set to 1 for shared mode: the cache dir is the host
//	                        GOCACHE (GOCACHED_DIR, otherwise `go env GOCACHE`,
//	                        otherwise $GOCACHE or <user cache dir>/go-build if
//	                        go is unusable). It must hold the README go writes,
//	                        and GOCACHE=off is an error.
//	GOCACHED_SKIP_KINDS     comma-separated entry kinds (index, archive, testlog,
//	                        empty, other), or none or all; stored locally but
//	                        not uploaded (default: index)
//	GOCACHED_URL            gocached server base URL; unset means local disk only
//	GOCACHED_TOKEN          shared token sent as "Authorization: Bearer <token>"
//	GOCACHED_NODE_TAG       name of this node, sent as Gocached-Node-Tag and
//	                        recorded in the server's metrics and error logs;
//	                        letters, digits, '.', '_', '-', '/', at most 128
//	GOCACHED_TIMEOUT        remote get timeout until the response headers
//	                        arrive (default: 2s); after 3 consecutive remote
//	                        failures remote is skipped for the rest of the
//	                        go command
//	GOCACHED_DRAIN_TIMEOUT  how long close waits for pending uploads (default: 60s)
//	GOCACHED_QUIET          set to 1 to silence the stats line printed on close
//	GOCACHED_UPLOAD_BATCH_ITEMS  most objects per upload batch (default: 256)
//	GOCACHED_UPLOAD_BATCH_BYTES  most content bytes per upload batch (default:
//	                        4194304); a batch of one object may exceed it
//	GOCACHED_UPLOAD_SMALL_MAX     objects at least this many bytes are uploaded
//	                        alone, not batched (default: 1048576)
//	GOCACHED_UPLOAD_BATCH_DELAY   longest a put waits for its batch to fill
//	                        (default: 10ms)
//	GOCACHED_UPLOAD_CONCURRENCY   upload batches in flight (default: 4)
//	GOCACHED_UPLOAD_BUFFER_BYTES  bytes queued for upload before puts block
//	                        (default: 67108864)
//	GOCACHED_UPLOAD_TIMEOUT       timeout of each upload batch (default: 30s)
//	GOCACHED_TRACE          if set (non-empty) and TRACEPARENT is set, record
//	                        a session span and a span per get, put and upload
//	                        in the trace session (the trace environment above)
//	                        on close, after the upload drain
//	GOCACHED_TRACE_SKIP     comma-separated skip keys of prog spans not to
//	                        record: cache.session, cache.get.hit,
//	                        cache.get.miss, cache.put, cache.upload
//
// Durations are a Go duration ("500ms", "1m") or a plain number of seconds
// ("1.5"). Counts and byte sizes are plain positive integers. An invalid or
// non-positive value makes gocached exit with an error at startup.
package main

import (
	"os"

	"github.com/yanang007/gocached/internal/cli"
	"github.com/yanang007/gocached/internal/client"
	"github.com/yanang007/gocached/internal/tracecmd"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	app := &cli.App{
		Name:    "gocached",
		Version: version,
		Summary: "gocached is the client of a self-hosted Go build cache.",
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}
	app.Commands = []cli.Command{
		{Name: "prog", Summary: "GOCACHEPROG client: GOCACHEPROG=\"gocached prog\"", Run: func([]string) int {
			return app.Fail(client.RunProg())
		}},
		{Name: "toolexec", Args: "<tool> [args...]", Summary: "-toolexec wrapper: GOFLAGS=\"'-toolexec=gocached toolexec'\"", Run: client.RunToolexec},
		{Name: "trace", Args: "begin|end|set|export|exec ...", Summary: "record build trace spans", Run: func(args []string) int {
			return tracecmd.Run(args, tracecmd.Options{Environ: os.Environ(), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
		}},
	}
	os.Exit(app.Run(os.Args[1:]))
}
