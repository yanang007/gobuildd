# GoBuild.d - Go Build Distributed

English | [简体中文](README.zh-CN.md)

GoBuild.d (`gobuildd`) speeds up Go builds in CI. The `d` stands for distributed: build work is shared across machines through a remote build cache and, for selected packages, [remote compile dispatch](#remote-compile-dispatch).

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

On Linux or macOS, run

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
```

On Windows, run this in Windows PowerShell 5.1 or PowerShell 7

```powershell
Invoke-RestMethod https://github.com/yanang007/gobuildd/releases/latest/download/install.ps1 | Invoke-Expression
```

Both installers select the archive for the current OS and architecture (amd64 or arm64), verify its SHA-256 against the same release’s `checksums.txt`, and install `gobuildd`. They print the version, absolute file paths and commands to set `GOCACHEPROG` and `GOFLAGS` in your shell. They leave your Go settings unchanged. If you already use `GOFLAGS`, merge the flags you need before running the printed commands.

| Variable      | Default                                 | Meaning                                    |
| ------------- | --------------------------------------- | ------------------------------------------ |
| `SERVER`      | unset                                   | Set to `1` to install `gobuildd-server` instead |
| `VERSION`     | latest                                  | Release to install, e.g. `v1.2.3`          |
| `INSTALL_DIR` | `/usr/local/bin` on Linux/macOS, `%LOCALAPPDATA%\Programs\gobuildd\bin` on Windows | Install directory (uses `sudo` if needed on Linux/macOS) |
| `NO_MODIFY_PATH` | unset | Set to `1` on Windows to skip PATH updates. |
| `GITHUB_URL`  | `https://github.com/yanang007/gobuildd` | Base URL, e.g. an internal mirror          |

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh \
  | VERSION=v1.2.3 INSTALL_DIR="$HOME/.local/bin" sh
```

The default Windows install needs no administrator privileges. It adds the install directory to your user and current PowerShell session `PATH` once, even across upgrades. Setting `INSTALL_DIR` or `NO_MODIFY_PATH=1` leaves both unchanged.

For a default Windows client install (v0.12.0 or later), the printed commands typically look like this

```powershell
$env:GOCACHEPROG="gobuildd prog"
$env:GOFLAGS="-trimpath -toolexec=$env:LOCALAPPDATA\Programs\gobuildd\bin\gobuildd-mock\compile.exe"
```

Use the commands printed by the installer. It prints the full path in `GOCACHEPROG` if `PATH` doesn't resolve `gobuildd` to the installed client. It also adjusts `GOFLAGS` for custom directories and paths with spaces.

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
| `GOBUILDD_NODE_TAG`      | unset                         | A name for this node or repository, such as `ci-linux/backend`, sent as the `Gobuildd-Node-Tag` header. The server records it as the `node_tag` label on its metrics and in its error logs. Letters, digits, `.`, `_`, `-` and `/`, at most 128 bytes. Anything else is a configuration error naming the variable: `gobuildd prog` exits at startup, a `gobuildd trace` command exits 2, and `gobuildd toolexec`, with tracing or dispatch on, runs no tool and exits 2. |
| `GOBUILDD_TIMEOUT`       | `2s`                          | Remote get timeout: how long to wait for the server's response headers. Reading the body is bounded separately (30s). |
| `GOBUILDD_DRAIN_TIMEOUT` | `60s`                         | How long the client waits for pending uploads when the go command ends. |
| `GOBUILDD_QUIET`         | unset                         | Set to `1` to silence the stats line. |
| `GOBUILDD_WRITE_BUFFER_BYTES` | `16777216` | Maximum write buffer in bytes per concurrent GOCACHEPROG put (16 MiB). The decoder batches small Base64 chunks before writing the file and computing SHA-256. The buffer is capped at the decoded size. Bodies up to 1 KiB bypass it. Set to `0` to disable buffering. |
| `GOBUILDD_SKIP_KINDS`    | `index`                       | Entry kinds to keep local and never upload (see [Entry kinds](#entry-kinds)). |
| `GOBUILDD_SKIP_COMMANDS` | see below                     | Comma-separated RE2 regexes matched against the parent process command line. A match bypasses the remote backend (local disk stays active). `!` prefix is a negative rule; first match wins. `none` disables. Default: `!^go list .*-(export\|compiled)(=true)?( \|$),^go list( \|$)` — skips plain `go list` but passes through `go list -export` / `-compiled`. See [ADR 0009](docs/adr/0009-skip-remote-by-parent-command.md). |
| `GOBUILDD_UPLOAD_BATCH_ITEMS`  | `256`      | Most objects in one upload request. |
| `GOBUILDD_UPLOAD_BATCH_BYTES`  | `16777216`  | Most content bytes in one upload request (16 MiB). |
| `GOBUILDD_UPLOAD_SMALL_MAX`    | `8388608`  | Objects of at least this many bytes (8 MiB) are uploaded alone instead of batched. |
| `GOBUILDD_UPLOAD_BATCH_DELAY`  | `10ms`     | Longest an object waits for its batch to fill before the batch is sent anyway. |
| `GOBUILDD_UPLOAD_CONCURRENCY`  | `4`        | Upload requests in flight at once. |
| `GOBUILDD_UPLOAD_BUFFER_BYTES` | `67108864` | Bytes waiting for upload (64 MiB) before go's puts block until uploads catch up. |
| `GOBUILDD_UPLOAD_TIMEOUT`      | `30s`      | Timeout for one batch, including the reference check and any body upload. |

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

Upgrade the server first. A server still using the previous 4 MiB batch limit can reject larger multi-object batches with HTTP 413.

For each in-flight put, prog keeps the Base64 text (about 4/3 of the object size) and decodes it while writing the local file. The upload buffer controls queued file sizes after storage, so it does not bound this memory.

Durations are a Go duration (`500ms`, `1m`) or plain seconds (`1.5`). Counts and byte sizes are plain positive integers (`4194304`, not `4MiB`). An invalid or non-positive value makes `gobuildd` exit with an error at startup instead of falling back to the default.

### Behavior when the server is slow or down

- **Lookups:** a remote get that fails, or whose response does not start within `GOBUILDD_TIMEOUT`, counts as a miss, and go compiles the object itself. After 3 consecutive remote failures, the client skips the server for the rest of that go command. The next go command starts a new client and tries again.
- **Verification:** downloads are checked against their sha256 output ID. A corrupted object counts as a miss.
- **Uploads:** objects go compiles are written to the local directory first and go continues at once. Uploads run in the background, batched so that a build's many small objects take few requests: a batch is sent once it holds `GOBUILDD_UPLOAD_BATCH_ITEMS` objects or `GOBUILDD_UPLOAD_BATCH_BYTES` bytes, or `GOBUILDD_UPLOAD_BATCH_DELAY` after its first object, and objects of at least `GOBUILDD_UPLOAD_SMALL_MAX` bytes go alone. At most `GOBUILDD_UPLOAD_CONCURRENCY` (4) batches run at a time, each limited to `GOBUILDD_UPLOAD_TIMEOUT` (30s). When more than `GOBUILDD_UPLOAD_BUFFER_BYTES` wait, go's next put waits for room. A failed upload is counted in `upload_fail` and never fails the build.
- **Refused kinds:** a server that does not accept a kind answers `skipped` for that object. The client counts it in `skip` and `rejected`, not in `upload_fail`, never trips the breaker on it, and stops uploading that kind for the rest of the go command.
- **End of the go command:** the client waits up to `GOBUILDD_DRAIN_TIMEOUT` (60s) for pending uploads (`drain=` in the stats line), then drops whatever is left.

## Server

Run `gobuildd-server --env-file PATH` or set `GOBUILDD_ENV_FILE`. The flag takes precedence. With neither set, the foreground server looks for `gobuildd/server.env` under the user configuration directory (Linux `$XDG_CONFIG_HOME` or `~/.config`, macOS `~/Library/Application Support`, Windows `%AppData%`), then under the system configuration directory (`/etc`, `/Library/Application Support`, `%ProgramData%`). It logs the absolute path and initializes a missing explicit file or the user file with foreground defaults (`:8080`). If creation fails it warns and continues. An unreadable or malformed existing file stops startup.

Process environment variables override dotenv values, which override built-in defaults. Only use trusted files. They may also set Go and OpenTelemetry variables. Single-quote literal dollar signs, Windows paths and regular expressions, for example `GOBUILDD_TOKEN='a$b'`. Never put secrets into a shared template. Restart to apply changes. The client ignores this file.

### Windows services

In an elevated PowerShell session, set `$env:SERVER = '1'` and `$env:INSTALL_DIR = Join-Path $env:ProgramFiles 'gobuildd'` before running the installation script. Keep the directory writable only by administrators. Use the installed path directly, as a custom directory is not added to PATH.

```powershell
$server = Join-Path $env:INSTALL_DIR 'gobuildd-server.exe'
& $server service install --start
& $server service status
Get-WinEvent -ProviderName gobuildd-server -MaxEvents 10
```

The default account is LocalService. For an existing service account, pass `--user DOMAIN\name` and supply `GOBUILDD_SERVICE_PASSWORD` only to the installer process if required. Never store it in server.env. Configuration, cache and scratch data live under `%ProgramData%\gobuildd`. Ensure pre-existing settings are readable by the service account alone and administrators. To upgrade, stop the service before replacing the executable, then start it again.

### macOS services

As the logged-in user, run `gobuildd-server service install --user-service --start` for a LaunchAgent with logs in `~/Library/Logs/gobuildd-server.{out,err}.log`. Use `sudo gobuildd-server service install --user builder --start` for a boot-time LaunchDaemon with logs in `/var/log`, configuration under `/Library/Application Support/gobuildd` and cache under `/Library/Caches/gobuildd`. Use an existing account and the same scope for subsequent commands.

### Service management

Install the binary in a stable, administrator-controlled directory first. On Linux with systemd, choose one of these commands. Replace `builder` with an existing account.

```sh
sudo gobuildd-server service install --user builder --start
gobuildd-server service install --user-service --start
```

System services start at boot. A user unit starts with the user's systemd manager. Add `--user-service` to every command for that scope. Omit `--start` to register only. The system file is `/etc/gobuildd/server.env` and the private cache is `/var/cache/gobuildd/cache`. User services use the user's configuration and cache directories. Read logs with `journalctl -u gobuildd-server` (add `--user` for a user unit).

Installation records the current executable and an absolute configuration path. Select a trusted file with `service install --env-file PATH` or `GOBUILDD_ENV_FILE`. New service files listen on `127.0.0.1:8080` with private caching and execution disabled by default. Existing files keep their settings, including any wildcard listener. Check permissions and configure authentication before enabling remote access. The account must be able to read the file and write the cache. To share an initialized GOCACHE, run as its owner and remove the private directory setting or point it at that GOCACHE.

Use `gobuildd-server service status` (exit 0 when running), `start`, `stop`, `restart` or `uninstall`. Check HTTP readiness separately at `/healthz`. Stop, replace the executable in place and start to upgrade. Installing again keeps the registered paths and account. On Linux this also enables startup again if it was disabled. Uninstall before changing accounts or paths. Uninstall retains the executable, configuration and data.

### Install

On Linux or macOS, use the same script to install the separate `gobuildd-server` binary.

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | SERVER=1 sh
```

You can also run the [Docker image](#run-with-docker).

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
| `GOBUILDD_TOKEN`         | unset                                      | If set, `/cache/*` requires `Authorization: Bearer <token>`. If unset, the server logs a warning and accepts anonymous reads and writes. |
| `GOBUILDD_METRICS_PULL`  | unset                                      | Set to `1` to serve Prometheus metrics on `/metrics`. |
| `GOBUILDD_PUSHGATEWAY`   | unset                                      | Pushgateway URL. If set, metrics are pushed periodically and once more on shutdown. |
| `GOBUILDD_PUSH_INTERVAL` | `15s`                                      | Push period. |
| `GOBUILDD_SKIP_KINDS`    | `index`                                    | Entry kinds refused on upload (see [Entry kinds](#entry-kinds)). Gets are not affected. |
| `GOBUILDD_UPLOAD_BATCH_ITEMS` | `256`                                 | Most objects the server accepts in one upload request; more is refused with `413`. Same variable and default as the client. |
| `GOBUILDD_UPLOAD_BATCH_BYTES` | `16777216`                             | Most content bytes the server accepts in one upload request, `413` beyond. A request holding a single object may be larger. |
| `GOBUILDD_EXEC` and `GOBUILDD_EXEC_*` | unset                         | The remote executor used by remote compile dispatch; see [Remote executor](#remote-executor). |
| `OTEL_EXPORTER_OTLP_ENDPOINT` and other `OTEL_*` | unset              | Request spans exported over OTLP/HTTP; see [Server spans](#server-spans). |
| `GOBUILDD_SERVER_TRACE_SKIP` | `cache`                                | Comma-separated request groups that get no span: `cache`, `exec`, or `none` to trace both; see [Server spans](#server-spans). |

The server does not terminate TLS. Put it behind a reverse proxy if traffic needs encryption.

### Endpoints

- `PUT /cache/batch-ref`, `PUT /cache/batch` and `POST /cache/batch-get`: the cache API (token-protected when `GOBUILDD_TOKEN` is set). Every request carries a batch of objects; see `internal/wire` for the format and `docs/adr/0005-batched-wire-and-client-upload-queue.md`.
  - `PUT /cache/batch-ref` receives a JSON array of action IDs, output IDs, sizes and kinds for every batch. The server commits the action entry immediately for available content and can refuse skipped kinds. Only `need_body` items go to the multipart upload. A server without this route gets the full batch. Reference hits count as successful uploads with zero content bytes transferred.
  - `PUT /cache/batch` takes a `multipart/mixed` body, one part per object with its metadata in `Gobuildd-Action-Id`, `Gobuildd-Output-Id`, `Gobuildd-Size` and optionally `Gobuildd-Kind` part headers. It answers `200` with a JSON array holding one result per object, in order: `stored`, `skipped` (kind refused, named in `kind`), `corrupt` (content does not match its size or output ID), `rejected` (malformed IDs) or `error` (a server-side write failure such as a full disk).
  - `POST /cache/batch-get` takes a JSON array of hex action IDs (at most 1024) and answers `200` with a `multipart/mixed` body: a JSON manifest of the hits, then one part per hit. IDs not in the manifest are misses.
  - A malformed request as a whole is `400`, one over the batch limits `413`. The server handles parts in order, so objects before the offending part may already be stored. The client counts a `413` as an upload failure but does not trip its breaker on it, since the server is healthy; a `413` means the client's batch limits are larger than the server's.
- `/exec/*`: the remote executor, when `GOBUILDD_EXEC=1` (token-protected like `/cache/*`): `POST /exec/missing`, `PUT` and `GET /exec/blob/{digest}`, `POST /exec/execute` and `GET /exec/status`. Blob uploads require the exact `Content-Length`, including `0` for an empty input. The server verifies the byte count and SHA-256. See the `executor` package and ADR 0010 for the JSON messages.
- `GET /healthz`: liveness, no token.
- `GET /metrics`: Prometheus metrics when `GOBUILDD_METRICS_PULL=1`, no token.

The Go `cache.Backend` API has two batch methods. `Get` looks up actions or outputs, optionally returning metadata only. `Put` stores content with or without an action ID, or binds an action ID to existing content. The HTTP cache protocol is unchanged. `cache/remote` returns `cache.ErrUnsupported` per item for standalone output reads and writes.

### Metrics

| Metric                              | Labels |
| ----------------------------------- | ------ |
| `gobuildd_requests_total`           | One per object of a batch. `op` (`get`, `put`); `result`: `hit`, `miss` on get, and the per-object put results `stored`, `skipped`, `corrupt`, `rejected`, `error`; `kind` of a put object, empty for gets and when not yet known |
| `gobuildd_bytes_total`              | Object content bytes; `direction` (`sent` on get hits, `received` on stored puts) |
| `gobuildd_request_duration_seconds` | One per HTTP request; `op` |
| `gobuildd_batch_size`               | Objects per HTTP request; `op`. A request refused before its first object counts as 0. |
| `gobuildd_exec_actions_total`       | One per executed action. `tool` (`compile`); `go_version`, such as `go1.25.12`, `invalid` when the client's is malformed; target `goos` and `goarch`; `result`: `ok` or a failure status such as `compile_error`, `no_toolchain`, `rejected_resources`, `queue_timeout`, `exec_failed` |
| `gobuildd_exec_duration_seconds`    | Time per action phase; `tool`, `go_version`, `phase`: `queue` (waiting for resources), `stage` (copying inputs), `run` (compile) |
| `gobuildd_exec_input_bytes_total`   | Input bytes count once per read at the actual `source`, either `gocache` (server cache) or `cas` (scratch). `upload` counts bytes received from clients separately. Probes and output downloads are excluded. |
| `gobuildd_exec_resource_in_use`, `gobuildd_exec_resource_capacity` | Abstract resource units held and available, one series per `dimension`; no `node_tag` |
| `gobuildd_exec_queue_length`        | Actions waiting for resources; no `node_tag` |

Every metric except the remote executor gauges also has a `node_tag` label: the client's `GOBUILDD_NODE_TAG`, empty when the client sets none, and `invalid` when the header is malformed. Each distinct tag adds its own series, so pick tags with a bounded set of values, such as runner groups or repositories, not per-job IDs.

When neither pull nor push is enabled, no metrics are collected.

## Toolexec wrapper

`gobuildd toolexec` is a [`-toolexec`](https://pkg.go.dev/cmd/go#hdr-Build_flags) wrapper that build tracing builds on. It runs every tool go starts (compile, link, ...) with the same arguments, environment, input, output and exit code, and forwards each tool's `-V=full` version line unchanged, so builds with and without it compute the same action IDs and share one cache. gobuildd never sets `GOFLAGS` for you, except with `gobuildd trace exec --go` (see [Build tracing](#build-tracing)):

```sh
export GOFLAGS="'-toolexec=gobuildd toolexec'"
# with a path that contains spaces:
export GOFLAGS="'-toolexec=\"C:/Program Files/gobuildd/gobuildd.exe\" toolexec'"
```

go splits `GOFLAGS` into flags at spaces unless a flag is quoted, so the whole `-toolexec=...` flag needs its own quotes inside the variable.

When `gobuildd toolexec` receives an `@file` argument, it uses `GOVERSION` from the calling Go command to decode the file. If you invoke the wrapper manually with a response file, set `GOVERSION` to the version of Go that wrote it. A missing or invalid version causes exit code 2 before the tool runs. Inline arguments require no version.

**Windows wrapper.** Clients from v0.12.0 onward can run `toolexec` directly when named `compile.exe`. On install or upgrade, the PowerShell installer copies `gobuildd.exe` to `gobuildd-mock\compile.exe` under the install directory. Use the printed `-toolexec` flag pointing directly at this copy. Leave off the `toolexec` subcommand and keep `gobuildd-mock` off `PATH`. Linux and macOS use `gobuildd toolexec` directly.

**Windows limitation.** With a `-toolexec` wrapper, go passes long tool arguments in `@` response files only when the wrapper program is named `compile`, `link`, `cgo`, `asm` or `cover` ([golang/go#70046](https://github.com/golang/go/issues/70046)). With `gobuildd toolexec` set in `GOFLAGS` yourself, a package whose compile command line exceeds Windows' 32 KiB limit then fails with `The filename or extension is too long`. That needs a package with many files under a long path, such as a large generated SDK package (about 130 files) in a module cache path of over 100 characters. Keep `GOMODCACHE` and the checkout path short. `gobuildd trace exec --go` avoids this: when it adds `-toolexec` itself, on every OS, it runs an alias of the gobuildd binary named `compile` (`compile.exe` on Windows) in `<user cache dir>/gobuildd/toolexec/<key>/`, where `<key>` changes with the gobuildd binary, so go uses response files. The alias runs `toolexec` directly, with the tool path as its first argument. A `-toolexec` already in `GOFLAGS` is left as it is. When the alias cannot be created, it prints a one-line note and runs gobuildd itself. Each tool run also costs about 55 ms more. See `docs/research/toolexec-windows.md`.

With tracing, remote dispatch and serial compilation off, the wrapper expands response files and runs the tool without parsing its invocation.

### Limit concurrent local compiles

To reduce peak memory use, group large packages that should take turns compiling within one Go command. With the wrapper enabled, set the following variables before running your build.

```sh
export GOBUILDD_SERIAL_PACKAGES='!^example[.]com/a/small$,^example[.]com/(a|b)/,^example[.]com/(c|d)/'
export GOBUILDD_SERIAL_TIMEOUT=10m
```

Each positive comma-separated RE2 rule defines a group. The first matching rule wins. Here `a/foo` and `b/bar` under `example.com` share a lock. Packages under `c` and `d` share a separate lock and may run alongside them. The leading `!` excludes `example.com/a/small`. Matching uses the same import paths as remote dispatch, including removal of the ` [p.test]` suffix. Unset, empty, `none` or only spaces and commas disables grouping.

Only local `compile` runs participate, including fallbacks from remote dispatch. Each Go command has its own locks under its temporary work directory. Waiting wrappers occupy Go parallelism slots. With tracing on, the tool span records the total wait in `gobuildd.serial.wait_ms`. The `compile started` event marks when the compiler process starts, even if the wait timed out.

`GOBUILDD_SERIAL_TIMEOUT` is a positive duration (default `10m`). Each lock handoff restarts the waiters' timers. There is no FIFO ordering or total wait limit. After a full interval without progress a waiter compiles unlocked, so several packages may start together. Invalid serial settings, an unrecognized work directory or lock errors also allow compilation to proceed. Warnings go to the trace session's `warnings.log` when available.

## Remote compile dispatch

`gobuildd toolexec` can send the `compile` of selected packages to a remote executor on a bigger machine, so a few large packages stop running small CI runners out of memory. It is offloading, not distributed compilation: there is one remote executor URL and no scheduler. The dispatched output is byte-identical to a local compile, and `-V=full` is forwarded unchanged, so dispatched and local builds share one cache. The design is in [ADR 0010](docs/adr/0010-remote-compile-dispatch.md).

The remote executor is built into `gobuildd-server` and is off unless `GOBUILDD_EXEC=1`.

### Client

```sh
export GOFLAGS="-trimpath '-toolexec=gobuildd toolexec'"
export GOBUILDD_DISPATCH_PACKAGES='^example\.com/big(_test)?$'
export GOBUILDD_EXEC_URL=http://exec.intranet:8080   # defaults to GOBUILDD_URL
```

| Variable                     | Default          | Meaning |
| ---------------------------- | ---------------- | ------- |
| `GOBUILDD_DISPATCH_PACKAGES` | empty (off)      | Comma-separated RE2 rules matched against each compile's import path, with the same syntax as `GOBUILDD_SKIP_COMMANDS`: a `!` prefix makes a rule negative, the first match wins, `none` disables. The import path is `TOOLEXEC_IMPORTPATH` with its ` [p.test]` suffix removed, so `^example\.com/big$` matches the package and its internal test compile, `^example\.com/big(_test)?$` also matches the external test package, and `example\.com/big\.test` is the test main. Empty, `none` or only commas and spaces keeps toolexec's zero-cost exec path. With dispatch on, an invalid dispatch setting, such as a bad rule, `GOBUILDD_DISPATCH_TIMEOUT=bad` or a bad `GOBUILDD_NODE_TAG`, is a configuration error naming the variable: `gobuildd prog` fails at startup, and `gobuildd toolexec` runs no tool and exits 2, so the build stops at its first tool instead of compiling everything locally. |
| `GOBUILDD_EXEC_URL`          | `GOBUILDD_URL`   | The remote executor's base URL. `GOBUILDD_TOKEN` and `GOBUILDD_NODE_TAG` are sent as for the cache. |
| `GOBUILDD_DISPATCH_TIMEOUT`  | `10m`            | Total dispatch timeout for one compile. The server limits resource waits to 90% of this duration. |
| `GOBUILDD_DISPATCH_QUEUE_TIMEOUT` | empty (off) | Optional shorter limit on time spent waiting for server resources, e.g. `500ms` or `2s`. Once the server grants resources, the queue timer stops. |
| `GOBUILDD_EXEC_DEBUG_RECORD` | unset            | A directory for exec debug output. Every action that ran remotely is recorded there with all its input blobs and its result, which is enough to replay it against an empty server. Recording problems go to the trace session's `warnings.log`. |

**Requirements.** The client must build with `-trimpath`: without it the output names absolute source paths and cannot match a local build, so nothing is dispatched. go must run the tools through `gobuildd toolexec` (`-toolexec`). The remote executor needs a Go toolchain whose `compile -V=full` equals the client's exactly, down to the patch release.

### What falls back

Any failure compiles locally instead, and nothing is written to the tool's output: go caches a compile's output and replays it on every cache hit (ADR 0006). The remote executor decides whether a failure allows it. A compile error never falls back: a local compile would fail the same way, so the error is printed as go prints a local one. An invalid dispatch setting does not fall back either: it is a configuration error (see `GOBUILDD_DISPATCH_PACKAGES` above).

| Reason | Cause |
| --- | --- |
| `no_toolchain:<version>` | The remote executor has no toolchain with the client's `-V=full`. The server logs the version to install, once per version. |
| `rejected_resources` | The package's demand is above the remote executor's capacity in some dimension. |
| `queue_timeout` | The server removed the compile from the queue when its resource wait expired. The client compiles locally. |
| `exec_failed` | compile was killed by a signal on the remote executor (OOM, limits) or could not start. |
| `missing_inputs` | Inputs were still missing after one more upload. |
| `internal_error` | Staging failed, the disk is full, or another server error. |
| `network` | The remote executor could not be reached, answered 5xx or something unreadable, or the timeout ran out. |
| `no_trimpath`, `outside_trimpath` | The build has no `-trimpath`, or a source file is outside every `-trimpath` prefix. |
| `unknown_flag:<flag>`, `unsupported_flag:<flag>`, `response_file` | The compile uses a flag gobuildd does not know or cannot map. A newer Go with new flags falls back until gobuildd learns them. `gobuildd toolexec` expands `@` response files before planning a compile, so `response_file` only appears if an `@` argument is left after expansion, which should not happen. |

Every compile span of a traced build (see [Build tracing](#build-tracing)) carries `gobuildd.dispatch`: `remote`, `local` (not selected) or `fallback:<reason>`. The stats line of `gobuildd prog` ends with the counts of the go command, for example:

```
gobuildd: get=812 ... upload_kinds(skipped/uploaded)=archive:0/6 dispatch=12 fallback=3(no_toolchain:go1.25.12)
```

With several reasons the counts are given per reason, most frequent first: `fallback=5(no_toolchain:go1.25.12=3,exec_failed=2)`. The fields appear only when `GOBUILDD_DISPATCH_PACKAGES` is set.

### Remote executor

```sh
GOBUILDD_EXEC=1 \
GOBUILDD_EXEC_RESOURCES=cpu=32,mem=64 \
GOBUILDD_EXEC_DEMAND='^example\.com/big$=>cpu=8,mem=32;^example\.com/=>cpu=2,mem=4' \
gobuildd-server
```

The built-in executor looks up inputs by SHA-256 in the server cache first, then in private scratch storage. The server cache is the host GOCACHE when `GOBUILDD_SHARE=1`. The client uploads only missing inputs. Uploaded inputs and raw compiler outputs go to scratch. A standalone executor using the Go API can use a single scratch store for everything.

For eligible pure Go packages, the executor stores the finalized archive in the server cache by output ID before Go supplies an action ID. If either side skips `archive` or the cache write fails, the executor keeps the original bytes in scratch. The client appends each output's `queries` to its download URL. For a referenced archive, the server restores the compiler's original build ID only in the download stream. The client checks the original digest.

Go then finishes its normal cache put. The separate `/cache/batch-ref` request binds Go's action ID to the same finalized bytes by output ID. Even through a different URL, a destination that already holds the archive needs only metadata. Missing files are uploaded normally.

Each compile runs in its own directory with copies of its inputs and an environment that holds only the target settings (`GOOS`, `GOARCH`, `GOAMD64`, `GOARM`, `GOEXPERIMENT` and the like). A dispatch from another OS is a cross compile on the remote executor, so any client OS can use any server OS.

**Resources.** Capacity and demand are abstract, unitless numbers in dimensions the operator names, because how much memory a package's compile needs is known from experience, not measurable up front. A compile starts only when every dimension of its demand fits what is free. Otherwise it waits in FIFO order, so a large compile is not starved by smaller ones behind it. A demand above the capacity is rejected at once. When the client disconnects, for example because its job was cancelled, the compile is killed, its resources are freed and its directory is removed.

**Toolchains.** The server has no internet access and downloads nothing. It probes each `compile` it finds with `-V=full` and logs the toolchains before its `listening on` line. A version found in several places resolves to the path that sorts first.

| Variable | Default | Meaning |
| --- | --- | --- |
| `GOBUILDD_EXEC` | unset | `1` serves the remote executor under `/exec/`, with the cache's token and node tag. |
| `GOBUILDD_EXEC_DIR` | `gobuildd-exec` next to the cache dir | The scratch store (`cas/`) and the action directories (`actions/`, emptied at startup). |
| `GOBUILDD_EXEC_CAS_BYTES` | `10737418240` (10 GiB) | Soft limit on distinct content bytes in scratch. Least recently used blobs are evicted first. The newest blob is kept even if it alone exceeds the limit. |
| `GOBUILDD_EXEC_GOROOTS` | empty | Comma-separated GOROOT globs searched for toolchains, for example `/opt/go/*`. |
| `GOBUILDD_EXEC_DEFAULT_GOROOTS` | `1` | Also search the default places: mise installs, `~/sdk/go*`, `GOTOOLCHAIN` modules in `GOMODCACHE` (`golang.org/toolchain@v0.0.1-go*`) and `/usr/local/go`. `0` turns this off. |
| `GOBUILDD_EXEC_RESOURCES` | `cpu=<number of CPUs>` | Capacity: `name=n,…`. |
| `GOBUILDD_EXEC_DEMAND` | empty | Rules mapping import paths to demand, `regex=>name=n,…;regex=>…`. The patterns use the shared rule syntax and the first match wins; `none` means no rules. Write a `,` or `;` in a pattern as `\x2c` or `\x3b`. |
| `GOBUILDD_EXEC_DEFAULT_DEMAND` | one unit of every dimension | Demand of a package no rule matches. Every demand must name only dimensions of the capacity. |

`GET /exec/status` reports the capacity, the resources in use, the queue length and the number of action directories.

### Toolchains in a container

The image has no Go. Give it toolchains in one of two ways, and set `GOBUILDD_EXEC_GOROOTS` to their GOROOTs. The remote executor needs only each toolchain's `pkg/tool` directory.

A multi-stage image that copies from the official `golang` images:

```dockerfile
FROM golang:1.25.12 AS go1.25.12
FROM golang:1.26.0 AS go1.26.0

FROM ghcr.io/yanang007/gobuildd-server:latest
COPY --from=go1.25.12 /usr/local/go/pkg/tool /opt/go/1.25.12/pkg/tool
COPY --from=go1.26.0 /usr/local/go/pkg/tool /opt/go/1.26.0/pkg/tool
ENV GOBUILDD_EXEC=1 \
    GOBUILDD_EXEC_GOROOTS=/opt/go/*
```

Or a persistent volume of toolchain directories, filled once from the same images:

```sh
docker volume create go-toolchains
for v in 1.25.12 1.26.0; do
  docker run --rm -v go-toolchains:/opt/go golang:$v \
    sh -c "mkdir -p /opt/go/$v/pkg && cp -r /usr/local/go/pkg/tool /opt/go/$v/pkg/"
done
docker run -d --name gobuildd --restart unless-stopped \
  --user "$(id -u):$(id -g)" \
  -v "$(go env GOCACHE)":/cache \
  -v go-toolchains:/opt/go:ro \
  -v /srv/gobuildd-exec:/exec \
  -e GOBUILDD_EXEC=1 -e GOBUILDD_EXEC_GOROOTS='/opt/go/*' -e GOBUILDD_EXEC_DIR=/exec \
  -e GOBUILDD_TOKEN=... \
  -p 8080:8080 \
  ghcr.io/yanang007/gobuildd-server:latest
```

In the image the default `GOBUILDD_EXEC_DIR` would be `/gobuildd-exec`, which the server cannot write, so mount a directory the `--user` owns and point `GOBUILDD_EXEC_DIR` at it. The multi-stage image needs the same `-v` and `-e GOBUILDD_EXEC_DIR` when it runs.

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
| `trace exec [--go] [--preset name[,name]]... [-n name] [-s service] [-k kind] [-a k=v]... -- cmd [args...]` | Runs `cmd` in a child of the current span (`-n` defaults to `cmd`, `-k` as for `begin`) with `TRACEPARENT` set to it, then closes the span with attribute `process.exit.code`, status error if it is not 0. Exports the session when the span is the outermost one, so nested `trace exec` calls and `trace exec` inside `begin`/`end` export once, at the top. Exits with `cmd`'s exit code (127 if it is not found, 126 if it is not executable, 1 if it cannot start for another reason, 128+n if signal n kills it); interrupt and terminate signals are forwarded to `cmd`, and the span is still closed and exported. `--preset` (repeatable, comma-separated) also puts a preset in `cmd`'s environment, so it reaches every go command that `cmd` starts, through sh, make or any other tool; `--go` is short for `--preset go`. The `go` preset sets `GOBUILDD_TRACE`, `GOCACHEPROG`, `GOBUILDD_SHARE` (shared mode, not with `GOBUILDD_DIR`), `GOBUILDD_TRACE_RUSAGE` and `GOBUILDD_TRACE_FILE=gobuildd-trace.jsonl` (without an exporter) where absent, and adds `-toolexec` to `GOFLAGS`, through the `compile` alias of gobuildd (see [Toolexec wrapper](#toolexec-wrapper)), for cache, tool and resource usage spans. A tool that overrides `GOFLAGS` or `GOCACHEPROG` for its go loses the tool or cache spans. Without a preset nothing else is set. |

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

Span attributes are typed in OTLP JSON. `process.exit.code`, `gobuildd.exit_code`, `gobuildd.size` (in bytes), `gobuildd.serial.wait_ms` and `gobuildd.batch_size` are ints (`intValue`, a decimal string as OTLP JSON writes 64-bit integers). Other attributes, including those from `-a` and `GOBUILDD_TRACE_ATTRS`, are strings (`stringValue`). With `GOBUILDD_TRACE_RUSAGE`, `gobuildd.cpu.user` and `gobuildd.cpu.system` are doubles (`doubleValue`) and `gobuildd.memory.peak` is an int.

| Variable | Meaning |
| -------- | ------- |
| `OTEL_SERVICE_NAME` | Service of new spans; `-s` overrides it. |
| `GOBUILDD_TRACE_ATTRS` | Attributes of new spans, `k=v,...`; `-a` adds or overrides. |
| `GOBUILDD_NODE_TAG` | Added to new spans as attribute `gobuildd.node_tag`. |
| `GOBUILDD_TRACE_KEY` | Any string, such as a job ID. The outermost span's ID, and without an incoming `TRACEPARENT` the trace ID, are derived from it, so a rerun of the same job finds its span. It also names the session directory. Inner span IDs are random. |
| `GOBUILDD_TRACE_SESSION_DIR` | Session directory used as is (with a warning if it is not empty). |
| `GOBUILDD_TRACE_BASE_DIR` | Parent of the session directories (default `<tmp>/gobuildd-trace`), each named after the hash of `GOBUILDD_TRACE_KEY` or after the trace ID. |
| `GOBUILDD_TRACE_RUSAGE` | Any value other than empty, `0` or `false` adds the resource usage of the child process to [toolexec spans](#toolexec-spans) and `trace exec` spans: `gobuildd.cpu.user` and `gobuildd.cpu.system` (CPU seconds, doubles) and `gobuildd.memory.peak` (peak resident memory in bytes, an int: `Maxrss` on Linux and macOS, the peak working set on Windows; left out when unknown). Off by default. |
| `GOBUILDD_TRACE_FILE` | Export by appending one OTLP JSON document per export to this file. |
| `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, `..._HEADERS`, `..._TIMEOUT`, `..._COMPRESSION` | Export to an OTLP/HTTP endpoint as JSON. `OTEL_EXPORTER_OTLP_[TRACES_]COMPRESSION` is `gzip` or `none` (default). gRPC is not supported. |
| `GOBUILDD_TRACE_EXPORT_BATCH`, `GOBUILDD_TRACE_EXPORT_CONCURRENCY` | Most spans per export request (default 512) and most requests at once (default 4). |
| `GOBUILDD_TRACE_URL_TEMPLATE` | Trace URL printed after an export, with `{trace_id}` replaced. |

With valid settings, tracing never blocks or changes go's own build, even if every tracing part is broken (for example, a future go version that the parsing does not understand). An invalid tracing setting, such as `GOBUILDD_TRACE_EXPORT_BATCH=0` or a malformed `GOBUILDD_TRACE_ATTRS`, is a configuration error: it is reported with the variable and its value, and stops the command that read it, as described below for toolexec and prog. A misused trace command (a bad flag, an unknown subcommand) or an invalid tracing setting makes a trace command exit 2 before it does anything. On runtime errors (a malformed `TRACEPARENT`, an unwritable directory, an unreachable collector) trace commands print a warning on stderr and exit 0, and `begin` and `end` print the unchanged `TRACEPARENT`. A `begin` that finds its own span still open from a crashed run with the same `GOBUILDD_TRACE_KEY` warns and restarts it. See `docs/adr/0007-trace-context-in-traceparent-spans-in-a-spool.md`.

### toolexec spans

With `GOBUILDD_TRACE` set (any non-empty value), [`gobuildd toolexec`](#toolexec-wrapper) writes each tool run to the trace session as one span, a child of the current `TRACEPARENT`, using the trace variables above. Wrap the build in a span so the tool spans have a parent and get exported with it:

```sh
export GOBUILDD_TRACE=1 GOFLAGS="'-toolexec=gobuildd toolexec'"
gobuildd trace exec -n build -- go build ./...   # or begin / go build / end --export
```

A span is named `<tool> <package>`, such as `compile example.com/p`, or just `<tool>` when go gives no package (`TOOLEXEC_IMPORTPATH`). It carries `gobuildd.tool`, `gobuildd.package`, `gobuildd.action_id` (the action ID from `-buildid`, as `go` prints it, for compile and link), `gobuildd.output` and, when the tool exited by itself, `gobuildd.exit_code` with its exit code; a non-zero exit has status error. A tool that could not be started or was killed by a signal has no `gobuildd.exit_code`: its status is error, and the description is the start error, or the signal followed on the next line by any separate error of the run (such as a wait error). The wrapper prints the same text on stderr, even with tracing off. For example, SIGKILL produces `signal: killed (compile [example.com/p])`, or `signal: killed (compile)` when Go supplies no package. A package that hits the cache runs no compile, so it has no compile span. The `-V=full` version probes are not recorded, and without a `TRACEPARENT` nothing is recorded. A compile dispatched to the remote executor sends its tool span, or the `TRACEPARENT` span when the tool span is skipped, as the W3C `traceparent` (and `tracestate`) header on every executor request. On the remote executor the compile runs under the same wrapper, so its span, a child of the server's `POST /exec/execute` span, has the name and attributes of the client's tool span, test variants such as `compile example.com/p [example.com/p.test]` included.

`GOBUILDD_TRACE_SKIP` takes a comma list of skip keys not to record: `tool.compile`, `tool.asm`, `tool.link`, `tool.cgo`, `tool.vet`, and `tool.other` for any other tool, e.g. `GOBUILDD_TRACE_SKIP=tool.vet,tool.other`.

A tracing failure at run time never fails the tool and never reaches its stderr: go caches a compile's or link's output and replays it on every cache hit. An invalid tracing setting is different: with `GOBUILDD_TRACE` or dispatch on, `gobuildd toolexec` runs no tool, prints an error naming the variable on stderr and exits 2, so the build stops at its first tool. A failed tool is not cached, so the error is not replayed. A malformed `TRACEPARENT` is still only a warning. A failure to start the tool is reported on stderr and fails the build.

Serial compilation and dispatch can log warnings even with tracing off. On the first warning, `toolexec` looks for `GOBUILDD_TRACE_SESSION_DIR`, then `GOBUILDD_TRACE_KEY`, then the trace ID of a valid `TRACEPARENT`. It appends WARN and higher records to the session's `warnings.log` (64 KiB, then a "further warnings dropped" line). If no session can be identified or writing fails, it silently drops the warning. Run `gobuildd trace export` with the same session settings to print and remove the log once, even if there are no spans or span export fails. If `TRACEPARENT` is malformed, export still prints warnings located by directory or key and leaves spans untouched until you fix or unset it.

`prog` and `trace` send runtime warnings to stderr. All three commands use Go's `log/slog` with a command prefix and one line per record. If you use gobuildd interceptors in your own wrapper, install a default handler that keeps diagnostics off tool stdout and stderr before running the chain. For example, use `slog.SetDefault(slog.New(warnlog.NewHandler(warnlog.New(dir), "mytool: ")))` with the public [warnlog](warnlog) package and your session directory.

### GOCACHEPROG spans

With `GOBUILDD_TRACE` set (any non-empty value) and a `TRACEPARENT` in the environment, `gobuildd prog` records a `gocacheprog` span for its lifetime, a child of `TRACEPARENT`, and under it one span per cache operation. It writes them to the trace session on close, after the upload drain. Without either variable, prog reads no trace settings and writes nothing. Each request to the cache server carries the span it belongs to as the W3C `traceparent` (and `tracestate`) header: a remote get its `cache get` span, an upload its `cache upload` span, and the `gocacheprog` span when that span is skipped or for any other request. Without tracing no trace header is sent.

| Span | Skip key | Attributes |
| ---- | -------- | ---------- |
| `gocacheprog` | `cache.session` | none |
| `cache get` | `cache.get.hit`, `cache.get.miss` | `gobuildd.cache.result` (`hit` or `miss`); on a hit also `gobuildd.backend` (`local` or `remote`) and `gobuildd.size` |
| `cache put` | `cache.put` | `gobuildd.kind`, `gobuildd.size`, `gobuildd.upload` (`queued`, `skipped` by `GOBUILDD_SKIP_KINDS` or an earlier refusal, or `local_only` without a server) |
| `cache upload` | `cache.upload` | One span per upload batch: `gobuildd.batch_size` and the counts `gobuildd.uploaded`, `gobuildd.skipped` (the server refused the kind, in this request or while the object was queued) and `gobuildd.failed` (status error when not 0) |

A `cache upload` span has a span link to the `cache put` span of each object in its batch, so a backend can show which puts a request carried. Objects whose kind the server refused while they were queued are not sent but still count in the batch, as skipped; a batch of only such objects has its span too, without a request. With `cache.put` skipped it has no links. Each failed object is an `upload failed` span event with its `gobuildd.action_id`, `gobuildd.kind`, `gobuildd.size` and `exception.message`.

When the session has no remote backend, because `GOBUILDD_URL` is unset or a `GOBUILDD_SKIP_COMMANDS` rule matched, every `cache get` and `cache put` span also carries `gobuildd.local_only` (a bool, `true`). It is a separate marker: `gobuildd.cache.result` and `gobuildd.upload` keep their meaning.

Every span but `gocacheprog` and `cache upload` carries `gobuildd.action_id`, the 20-character form go uses as the first part of a compile's `-buildid`, so a miss and the compile that follows it share it. `GOBUILDD_TRACE_SKIP` takes a comma-separated list of skip keys not to record, e.g. `GOBUILDD_TRACE_SKIP=cache.get.hit,cache.upload`; by default all are recorded. go does not cache prog's stderr, so a tracing failure at run time is a warning there: prog's answers to go and its stats line do not change. An invalid tracing setting stops prog at startup with an error naming the variable, as a bad `GOBUILDD_DISPATCH_PACKAGES` does; a malformed `TRACEPARENT` is a warning, and prog then records nothing.

### Server spans

With an OTLP endpoint set (`OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`), `gobuildd-server` records one span per request to `/cache/*` and `/exec/*` that `GOBUILDD_SERVER_TRACE_SKIP` does not skip, and exports the spans over OTLP/HTTP (protobuf) through a batch processor, so an export never delays a request. `GOBUILDD_SERVER_TRACE_SKIP` takes a comma-separated list of request groups that get no span: `cache` for every `/cache/` request and `exec` for every `/exec/` request. The default is `cache`, so by default only executor requests are traced; `none` traces both and does not combine with a key. An empty value keeps the default. An unknown key, or `none` together with a key, stops the server at startup with an error naming the variable. `/healthz` and `/metrics` are never traced. A span is a child of the request's W3C `traceparent` and `tracestate` headers, which the client sends with tracing on (see [GOCACHEPROG spans](#gocacheprog-spans) and [toolexec spans](#toolexec-spans)), so it appears under the client's tool span in the build's trace, and, once `cache` is no longer skipped, under its `cache get` or `cache upload` span; a request without them starts a new trace. A skipped request still keeps the trace of its headers, so its log lines name it. Without an endpoint, or with `OTEL_TRACES_EXPORTER=none`, nothing is recorded; any other `OTEL_TRACES_EXPORTER` value than `otlp` stops the server at startup, as does an invalid exporter setting. On SIGINT or SIGTERM the server exports the spans still queued, waiting at most 5 seconds.

Spans are of kind `server` and cover a whole HTTP request; there are no per-object child spans (per-object results are in the [metrics](#metrics)).

A span is named `{METHOD} {route}` after the route that served it:

| Span | Skip key |
| ---- | -------- |
| `POST /cache/batch-get` | `cache` |
| `PUT /cache/batch` | `cache` |
| `POST /exec/missing` | `exec` |
| `PUT /exec/blob/{digest}` | `exec` |
| `GET /exec/blob/{digest}` | `exec` |
| `POST /exec/execute` | `exec` |
| `GET /exec/status` | `exec` |

A request no route matches is named by its method alone, such as `GET`, and has no `http.route`. Spans come from the OpenTelemetry `otelhttp` middleware and carry its standard HTTP attributes, such as `http.request.method` and, when the handler sent a response, `http.response.status_code`; a matched route also adds `http.route` (the path of the route, such as `/exec/blob/{digest}`), and a client `GOBUILDD_NODE_TAG` adds `gobuildd.node_tag`. A `5xx` response or an aborted handler gives the span status error. The server's log lines about a request end with `(node_tag=... trace_id=...)`, each field when present, skipped requests included.

With the executor on, a `POST /exec/execute` span has two children. The `admission` span covers the wait for executor resources, and its `gobuildd.exec.result` attribute says how the wait ended: `ok` when the action was admitted, otherwise the status the action ended with, such as `rejected_resources` or `queue_timeout`, and the span then has status error. The remote compile span is recorded by the interceptor chain `gobuildd toolexec` uses, so it has the client tool span's name, such as `compile example.com/p` (a test variant keeps its ` [p.test]` suffix), and its attributes (see [toolexec spans](#toolexec-spans)), plus `gobuildd.cpu.user`, `gobuildd.cpu.system` and `gobuildd.memory.peak`. Its `gobuildd.output` is relative to the action directory the executor compiles in, so it differs from the client's path.

The resource's `service.name` is `gobuildd-server`; `OTEL_SERVICE_NAME`, or a `service.name` in `OTEL_RESOURCE_ATTRIBUTES`, overrides it. The remaining standard settings are read by the OpenTelemetry SDK itself, among them `OTEL_EXPORTER_OTLP_[TRACES_]HEADERS`, `..._TIMEOUT`, `..._COMPRESSION`, the `OTEL_BSP_*` batch settings and `OTEL_TRACES_SAMPLER`. Only the server links the SDK; the client records its spans without it (ADR 0007).

## Entry kinds

gobuildd recognizes what each uploaded object is from its first bytes:

| Kind      | What it is |
| --------- | ---------- |
| `index`   | go's package or module index, a parsed summary of a source directory. Its key includes absolute paths and file modification times, so it almost never hits after a fresh checkout or on another machine. |
| `archive` | A compiled package. |
| `testlog` | The input log of a cached test result. |
| `empty`   | A zero-size object, mostly compile output that printed nothing. |
| `other`   | Everything else, such as test output and cgo or cover files. |

`GOBUILDD_SKIP_KINDS` takes a comma-separated list of kinds, `none` or `all`, and means the same on both sides: the client keeps those kinds local, and the server refuses them. The default `index` keeps package indexes off the server, since uploading them costs bandwidth and other machines cannot use them. They still hit locally. On the server, `all` stops cache uploads. Cache reads and executor input uploads still work. An unknown name makes `gobuildd` exit with an error at startup.

Only cache writes are classified. A `GOCACHEPROG` get carries only the action ID. See `docs/adr/0004-entry-kinds-recognized-on-put-index-skipped-by-default.md` and `docs/research/go-cache-entry-kinds.md`.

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

Only the executor's private scratch store has automatic size-based eviction. Give each executor its own `GOBUILDD_EXEC_DIR`. The store uses the GOCACHE directory layout under `cas/` and recovers access order from file modification times on restart.

**Upgrading from flat scratch storage.** Old files directly under `GOBUILDD_EXEC_DIR/cas/` are neither migrated nor counted toward `GOBUILDD_EXEC_CAS_BYTES`. To reclaim space, stop the server and remove only the old files named with 64 hexadecimal digits in that directory. Leave the subdirectories, server cache and host GOCACHE intact.

- **Server (shared mode):** the served directory is the host's own GOCACHE, so go's built-in trimming applies. go removes entries unused for 5 days, at most once a day, whenever go runs on the host without `GOCACHEPROG`. Server hits refresh an entry's modification time (at most once an hour, as go does), so entries CI keeps using are not trimmed. If the host rarely runs go, run `go clean -cache` from time to time, or schedule a periodic `go build` on the host so trimming happens. Note that `go clean -cache` empties the whole cache.
- **Server (private mode):** go's trimming does not apply to a private cache dir. Delete the directory periodically to reclaim space.
- **Client (private mode):** go does not trim a cache it reaches through `GOCACHEPROG`, so the private cache dir grows without bound. Ephemeral runners can ignore this. On long-lived runners, delete the directory periodically (for example weekly, from cron, while no build is running). The next builds refill it from the server.
- **Client (shared mode):** the cache dir is the machine's own GOCACHE, so go's built-in trimming applies whenever go runs there without `GOCACHEPROG`.

## Releases

Pushing a `v*` tag runs goreleaser in GitHub Actions. It builds `CGO_ENABLED=0`, `-trimpath` binaries of `gobuildd` and `gobuildd-server` for linux, darwin and windows on amd64 and arm64, publishes them as one archive per binary (`gobuildd_<version>_<os>_<arch>` and `gobuildd-server_<version>_<os>_<arch>`) with `checksums.txt`, `install.sh` and `install.ps1` as a GitHub release, and pushes a multi-arch image holding only the server to `ghcr.io/yanang007/gobuildd-server`.

To try the release build locally:

```sh
goreleaser release --snapshot --clean
```
