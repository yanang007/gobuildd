// Command gocached-server is the gocached HTTP cache server over a
// GOCACHE-format directory. It runs the server when given no command.
//
//	gocached-server          serve the cache
//	gocached-server version  print the version
//	gocached-server help     list the commands
//
// Environment:
//
//	GOCACHED_DIR            cache dir; default <user cache dir>/gocached, or the
//	                        host GOCACHE in shared mode
//	GOCACHED_SHARE          set to 1 for shared mode: the cache dir is the host
//	                        GOCACHE (GOCACHED_DIR, otherwise `go env GOCACHE`,
//	                        otherwise $GOCACHE or <user cache dir>/go-build if
//	                        go is unusable). It must hold the README go writes,
//	                        and GOCACHE=off is an error.
//	GOCACHED_SKIP_KINDS     comma-separated entry kinds (index, archive, testlog,
//	                        empty, other), or none or all; refused on put
//	                        (default: index)
//	GOCACHED_UPLOAD_BATCH_ITEMS  most objects per upload batch (default: 256);
//	                        larger batches are refused with 413
//	GOCACHED_UPLOAD_BATCH_BYTES  most content bytes per upload batch (default:
//	                        4194304); a batch of one object may exceed it
//	GOCACHED_ADDR           listen address (default: :8080)
//	GOCACHED_TOKEN          if set, /cache/* requires "Authorization: Bearer <token>"
//	GOCACHED_METRICS_PULL   set to 1 to serve Prometheus metrics on /metrics
//	GOCACHED_PUSHGATEWAY    Pushgateway URL; set to push metrics periodically
//	GOCACHED_PUSH_INTERVAL  push period (default: 15s)
//
// Durations are a Go duration ("500ms", "1m") or a plain number of seconds
// ("1.5"). Counts and byte sizes are plain positive integers. An invalid or
// non-positive value makes gocached-server exit with an error at startup.
//
// /healthz is always served and, like /metrics, needs no token. With neither
// metrics mode set, no metrics are collected.
package main

import (
	"os"

	"github.com/yanang007/gocached/internal/cli"
	"github.com/yanang007/gocached/internal/server"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	app := &cli.App{
		Name:    "gocached-server",
		Version: version,
		Summary: "gocached-server serves a self-hosted Go build cache over HTTP. With no command it runs the server.",
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}
	app.Default = func([]string) int { return app.Fail(server.Main()) }
	os.Exit(app.Run(os.Args[1:]))
}
