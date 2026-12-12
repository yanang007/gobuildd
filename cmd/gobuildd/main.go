// Command gobuildd is the gobuildd client: the GOCACHEPROG program, the
// -toolexec wrapper and the build trace commands.
//
//	gobuildd prog      GOCACHEPROG client (set GOCACHEPROG="gobuildd prog")
//	gobuildd toolexec  -toolexec wrapper that runs each tool unchanged
//	                   (set GOFLAGS="'-toolexec=gobuildd toolexec'")
//	gobuildd trace     begin, end and export build trace spans, or exec a
//	                   command in one (ADR 0007); `trace exec --go` presets
//	                   tracing, GOCACHEPROG and toolexec for its go commands
//	gobuildd version   print the version
//	gobuildd help      list the commands
//
// The server is the separate gobuildd-server binary.
//
// Environment for trace (usage errors exit 2; on runtime errors begin, end
// and export warn and exit 0, and exec exits with its command; see README):
//
//	TRACEPARENT, TRACESTATE the current span; begin and end print the new one
//	GOBUILDD_TRACE_KEY      derives the outermost span ID, the trace ID
//	                        without TRACEPARENT, and the session dir name
//	GOBUILDD_TRACE_SESSION_DIR  session dir, used as is
//	GOBUILDD_TRACE_BASE_DIR parent of session dirs (default <tmp>/gobuildd-trace)
//	GOBUILDD_TRACE_FILE     export by appending OTLP JSON to this file
//	OTEL_EXPORTER_OTLP_*    export to an OTLP/HTTP endpoint
//	OTEL_SERVICE_NAME, GOBUILDD_TRACE_ATTRS, GOBUILDD_NODE_TAG  defaults
//	                        for new spans
//	GOBUILDD_TRACE_RUSAGE   if set, exec and tool spans carry the child's CPU
//	                        time and peak memory
//
// Environment for toolexec:
//
//	GOBUILDD_TRACE          if set (non-empty), each tool run is spooled as a
//	                        tool span "<tool> <package>" under TRACEPARENT,
//	                        with the trace variables above; no TRACEPARENT
//	                        records nothing. Warnings go to warnings.log in
//	                        the trace session dir, never to the tool's stderr.
//	                        Unset, the tool is run directly and nothing else
//	                        is read
//	GOBUILDD_TRACE_SKIP     comma-separated skip keys of tool spans not to
//	                        record: tool.compile, tool.asm, tool.link,
//	                        tool.cgo, tool.vet, tool.other
//
// Environment for prog:
//
//	GOBUILDD_DIR            cache dir; default <user cache dir>/gobuildd, or the
//	                        host GOCACHE in shared mode
//	GOBUILDD_SHARE          set to 1 for shared mode: the cache dir is the host
//	                        GOCACHE (GOBUILDD_DIR, otherwise `go env GOCACHE`,
//	                        otherwise $GOCACHE or <user cache dir>/go-build if
//	                        go is unusable). It must hold the README go writes,
//	                        and GOCACHE=off is an error.
//	GOBUILDD_SKIP_KINDS     comma-separated entry kinds (index, archive, testlog,
//	                        empty, other), or none or all; stored locally but
//	                        not uploaded (default: index)
//	GOBUILDD_SKIP_COMMANDS  comma-separated RE2 regexes matched against the
//	                        parent process command line; a match bypasses the
//	                        remote backend (local disk still active). "!" prefix
//	                        is a negative rule (un-skip); first match wins.
//	                        "none" disables. Default skips plain "go list" but
//	                        passes through "go list -export" / "-compiled".
//	GOBUILDD_URL            gobuildd server base URL; unset means local disk only
//	GOBUILDD_TOKEN          shared token sent as "Authorization: Bearer <token>"
//	GOBUILDD_NODE_TAG       name of this node, sent as Gobuildd-Node-Tag and
//	                        recorded in the server's metrics and error logs;
//	                        letters, digits, '.', '_', '-', '/', at most 128
//	GOBUILDD_TIMEOUT        remote get timeout until the response headers
//	                        arrive (default: 2s); after 3 consecutive remote
//	                        failures remote is skipped for the rest of the
//	                        go command
//	GOBUILDD_DRAIN_TIMEOUT  how long close waits for pending uploads (default: 60s)
//	GOBUILDD_QUIET          set to 1 to silence the stats line printed on close
//	GOBUILDD_UPLOAD_BATCH_ITEMS  most objects per upload batch (default: 256)
//	GOBUILDD_UPLOAD_BATCH_BYTES  most content bytes per upload batch (default:
//	                        4194304); a batch of one object may exceed it
//	GOBUILDD_UPLOAD_SMALL_MAX     objects at least this many bytes are uploaded
//	                        alone, not batched (default: 1048576)
//	GOBUILDD_UPLOAD_BATCH_DELAY   longest a put waits for its batch to fill
//	                        (default: 10ms)
//	GOBUILDD_UPLOAD_CONCURRENCY   upload batches in flight (default: 4)
//	GOBUILDD_UPLOAD_BUFFER_BYTES  bytes queued for upload before puts block
//	                        (default: 67108864)
//	GOBUILDD_UPLOAD_TIMEOUT       timeout of each upload batch (default: 30s)
//	GOBUILDD_TRACE          if set (non-empty) and TRACEPARENT is set, record
//	                        a session span and a span per get, put and upload
//	                        in the trace session (the trace environment above)
//	                        on close, after the upload drain
//	GOBUILDD_TRACE_SKIP     comma-separated skip keys of prog spans not to
//	                        record: cache.session, cache.get.hit,
//	                        cache.get.miss, cache.put, cache.upload
//
// Durations are a Go duration ("500ms", "1m") or a plain number of seconds
// ("1.5"). Counts and byte sizes are plain positive integers. An invalid or
// non-positive value makes gobuildd exit with an error at startup.
package main

