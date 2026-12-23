// Command gobuildd-server is the gobuildd HTTP cache server over a
// GOCACHE-format directory. It runs the server when given no command.
//
//	gobuildd-server          serve the cache
//	gobuildd-server version  print the version
//	gobuildd-server help     list the commands
//
// Environment:
//
//	GOBUILDD_DIR            cache dir; default <user cache dir>/gobuildd, or the
//	                        host GOCACHE in shared mode
//	GOBUILDD_SHARE          set to 1 for shared mode: the cache dir is the host
//	                        GOCACHE (GOBUILDD_DIR, otherwise `go env GOCACHE`,
//	                        otherwise $GOCACHE or <user cache dir>/go-build if
//	                        go is unusable). It must hold the README go writes,
//	                        and GOCACHE=off is an error.
//	GOBUILDD_SKIP_KINDS     comma-separated entry kinds (index, archive, testlog,
//	                        empty, other), or none or all; refused on put
//	                        (default: index)
//	GOBUILDD_UPLOAD_BATCH_ITEMS  most objects per upload batch (default: 256);
//	                        larger batches are refused with 413
//	GOBUILDD_UPLOAD_BATCH_BYTES  most content bytes per upload batch (default:
//	                        16777216); a batch of one object may exceed it
//	GOBUILDD_ADDR           listen address (default: :8080)
//	GOBUILDD_TOKEN          if set, /cache/* requires "Authorization: Bearer <token>"
//	GOBUILDD_METRICS_PULL   set to 1 to serve Prometheus metrics on /metrics
//	GOBUILDD_PUSHGATEWAY    Pushgateway URL; set to push metrics periodically
//	GOBUILDD_PUSH_INTERVAL  push period (default: 15s)
//
// Durations are a Go duration ("500ms", "1m") or a plain number of seconds
// ("1.5"). Counts and byte sizes are plain positive integers. An invalid or
// non-positive value makes gobuildd-server exit with an error at startup.
//
// /healthz is always served and, like /metrics, needs no token. With neither
// metrics mode set, no metrics are collected.
package main

import (
	"flag"
	"os"

	"github.com/yanang007/gobuildd/internal/cli"
	"github.com/yanang007/gobuildd/internal/daemon"
	"github.com/yanang007/gobuildd/internal/server"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	app := &cli.App{
		Name:    "gobuildd-server",
		Version: version,
		Summary: "gobuildd-server serves a self-hosted Go build cache over HTTP. With no command it runs the server. Use --env-file PATH to select a dotenv file.",
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
	}
	var path string
	var managed bool
	app.Commands = []cli.Command{{
		Name: "service", Args: "<command> [options]",
		Summary: "Manage the server as an OS service (service --help)",
		Run:     func(args []string) int { return daemon.Command(args, path, app.Stdout, app.Stderr) },
	}}
	app.Flags = func(fs *flag.FlagSet) {
		fs.BoolVar(&managed, "service-mode", false, "run under the service manager")
		fs.StringVar(&path, "env-file", "", "dotenv file")
	}
	app.Default = func() int {
		if managed {
			return app.Fail(daemon.Run(path))
		}
		if err := server.LoadEnvFile(path, false); err != nil {
			return app.Fail(err)
		}
		return app.Fail(server.Main())
	}
	os.Exit(app.Run(os.Args[1:]))
}
