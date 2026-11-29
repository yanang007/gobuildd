# GoBuild.d - Go Build Distributed

English | [简体中文](README.zh-CN.md)

The `d` in GoBuild.d (`gobuildd`) stands for distributed. CI runners share a Go build cache, and when a package needs more memory than a runner has, it can send that compile step to a larger machine. [Remote compile guide](docs/en/remote-compile.md)

A self-hosted Go build cache for intranet CI. Two binaries, released together with the same version:

- `gobuildd` is the client. Its main command, `gobuildd prog`, is a [`GOCACHEPROG`](https://pkg.go.dev/cmd/go#hdr-Build_and_test_caching) client. It looks up a local directory first, then a gobuildd server. Objects that go compiles are written locally, go gets its answer immediately, and the upload to the server runs in the background. It also has [`gobuildd toolexec`](#toolexec-wrapper) and [`gobuildd trace`](#build-tracing).
- `gobuildd-server` is an HTTP cache server that reads and writes a directory in go's native `GOCACHE` format. It runs the server when started with no command.

Both binaries print their commands with `help` and their version with `version`.

The server needs no internet access, and the client does not either once it is installed.

## Requirements and cross-machine hits

- **Go 1.24 or later** on the clients (`GOCACHEPROG` became generally available in Go 1.24).
- **Use the same Go version.** The action ID go uses as a cache key includes the Go version, GOOS/GOARCH, build flags and environment variables. Runners share hits with each other, and with the server host, only when these match.
- **Use `GOFLAGS=-trimpath`.** Without `-trimpath`, the compile cache key includes each package's source directory, so a checkout in a different directory misses. The standard library is unaffected, and dependencies hit only when the module cache path is the same. With `-trimpath`, the key contains no directory paths, so builds of the same module from different working directories share hits.
- **Use `GODEBUG=goindex=0` in CI.**[^goindex] The package index lets one machine skip re-parsing directories that did not change. CI checks the code out afresh, so these entries almost never hit. Turning it off does not change build results, compiled packages still come from the cache, and it saves one server lookup per index.
- **Use a fixed `-o` path.** go hashes the `-o` output path into an action ID, so `go build -o /tmp/job-1234/app` and `go build -o /tmp/job-5678/app` miss on that step. Use a stable path such as `-o bin/app` relative to the checkout.

[^goindex]: `goindex` is an undocumented setting: the source declares it as `godebug.New("#goindex")` ([go1.25.7](https://github.com/golang/go/blob/go1.25.7/src/cmd/go/internal/modindex/read.go#L37)), where the `#` prefix marks it as undocumented. A Go maintainer [says](https://github.com/golang/go/issues/69179#issuecomment-2361218222) in golang/go#69179 that turning the index off should not cause correctness problems. See `docs/research/go-cache-entry-kinds.md`.

## Client

### Install

While building the runner image:

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
```

The script picks the archive for the current OS and architecture (`uname`, linux/darwin, amd64/arm64), checks it against the release's `checksums.txt`, and installs `gobuildd` to `/usr/local/bin`. Its options:

| Variable      | Default                                 | Meaning                                    |
| ------------- | --------------------------------------- | ------------------------------------------ |
| `SERVER`      | unset                                   | Set to `1` to install `gobuildd-server` instead |
| `VERSION`     | latest                                  | Release to install, e.g. `v1.2.3`          |
| `INSTALL_DIR` | `/usr/local/bin`                        | Install directory (uses `sudo` if needed) |
| `GITHUB_URL`  | `https://github.com/yanang007/gobuildd` | Base URL, e.g. an internal mirror          |

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh \
  | VERSION=v1.2.3 INSTALL_DIR="$HOME/.local/bin" sh
```

On Windows, download the `.zip` archive from the [releases page](https://github.com/yanang007/gobuildd/releases) instead.

### Use

```sh
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_URL=http://cache.intranet:8080
export GOBUILDD_TOKEN=...          # if the server requires one
export GOFLAGS=-trimpath
export GODEBUG="${GODEBUG:+$GODEBUG,}goindex=0"   # recommended in CI, see above

go build -o bin/app ./cmd/app     # unchanged build commands
```

At the end of each go command, `gobuildd prog` prints one line to stderr:

```
gobuildd: get=812 hit_local=3 hit_remote=790 miss=19 put=19 upload_ok=12 upload_fail=0 skip=7 rejected=0 drain=41ms upload_kinds(skipped/uploaded)=index:7/0,archive:0/6,empty:0/6
```

`skip` counts objects stored locally but not uploaded because of their kind (see [Entry kinds](#entry-kinds)), and `rejected` the part of those the server refused.

`upload_kinds(skipped/uploaded)=` breaks uploads down by kind, as `<kind>:<skipped>/<uploaded>`; the field name spells out the order. In the example, 7 indexes were kept local and 6 archives and 6 empty objects were uploaded.

- `skipped`: objects of that kind not uploaded, because `GOBUILDD_SKIP_KINDS` lists the kind or the server refused it. Summed over kinds, this is `skip`.
- `uploaded`: objects of that kind uploaded successfully. Summed over kinds, this is `upload_ok`.

Failed uploads count in neither, only in `upload_fail`. Kinds with nothing skipped or uploaded are left out, and the field is `-` when there are none, for example without `GOBUILDD_URL`.

`hit_remote` close to `get` on a fresh runner means the cache works. A high `miss` across runners usually means the Go version, flags, working path or `-o` path differ (see above).

### Private setup (default)

By default, `gobuildd prog` uses a private local cache directory, `<user cache dir>/gobuildd`, created automatically if it does not exist. Nothing else is required on a fresh machine.

| Variable                 | Default                       | Meaning |
| ------------------------ | ----------------------------- | ------- |
| `GOBUILDD_DIR`           | `<user cache dir>/gobuildd`   | Local cache directory, created if missing. `<user cache dir>` is `$XDG_CACHE_HOME` or `~/.cache` on Linux. |
| `GOBUILDD_URL`           | unset                         | Server base URL. Unset means local disk only. |
| `GOBUILDD_TOKEN`         | unset                         | Shared token, sent as `Authorization: Bearer <token>`. |
| `GOBUILDD_NODE_TAG`      | unset                         | A name for this node or repository, such as `ci-linux/backend`, sent as the `Gobuildd-Node-Tag` header. The server records it as the `node_tag` label on its metrics and in its error logs. Letters, digits, `.`, `_`, `-` and `/`, at most 128 bytes; anything else makes `gobuildd` exit at startup. |
| `GOBUILDD_TIMEOUT`       | `2s`                          | Remote get timeout: how long to wait for the server's response headers. Reading the body is bounded separately (30s). |
| `GOBUILDD_DRAIN_TIMEOUT` | `60s`                         | How long the client waits for pending uploads when the go command ends. |
| `GOBUILDD_QUIET`         | unset                         | Set to `1` to silence the stats line. |
| `GOBUILDD_SKIP_KINDS`    | `index`                       | Entry kinds to keep local and never upload (see [Entry kinds](#entry-kinds)). |
| `GOBUILDD_SKIP_COMMANDS` | see below                     | Comma-separated RE2 regexes matched against the parent process command line. A match bypasses the remote backend (local disk stays active). `!` prefix is a negative rule; first match wins. `none` disables. Default: `!^go list .*-(export\|compiled)(=true)?( \|$),^go list( \|$)` — skips plain `go list` but passes through `go list -export` / `-compiled`. See [ADR 0009](docs/adr/0009-skip-remote-by-parent-command.md). |
| `GOBUILDD_UPLOAD_BATCH_ITEMS`  | `256`      | Most objects in one upload request. |
| `GOBUILDD_UPLOAD_BATCH_BYTES`  | `4194304`  | Most content bytes in one upload request (4 MiB). |
| `GOBUILDD_UPLOAD_SMALL_MAX`    | `1048576`  | Objects of at least this many bytes (1 MiB) are uploaded alone instead of batched. |
| `GOBUILDD_UPLOAD_BATCH_DELAY`  | `10ms`     | Longest an object waits for its batch to fill before the batch is sent anyway. |
| `GOBUILDD_UPLOAD_CONCURRENCY`  | `4`        | Upload requests in flight at once. |
| `GOBUILDD_UPLOAD_BUFFER_BYTES` | `67108864` | Bytes waiting for upload (64 MiB) before go's puts block until uploads catch up. |
| `GOBUILDD_UPLOAD_TIMEOUT`      | `30s`      | Timeout of each upload request. |

### Shared setup

Set `GOBUILDD_SHARE=1` to use the machine's own `GOCACHE` as the local cache directory. Builds through `gobuildd prog` and plain `go` builds on that machine then share one cache, so neither repeats the other's work.

The cache directory is resolved in this order:

1. `GOBUILDD_DIR`, if set.
2. `go env GOCACHE`, which also honours `go env -w` settings.
3. If the `go` command is missing or fails, go's own rule: `$GOCACHE`, otherwise `<user cache dir>/go-build`. gobuildd logs that it fell back.

The directory must already be a GOCACHE: gobuildd refuses to start unless it holds the `README` file go writes when it initializes a cache dir. To initialize a fresh directory:

```sh
GOCACHE=/path/to/cache go build std
```

After that, set `GOBUILDD_DIR=/path/to/cache` and `GOBUILDD_SHARE=1`.

When `gobuildd prog` runs as go's `GOCACHEPROG`, a fresh directory needs no such step: go creates its `GOCACHE` and writes the `README` (in `initDefaultCache`, `cmd/go/internal/cache/default.go`) before it starts `GOCACHEPROG`. gobuildd itself never writes the `README`.

`GOCACHE=off` is an error in shared mode.

| Variable         | Default                    | Meaning |
| ---------------- | -------------------------- | ------- |
| `GOBUILDD_SHARE` | unset                      | Set to `1` to enable shared mode. |
| `GOBUILDD_DIR`   | result of `go env GOCACHE` | Override the resolved host GOCACHE. |

All other client variables (`GOBUILDD_URL`, `GOBUILDD_TOKEN`, etc.) apply in both modes.

Durations are a Go duration (`500ms`, `1m`) or plain seconds (`1.5`). Counts and byte sizes are plain positive integers (`4194304`, not `4MiB`). An invalid or non-positive value makes `gobuildd` exit with an error at startup instead of falling back to the default.

### Behavior when the server is slow or down

- **Lookups:** a remote get that fails, or whose response does not start within `GOBUILDD_TIMEOUT`, counts as a miss, and go compiles the object itself. After 3 consecutive remote failures, the client skips the server for the rest of that go command. The next go command starts a new client and tries again.
- **Verification:** downloads are checked against their sha256 output ID. A corrupted object counts as a miss.
- **Uploads:** objects go compiles are written to the local directory first and go continues at once. Uploads run in the background, batched so that a build's many small objects take few requests: a batch is sent once it holds `GOBUILDD_UPLOAD_BATCH_ITEMS` objects or `GOBUILDD_UPLOAD_BATCH_BYTES` bytes, or `GOBUILDD_UPLOAD_BATCH_DELAY` after its first object, and objects of at least `GOBUILDD_UPLOAD_SMALL_MAX` bytes go alone. At most `GOBUILDD_UPLOAD_CONCURRENCY` (4) requests run at a time, each limited to `GOBUILDD_UPLOAD_TIMEOUT` (30s). When more than `GOBUILDD_UPLOAD_BUFFER_BYTES` wait, go's next put waits for room. A failed upload is counted in `upload_fail` and never fails the build.
- **Refused kinds:** a server that does not accept a kind answers `skipped` for that object. The client counts it in `skip` and `rejected`, not in `upload_fail`, never trips the breaker on it, and stops uploading that kind for the rest of the go command.
- **End of the go command:** the client waits up to `GOBUILDD_DRAIN_TIMEOUT` (60s) for pending uploads (`drain=` in the stats line), then drops whatever is left.

## Server

### Install

The server is its own binary, `gobuildd-server`. Install it with the same script:

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | SERVER=1 sh
```

or run the [Docker image](#run-with-docker).

### Private setup

By default `gobuildd-server` uses a private directory, created if it does not exist, with no further checks.

```sh
gobuildd-server
# uses <user cache dir>/gobuildd by default

GOBUILDD_DIR=/var/cache/gobuildd gobuildd-server
```

In this mode the served directory is separate from the host's GOCACHE. CI runners still share hits with each other through the server, but not with the host's own go builds.

### Shared setup

Set `GOBUILDD_SHARE=1` to point the server at the host's own GOCACHE, so that CI hits what the host built and vice versa.

The directory must already be a GOCACHE. Initialize it once if needed:

```sh
GOCACHE=/path/to/cache go build std
```

Then run the server:

```sh
GOBUILDD_SHARE=1 GOBUILDD_DIR=/path/to/cache gobuildd-server
# or, using the host's default GOCACHE:
GOBUILDD_SHARE=1 gobuildd-server
```

Run the server as the same user that owns the GOCACHE, so files written by the server stay readable and writable for the host's go.

### Run with Docker

The image is `ghcr.io/yanang007/gobuildd-server`, built on `gcr.io/distroless/static-debian12:nonroot`. It defaults to `GOBUILDD_DIR=/cache` and `GOBUILDD_SHARE=1`, so mounting a host GOCACHE at `/cache` is all the configuration needed.

Run as the host user that owns the GOCACHE:

```sh
docker run -d --name gobuildd --restart unless-stopped \
  --user "$(id -u):$(id -g)" \
  -v "$(go env GOCACHE)":/cache \
  -e GOBUILDD_TOKEN=... \
  -p 8080:8080 \
  ghcr.io/yanang007/gobuildd-server:latest
```

Without `--user`, the container runs as distroless's `nonroot` user (uid 65532), which usually cannot write to a bind-mounted GOCACHE.

The mounted directory must already be a GOCACHE. If it is new, initialize it on the host first:

```sh
go build std
```

### Server environment

| Variable                 | Default                                    | Meaning |
| ------------------------ | ------------------------------------------ | ------- |
| `GOBUILDD_SHARE`         | unset (`1` in the Docker image)            | Set to `1` for shared mode (see above). |
| `GOBUILDD_DIR`           | `<user cache dir>/gobuildd`, or `go env GOCACHE` in shared mode (`/cache` in the Docker image) | Cache directory. |
| `GOBUILDD_ADDR`          | `:8080`                                    | Listen address. |
| `GOBUILDD_TOKEN`         | unset                                      | If set, `/cache/*` and enabled `/exec/*` endpoints require `Authorization: Bearer <token>`. Otherwise both accept anonymous requests. |
| `GOBUILDD_METRICS_PULL`  | unset                                      | Set to `1` to serve Prometheus metrics on `/metrics`. |
| `GOBUILDD_PUSHGATEWAY`   | unset                                      | Pushgateway URL. If set, metrics are pushed periodically and once more on shutdown. |
| `GOBUILDD_PUSH_INTERVAL` | `15s`                                      | Push period. |
| `GOBUILDD_SKIP_KINDS`    | `index`                                    | Entry kinds refused on upload (see [Entry kinds](#entry-kinds)). Gets are not affected. |
| `GOBUILDD_UPLOAD_BATCH_ITEMS` | `256`                                 | Most objects the server accepts in one upload request; more is refused with `413`. Same variable and default as the client. |
| `GOBUILDD_EXECUTOR` | off | Set to `1` to enable remote compilation, or pass `-executor`. [Capacity, demand rules and toolchains](docs/en/remote-compile.md#configure-the-executor) |
| `GOBUILDD_EXEC_DIR` | `<cache dir>/executor` | Private scratch directory for this executor. Startup removes interrupted actions and partial uploads. |
| `GOBUILDD_EXEC_CAS_BYTES` | `4294967296` | Scratch CAS capacity in bytes (4 GiB), including pending uploads and compiled outputs. The executor evicts the least recently used blobs. |
| `GOBUILDD_EXEC_GOROOTS` | unset | Additional absolute GOROOT glob patterns separated by the OS path-list separator. The first matching compiler version wins. Discovery searches configured roots, mise, `~/sdk/go*`, GOTOOLCHAIN modules, `/usr/local/go` and the server's build GOROOT in order. |
| `GOBUILDD_UPLOAD_BATCH_BYTES` | `4194304`                             | Most content bytes the server accepts in one upload request, `413` beyond. A request holding a single object may be larger. |

The server does not terminate TLS. Put it behind a reverse proxy if traffic needs encryption.

### Endpoints

- `PUT /cache/batch` and `POST /cache/batch-get`: the cache API (token-protected when `GOBUILDD_TOKEN` is set). Every request carries a batch of objects; see `internal/wire` for the format and `docs/adr/0005-batched-wire-and-client-upload-queue.md`.
  - `PUT /cache/batch` takes a `multipart/mixed` body, one part per object with its metadata in `Gobuildd-Action-Id`, `Gobuildd-Output-Id`, `Gobuildd-Size` and optionally `Gobuildd-Kind` part headers. It answers `200` with a JSON array holding one result per object, in order: `stored`, `skipped` (kind refused, named in `kind`), `corrupt` (content does not match its size or output ID), `rejected` (malformed IDs) or `error` (a server-side write failure such as a full disk).
  - `POST /cache/batch-get` takes a JSON array of hex action IDs (at most 1024) and answers `200` with a `multipart/mixed` body: a JSON manifest of the hits, then one part per hit. IDs not in the manifest are misses.
  - A malformed request as a whole is `400`, one over the batch limits `413`. The server handles parts in order, so objects before the offending part may already be stored. The client counts a `413` as an upload failure but does not trip its breaker on it, since the server is healthy; a `413` means the client's batch limits are larger than the server's.
- `GET /healthz`: liveness, no token.
- `GET /metrics`: Prometheus metrics when `GOBUILDD_METRICS_PULL=1`, no token.

### Metrics

| Metric                              | Labels |
| ----------------------------------- | ------ |
| `gobuildd_requests_total`           | One per object of a batch. `op` (`get`, `put`); `result`: `hit`, `miss` on get, and the per-object put results `stored`, `skipped`, `corrupt`, `rejected`, `error`; `kind` of a put object, empty for gets and when not yet known |
| `gobuildd_bytes_total`              | Object content bytes; `direction` (`sent` on get hits, `received` on stored puts) |
| `gobuildd_request_duration_seconds` | One per HTTP request; `op` |
| `gobuildd_batch_size`               | Objects per HTTP request; `op`. A request refused before its first object counts as 0. |

Every cache metric also has a `node_tag` label: the client's `GOBUILDD_NODE_TAG`, empty when the client sets none, and `invalid` when the header is malformed. Each distinct tag adds its own series, so pick tags with a bounded set of values, such as runner groups or repositories, not per-job IDs. [Executor metrics](docs/en/remote-compile.md#executor-metrics)

When neither pull nor push is enabled, no metrics are collected.

## Toolexec wrapper

`gobuildd toolexec` is a [`-toolexec`](https://pkg.go.dev/cmd/go#hdr-Build_flags) wrapper for build tracing and remote compilation. By default it runs each tool locally. It forwards each tool's `-V=full` version line unchanged so builds with and without the wrapper share one cache. gobuildd never sets `GOFLAGS` for you, except with `gobuildd trace exec --go` (see [Build tracing](#build-tracing)):

```sh
export GOFLAGS="'-toolexec=gobuildd toolexec'"
# with a path that contains spaces:
export GOFLAGS="'-toolexec=\"C:/Program Files/gobuildd/gobuildd.exe\" toolexec'"
```

go splits `GOFLAGS` into flags at spaces unless a flag is quoted, so the whole `-toolexec=...` flag needs its own quotes inside the variable.

**Windows limitation.** With any `-toolexec` wrapper, go stops passing long tool arguments in `@` response files ([golang/go#70046](https://github.com/golang/go/issues/70046)). A package whose compile command line exceeds Windows' 32 KiB limit then fails with `The filename or extension is too long`. That needs a package with many files under a long path, such as a large generated SDK package (about 130 files) in a module cache path of over 100 characters. Keep `GOMODCACHE` and the checkout path short. Each tool run also costs about 55 ms more. See `docs/research/toolexec-windows.md`.

To dispatch selected compiles, start `gobuildd-server -executor`, set `GOBUILDD_EXEC_URL` (defaults to `GOBUILDD_URL`) and `GOBUILDD_DISPATCH_PACKAGES` on the client, and pass both `-trimpath` and `-toolexec` to Go. The guide covers test packages, resource limits, installing toolchains in Docker, and reading fallback counts. [Remote compile guide](docs/en/remote-compile.md)

## Build tracing

`gobuildd trace` records spans from a CI script and exports them to an OpenTelemetry backend. The current span is the standard `TRACEPARENT` (and `TRACESTATE`) environment variable, so each shell, or each `&` job, has its own, and a `TRACEPARENT` set by the CI system becomes the parent:

```sh
export OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4318   # or GOBUILDD_TRACE_FILE=trace.jsonl
export TRACEPARENT=$(gobuildd trace begin -n build -a repo=gobuildd)
export TRACEPARENT=$(gobuildd trace begin -n test)
go test ./...
export TRACEPARENT=$(gobuildd trace end)                    # back to "build"
export TRACEPARENT=$(gobuildd trace end --export)           # back to the CI's span, or empty
```

For a first trace of a build, `gobuildd trace exec --go` sets everything up, also for a build run by sh or make:

```sh
gobuildd trace exec --go -n build -- go build ./...    # writes gobuildd-trace.jsonl
gobuildd trace exec --go -n build -- make all
```

For complete CI scripts with real output, single-job and multi-job, see the [examples](docs/en/examples/README.md).

| Command | What it does |
| ------- | ------------ |
| `trace begin [-n name] [-s service] [-k kind] [-a k=v]... [--key K] [--start T] [--no-record]` | Opens a child of the current span (a new root without one) and prints its traceparent. `-k` sets the span kind: `internal` (default), `server`, `client`, `producer` or `consumer`. `--key K` replaces `GOBUILDD_TRACE_KEY` for this begin only (span ID, trace ID without a parent, and session directory come from K). `--start T` sets the start time, RFC 3339 or Unix seconds. `--no-record` only prints the traceparent and writes nothing. |
| `trace end [-a k=v]... [--exit-code N] [--status ok|error] [-m message] [--export]` | Closes the current span and prints its parent's traceparent, empty at the root. `--exit-code N` sets attribute `process.exit.code` and, when N is not 0, status error, as `trace exec` does; `--status` sets the status directly (overriding `--exit-code`) and `-m` its message. `--export` also exports the session. |
| `trace set -a k=v...` | Adds attributes to the current span, which must be open (begun by `trace begin` or `trace exec`). Each call writes its own file next to the span, so concurrent calls are safe; the attributes are merged when the span ends or is exported, later calls overriding earlier ones and `trace end -a` overriding both. Prints nothing. |
| `trace export [--all]` | Exports the current session, or with `--all` every session under the base dir. Spans still open are closed now with status error. |
| `trace exec [--go] [--preset name[,name]]... [-n name] [-s service] [-k kind] [-a k=v]... -- cmd [args...]` | Runs `cmd` in a child of the current span (`-n` defaults to `cmd`, `-k` as for `begin`) with `TRACEPARENT` set to it, then closes the span with attribute `process.exit.code`, status error if it is not 0. Exports the session when the span is the outermost one, so nested `trace exec` calls and `trace exec` inside `begin`/`end` export once, at the top. Exits with `cmd`'s exit code (127 if it cannot start, 128+n if signal n kills it); interrupt and terminate signals are forwarded to `cmd`, and the span is still closed and exported. `--preset` (repeatable, comma-separated) also puts a preset in `cmd`'s environment, so it reaches every go command that `cmd` starts, through sh, make or any other tool; `--go` is short for `--preset go`. The `go` preset sets `GOBUILDD_TRACE`, `GOCACHEPROG`, `GOBUILDD_SHARE` (shared mode, not with `GOBUILDD_DIR`), `GOBUILDD_TRACE_RUSAGE` and `GOBUILDD_TRACE_FILE=gobuildd-trace.jsonl` (without an exporter) where absent, and adds `-toolexec` to `GOFLAGS`, for cache, tool and resource usage spans. A tool that overrides `GOFLAGS` or `GOCACHEPROG` for its go loses the tool or cache spans. Without a preset nothing else is set. |

A pipeline of several jobs becomes one trace when every job derives the pipeline span from the same key, such as the pipeline ID. Each job keeps its own `GOBUILDD_TRACE_KEY` (e.g. the job ID), so its spans are children of the pipeline span with their own span IDs:

```sh
# first job: open the pipeline span
export TRACEPARENT=$(gobuildd trace begin -n pipeline --key "$PIPELINE_ID" --start "$PIPELINE_CREATED_AT")
# other jobs: only compute the same traceparent
export TRACEPARENT=$(gobuildd trace begin -n pipeline --key "$PIPELINE_ID" --no-record)
# every job: its own spans
GOBUILDD_TRACE_KEY=$JOB_ID gobuildd trace exec -n build -- go build ./...
# last job: close and export the pipeline span
GOBUILDD_TRACE_KEY=$PIPELINE_ID gobuildd trace end --export
```

The span ends in the session directory of `--key`, so the closing job sets `GOBUILDD_TRACE_KEY` to the pipeline key and must share that directory with the job that opened it (same machine or `GOBUILDD_TRACE_BASE_DIR` on shared storage).

Spans of `begin` and `exec` are `internal` unless `-k` says otherwise; tool and `GOCACHEPROG` spans are always `internal`.

Finished spans are written as OTLP JSON files into a trace session directory and stay there until exported, so spans of a killed job can be exported later. An export sends the spans in batches of `GOBUILDD_TRACE_EXPORT_BATCH` spans (default 512), `GOBUILDD_TRACE_EXPORT_CONCURRENCY` batches at once (default 4), built from whole files where possible. A file is removed once all its spans are sent, so after a failed batch only its files are kept and the next export sends them again. A file larger than a batch is split; if only part of it is sent, the whole file is kept and the sent spans are sent again on retry (backends dedupe by span ID). After each session export, gobuildd prints `gobuildd trace: exported N spans of trace <trace_id>` on stderr, one line per trace in the session (a shared `GOBUILDD_TRACE_SESSION_DIR` can hold several); with `GOBUILDD_TRACE_URL_TEMPLATE` (e.g. `https://jaeger.intra/trace/{trace_id}`) the line ends with that URL instead of the bare trace ID.

Span attributes are typed in OTLP JSON. `process.exit.code`, `gobuildd.exit_code`, `gobuildd.size` (in bytes) and `gobuildd.batch_size` are ints (`intValue`, a decimal string as OTLP JSON writes 64-bit integers); every other attribute, including those from `-a` and `GOBUILDD_TRACE_ATTRS`, is a string (`stringValue`). With `GOBUILDD_TRACE_RUSAGE`, `gobuildd.cpu.user` and `gobuildd.cpu.system` are doubles (`doubleValue`) and `gobuildd.memory.peak` is an int.

| Variable | Meaning |
| -------- | ------- |
| `OTEL_SERVICE_NAME` | Service of new spans; `-s` overrides it. |
| `GOBUILDD_TRACE_ATTRS` | Attributes of new spans, `k=v,...`; `-a` adds or overrides. |
| `GOBUILDD_NODE_TAG` | Added to new spans as attribute `gobuildd.node_tag`. |
| `GOBUILDD_TRACE_KEY` | Any string, such as a job ID. The outermost span's ID, and without an incoming `TRACEPARENT` the trace ID, are derived from it, so a rerun of the same job finds its span. It also names the session directory. Inner span IDs are random. |
| `GOBUILDD_TRACE_SESSION_DIR` | Session directory used as is (with a warning if it is not empty). |
| `GOBUILDD_TRACE_BASE_DIR` | Parent of the session directories (default `<tmp>/gobuildd-trace`), each named after the hash of `GOBUILDD_TRACE_KEY` or after the trace ID. |
| `GOBUILDD_TRACE_RUSAGE` | Any non-empty value adds the resource usage of the child process to [toolexec spans](#toolexec-spans) and `trace exec` spans: `gobuildd.cpu.user` and `gobuildd.cpu.system` (CPU seconds, doubles) and `gobuildd.memory.peak` (peak resident memory in bytes, an int: `Maxrss` on Linux and macOS, the peak working set on Windows; left out when unknown). Off by default. |
| `GOBUILDD_TRACE_FILE` | Export by appending one OTLP JSON document per export to this file. |
| `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, `..._HEADERS`, `..._TIMEOUT`, `..._COMPRESSION` | Export to an OTLP/HTTP endpoint as JSON. `OTEL_EXPORTER_OTLP_[TRACES_]COMPRESSION` is `gzip` or `none` (default). gRPC is not supported. |
| `GOBUILDD_TRACE_EXPORT_BATCH`, `GOBUILDD_TRACE_EXPORT_CONCURRENCY` | Most spans per export request (default 512) and most requests at once (default 4). |
| `GOBUILDD_TRACE_URL_TEMPLATE` | Trace URL printed after an export, with `{trace_id}` replaced. |

Tracing never blocks or changes go's own build, even if every tracing part is broken (for example, a future go version that the parsing does not understand). A misused trace command (a bad flag, an unknown subcommand) fails with a non-zero exit. On runtime errors (a malformed `TRACEPARENT`, an unwritable directory, an unreachable collector) trace commands print a warning on stderr and exit 0, and `begin` and `end` print the unchanged `TRACEPARENT`. A `begin` that finds its own span still open from a crashed run with the same `GOBUILDD_TRACE_KEY` warns and restarts it. See `docs/adr/0007-trace-context-in-traceparent-spans-in-a-spool.md`.

### toolexec spans

With `GOBUILDD_TRACE` set (any non-empty value), [`gobuildd toolexec`](#toolexec-wrapper) writes each tool run to the trace session as one span, a child of the current `TRACEPARENT`, using the trace variables above. Wrap the build in a span so the tool spans have a parent and get exported with it:

```sh
export GOBUILDD_TRACE=1 GOFLAGS="'-toolexec=gobuildd toolexec'"
gobuildd trace exec -n build -- go build ./...   # or begin / go build / end --export
```

A span is named `<tool> <package>`, such as `compile example.com/p`, or just `<tool>` when go gives no package (`TOOLEXEC_IMPORTPATH`). It carries `gobuildd.tool`, `gobuildd.package`, `gobuildd.action_id` (the action ID from `-buildid`, as `go` prints it, for compile and link), `gobuildd.output` and `gobuildd.exit_code`; a failed tool has status error. A package that hits the cache runs no compile, so it has no compile span. The `-V=full` version probes are not recorded, and without a `TRACEPARENT` nothing is recorded.

`GOBUILDD_TRACE_SKIP` takes a comma list of skip keys not to record: `tool.compile`, `tool.asm`, `tool.link`, `tool.cgo`, `tool.vet`, and `tool.other` for any other tool, e.g. `GOBUILDD_TRACE_SKIP=tool.vet,tool.other`.

A tracing failure never fails the tool and never reaches its stderr: go caches a compile's or link's output and replays it on every cache hit. Warnings are appended to `warnings.log` in the trace session directory (up to 64 KiB, then one "further warnings dropped" line), and `trace export` prints them on its own stderr and removes the file. Without a session directory they are dropped. Only a tool that cannot be started is reported on stderr, and that build fails anyway.

### GOCACHEPROG spans

With `GOBUILDD_TRACE` set (any non-empty value) and a `TRACEPARENT` in the environment, `gobuildd prog` records a `gocacheprog` span for its lifetime, a child of `TRACEPARENT`, and under it one span per cache operation. It writes them to the trace session on close, after the upload drain. Without either variable, prog reads no trace settings and writes nothing.

| Span | Skip key | Attributes |
| ---- | -------- | ---------- |
| `gocacheprog` | `cache.session` | none |
| `cache get` | `cache.get.hit`, `cache.get.miss` | `gobuildd.cache.result` (`hit` or `miss`); on a hit also `gobuildd.backend` (`local` or `remote`) and `gobuildd.size` |
| `cache put` | `cache.put` | `gobuildd.kind`, `gobuildd.size`, `gobuildd.upload` (`queued`, `skipped` by `GOBUILDD_SKIP_KINDS` or an earlier refusal, or `local_only` without a server) |
| `cache upload` | `cache.upload` | One span per upload batch: `gobuildd.batch_size` and the counts `gobuildd.uploaded`, `gobuildd.skipped` (the server refused the kind, in this request or while the object was queued) and `gobuildd.failed` (status error when not 0) |

A `cache upload` span has a span link to the `cache put` span of each object in its batch, so a backend can show which puts a request carried. Objects whose kind the server refused while they were queued are not sent but still count in the batch, as skipped; a batch of only such objects has its span too, without a request. With `cache.put` skipped it has no links. Each failed object is an `upload failed` span event with its `gobuildd.action_id`, `gobuildd.kind`, `gobuildd.size` and `exception.message`.

When the session has no remote backend, because `GOBUILDD_URL` is unset or a `GOBUILDD_SKIP_COMMANDS` rule matched, every `cache get` and `cache put` span also carries `gobuildd.local_only` (a bool, `true`). It is a separate marker: `gobuildd.cache.result` and `gobuildd.upload` keep their meaning.

Every span but `gocacheprog` and `cache upload` carries `gobuildd.action_id`, the 20-character form go uses as the first part of a compile's `-buildid`, so a miss and the compile that follows it share it. `GOBUILDD_TRACE_SKIP` takes a comma-separated list of skip keys not to record, e.g. `GOBUILDD_TRACE_SKIP=cache.get.hit,cache.upload`; by default all are recorded. go does not cache prog's stderr, so a tracing failure is a warning there: prog's answers to go and its stats line do not change.

## Entry kinds

gobuildd recognizes what each uploaded object is from its first bytes:

| Kind      | What it is |
| --------- | ---------- |
| `index`   | go's package or module index, a parsed summary of a source directory. Its key includes absolute paths and file modification times, so it almost never hits after a fresh checkout or on another machine. |
| `archive` | A compiled package. |
| `testlog` | The input log of a cached test result. |
| `empty`   | A zero-size object, mostly compile output that printed nothing. |
| `other`   | Everything else, such as test output and cgo or cover files. |

`GOBUILDD_SKIP_KINDS` takes a comma-separated list of kinds, `none` or `all`, and means the same on both sides: the client keeps those kinds local, and the server refuses them. The default `index` keeps package indexes off the server, since uploading them costs bandwidth and other machines cannot use them. They still hit locally. On the server, `all` stops all uploads without stopping gets. An unknown name makes `gobuildd` exit with an error at startup.

Only uploads are classified: a get carries only the action ID, so lookups are counted as before. See `docs/adr/0004-entry-kinds-recognized-on-put-index-skipped-by-default.md` and `docs/research/go-cache-entry-kinds.md`.

### Skipping the remote by parent command

`GOBUILDD_SKIP_COMMANDS` addresses the other half of the index problem: the gets. A plain `go list` looks up index entries that no other machine can use, but the kind skip cannot stop those lookups because a get carries only the action ID. At session start, prog reads its parent process's command line and matches it against the rules. When a rule matches, the session bypasses the remote backend for both gets and puts; the local disk stays active, so repeated `go list` runs on the same machine still hit locally.

Rules are comma-separated RE2 regexes matched against the parent command as one line: the executable's base name, then its arguments, joined with single spaces. On Windows the base name is lowercased and a trailing `.exe` is stripped, so a rule written for `go` matches `GO.EXE`. A rule starting with `!` is negative: it matches but does not skip. The first matching rule decides, and no match means the remote is used as usual. `none` disables the feature; an invalid regex makes `gobuildd` exit at startup, naming the rule.

The default is `!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`. It skips a plain `go list`, whose entries never hit elsewhere, but not `go list -export` or `go list -compiled`, which compile packages and produce archive entries other machines can use. `go/packages` passes `-export=false` and `-compiled=false` explicitly, so metadata-only loads from gopls and staticcheck stay in the skip path.

Limitations:

- On platforms other than Linux, Windows and macOS the parent process cannot be read, so no command is ever skipped. Set `GOCACHEPROG=` to disable the cache program entirely there.
- A failure to read the parent process (it already exited, or the permission is missing) degrades silently to no skip. With tracing on, the session span records a `parentproc failed` event.
- The default rule does not match `go -C dir list`, because `-C` precedes the subcommand. Add a rule if you need it.
- A regex cannot contain a literal comma (write `\x2c`), nor `{}` quantifiers, and no rule can match an executable whose name starts with `!`.
- The default exclusion covers `-export`, `-export=true` and the same forms of `-compiled`, not the `=1` or `=t` spellings of a Go bool flag.
- An argument containing a space makes the joined line ambiguous.

A match sets `gobuildd.skip_command` on the `gocacheprog` session span to the text of the rule that matched. See `docs/adr/0009-skip-remote-by-parent-command.md`.

Pushes use replace semantics with the grouping key `job="gobuildd"`, `instance="<hostname>"`. Scrape the Pushgateway with `honor_labels: true` so these labels are kept:

```yaml
scrape_configs:
  - job_name: pushgateway
    honor_labels: true
    static_configs:
      - targets: ["pushgateway.intranet:9091"]
```

Pull and push can be enabled together and report the same counters from one registry. Prometheus then stores every series twice: once from `/metrics` (with your scrape job's `job` and `host:port` as `instance`) and once from the Pushgateway (`job="gobuildd"`, `instance="<hostname>"`). Summing across both doubles the numbers. Either pick one source for dashboards and alerts and filter on its `job` label, or drop one copy at scrape time with a `metric_relabel_configs` rule that drops `gobuildd_.*` on the job you do not use.

## Cleanup

gobuildd never deletes cache entries.

- **Server (shared mode):** the served directory is the host's own GOCACHE, so go's built-in trimming applies. go removes entries unused for 5 days, at most once a day, whenever go runs on the host without `GOCACHEPROG`. Server hits refresh an entry's modification time (at most once an hour, as go does), so entries CI keeps using are not trimmed. If the host rarely runs go, run `go clean -cache` from time to time, or schedule a periodic `go build` on the host so trimming happens. Note that `go clean -cache` empties the whole cache.
- **Server (private mode):** go's trimming does not apply to a private cache dir. Delete the directory periodically to reclaim space.
- **Client (private mode):** go does not trim a cache it reaches through `GOCACHEPROG`, so the private cache dir grows without bound. Ephemeral runners can ignore this. On long-lived runners, delete the directory periodically (for example weekly, from cron, while no build is running). The next builds refill it from the server.
- **Client (shared mode):** the cache dir is the machine's own GOCACHE, so go's built-in trimming applies whenever go runs there without `GOCACHEPROG`.

## Releases

Pushing a `v*` tag runs goreleaser in GitHub Actions. It builds `CGO_ENABLED=0`, `-trimpath` binaries of `gobuildd` and `gobuildd-server` for linux, darwin and windows on amd64 and arm64, publishes them as one archive per binary (`gobuildd_<version>_<os>_<arch>` and `gobuildd-server_<version>_<os>_<arch>`) with `checksums.txt` and `install.sh` as a GitHub release, and pushes a multi-arch image holding only the server to `ghcr.io/yanang007/gobuildd-server`.

To try the release build locally:

```sh
goreleaser release --snapshot --clean
```