import (
	"os"
	"path/filepath"
	"strings"

	"github.com/yanang007/gobuildd/internal/cli"
	"github.com/yanang007/gobuildd/internal/client"
	"github.com/yanang007/gobuildd/internal/tracecmd"
	ptoolexec "github.com/yanang007/gobuildd/protocol/toolexec"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	app := &cli.App{
		Name:    "gobuildd",
		Version: version,
		Summary: "gobuildd is the client of a self-hosted Go build cache.",
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		Hint:    toolHint,
	}
	app.Commands = []cli.Command{
		{Name: "prog", Summary: "GOCACHEPROG client: GOCACHEPROG=\"gobuildd prog\"", Run: func([]string) int {
			return app.Fail(client.RunProg())
		}},
		{Name: "toolexec", Args: "<tool> [args...]", Summary: "-toolexec wrapper: GOFLAGS=\"'-toolexec=gobuildd toolexec'\"", Run: client.RunToolexec},
		{Name: "trace", Args: "begin|end|set|export|exec ...", Summary: "record build trace spans", Run: func(args []string) int {
			return tracecmd.Run(args, tracecmd.Options{Environ: os.Environ(), Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
		}},
	}
	// Expand "@file" arguments before dispatch, so every command, and
	// toolexec's whole chain, sees the full argv. gobuildd never branches
	// on its own argv[0]. The format is that of GOBUILDD_GO_VERSION, which
	// trace exec sets; unset or unparsable, it is detected per file.
	args, err := ptoolexec.ExpandArgs(ptoolexec.EnvFormat(os.Getenv(ptoolexec.GoVersionEnv)), os.Args[1:])
	if err != nil {
		os.Exit(app.Fail(err))
	}
	os.Exit(app.Run(args))
}

// toolHint explains an unknown command that looks like a tool path: go
// started gobuildd as -toolexec without the toolexec subcommand.
func toolHint(name string) string {
	if !strings.ContainsAny(name, `/\`) {
		return ""
	}
	tool := strings.TrimSuffix(filepath.Base(name), filepath.Ext(name))
	return "started as " + tool + " without a subcommand; use -toolexec=\"gobuildd toolexec\""
}
