English | [简体中文](../../zh-CN/reference/configuration.md)

# Environment variables

Set each variable on the process that uses it. Only the server reads configuration files.

[Client](#client) · [Upload batches](#upload-batches) · [Server](#server-environment) · [Dispatch](#dispatch) · [Executor](#remote-executor) · [Concurrency](#local-concurrency) · [Tracing](#tracing) · [Installer](#installer)

Durations accept Go syntax (`500ms` or `1m`) or seconds (`1.5`). Use decimal integers for counts and byte sizes, such as `4194304`. Invalid or nonpositive values fail startup except where zero is explicitly allowed.

## Client

| Variable | Type | Default | Effect |
| --- | --- | --- | --- |
| `GOBUILDD_DIR` | Path | `<user cache dir>/gobuildd` | Local cache directory, created if missing. `<user cache dir>` is `$XDG_CACHE_HOME` or `~/.cache` on Linux. |
| `GOBUILDD_URL` | URL | unset | Server base URL. Unset means local disk only. |
| `GOBUILDD_TOKEN` | String | unset | Shared token, sent as `Authorization: Bearer <token>`. |
| `GOBUILDD_NODE_TAG` | String | unset | Node label for logs and metrics, up to 128 bytes. |
| `GOBUILDD_TIMEOUT` | Duration | `2s` | Remote get timeout: how long to wait for the server's response headers. Reading the body is bounded separately (30s). |
| `GOBUILDD_DRAIN_TIMEOUT` | Duration | `60s` | How long the client waits for pending uploads when the go command ends. |
| `GOBUILDD_QUIET` | Flag | unset | Set to `1` to silence the stats line. |
| `GOBUILDD_WRITE_BUFFER_BYTES` | Bytes | `16777216` | Maximum write buffer in bytes per concurrent GOCACHEPROG put (16 MiB). The decoder batches small Base64 chunks before writing the file and computing SHA-256. The buffer is capped at the decoded size. Bodies up to 1 KiB bypass it. Set to `0` to disable buffering. |
| `GOBUILDD_SKIP_KINDS` | Rules | `index` | Entry kinds to keep local and never upload (see [Entry kinds](cache.md#entry-kinds)). |
| `GOBUILDD_SKIP_COMMANDS` | Rules | [Default rules](cache.md#skipping-the-remote-by-parent-command) | Bypass remote access by parent command. Local caching stays active. |

### Node tag constraints

A name for this node or repository, such as `ci-linux/backend`, sent as the `Gobuildd-Node-Tag` header. The server records it as the `node_tag` label on its metrics and in its error logs. Letters, digits, `.`, `_`, `-` and `/`, at most 128 bytes. Anything else is a configuration error naming the variable: `gobuildd prog` exits at startup, a `gobuildd trace` command exits 2, and `gobuildd toolexec`, with tracing or dispatch on, runs no tool and exits 2.

## Upload batches

| Variable | Type | Default | Effect |
| --- | --- | --- | --- |
| `GOBUILDD_UPLOAD_BATCH_ITEMS` | Integer | `256` | Most objects in one upload request. |
| `GOBUILDD_UPLOAD_BATCH_BYTES` | Bytes | `16777216` | Most content bytes in one upload request (16 MiB). |
| `GOBUILDD_UPLOAD_SMALL_MAX` | Bytes | `8388608` | Objects of at least this many bytes (8 MiB) are uploaded alone instead of batched. |
| `GOBUILDD_UPLOAD_BATCH_DELAY` | Duration | `10ms` | Longest an object waits for its batch to fill before the batch is sent anyway. |
| `GOBUILDD_UPLOAD_CONCURRENCY` | Integer | `4` | Upload requests in flight at once. |
| `GOBUILDD_UPLOAD_BUFFER_BYTES` | Bytes | `67108864` | Bytes waiting for upload (64 MiB) before go's puts block until uploads catch up. |
| `GOBUILDD_UPLOAD_TIMEOUT` | Duration | `30s` | Timeout for one batch, including the reference check and any body upload. |

For each in-flight put, prog keeps the Base64 text (about 4/3 of the object size) and decodes it while writing the local file. The upload buffer controls queued file sizes after storage, so it does not bound this memory.

## Shared mode

| Variable | Type | Default | Effect |
| --- | --- | --- | --- |
| `GOBUILDD_SHARE` | Flag | unset | Set to `1` to enable shared mode. |
| `GOBUILDD_DIR` | Path | result of `go env GOCACHE` | Override the resolved host GOCACHE. |

All other client variables (`GOBUILDD_URL`, `GOBUILDD_TOKEN`, etc.) apply in both modes.

## Server configuration files

Run `gobuildd-server --env-file PATH` or set `GOBUILDD_ENV_FILE`. The flag takes precedence. With neither set, the foreground server looks for `gobuildd/server.env` under the user configuration directory (Linux `$XDG_CONFIG_HOME` or `~/.config`, macOS `~/Library/Application Support`, Windows `%AppData%`), then under the system configuration directory (`/etc`, `/Library/Application Support`, `%ProgramData%`). It logs the absolute path and initializes a missing explicit file or the user file with foreground defaults (`:8080`). If creation fails it warns and continues. An unreadable or malformed existing file stops startup.

Process environment variables override dotenv values, which override built-in defaults. Only use trusted files. They may also set Go and OpenTelemetry variables. Single-quote literal dollar signs, Windows paths and regular expressions, for example `GOBUILDD_TOKEN='a$b'`. Never put secrets into a shared template. Restart to apply changes. The client ignores this file.

## Server environment

| Variable | Type | Default | Effect |
| --- | --- | --- | --- |
| `GOBUILDD_SHARE` | Flag | unset (`1` in the Docker image) | Set to `1` for shared mode (see above). |
| `GOBUILDD_DIR` | Path | `<user cache dir>/gobuildd`, or `go env GOCACHE` in shared mode (`/cache` in the Docker image) | Cache directory. |
| `GOBUILDD_ADDR` | String | `:8080` | Listen address. |
| `GOBUILDD_TOKEN` | String | unset | If set, `/cache/*` and `/exec/*` require `Authorization: Bearer <token>`. If unset, the server logs a warning and accepts anonymous reads and writes. |
| `GOBUILDD_METRICS_PULL` | Flag | unset | Set to `1` to serve Prometheus metrics on `/metrics`. |
| `GOBUILDD_PUSHGATEWAY` | URL | unset | Pushgateway URL. If set, metrics are pushed periodically and once more on shutdown. |
| `GOBUILDD_PUSH_INTERVAL` | Duration | `15s` | Push period. |
| `GOBUILDD_SKIP_KINDS` | Rules | `index` | Entry kinds refused on upload (see [Entry kinds](cache.md#entry-kinds)). Gets are not affected. |
| `GOBUILDD_UPLOAD_BATCH_ITEMS` | Integer | `256` | Most objects the server accepts in one upload request; more is refused with `413`. Same variable and default as the client. |
| `GOBUILDD_UPLOAD_BATCH_BYTES` | Bytes | `16777216` | Most content bytes the server accepts in one upload request, `413` beyond. A request holding a single object may be larger. |
| `GOBUILDD_EXEC` and `GOBUILDD_EXEC_*` | — | unset | The remote executor used by remote compile dispatch; see [Remote executor](configuration.md#remote-executor). |
| `OTEL_EXPORTER_OTLP_ENDPOINT` and other `OTEL_*` | String | unset | Request spans exported over OTLP/HTTP; see [Server spans](tracing.md#server-spans). |
| `GOBUILDD_SERVER_TRACE_SKIP` | String | `cache` | Comma-separated request groups that get no span: `cache`, `exec`, or `none` to trace both; see [Server spans](tracing.md#server-spans). |

The server does not terminate TLS. Put it behind a reverse proxy if traffic needs encryption.

## Dispatch

| Variable | Type | Default | Effect |
| --- | --- | --- | --- |
| `GOBUILDD_DISPATCH_PACKAGES` | Rules | empty (off) | Select packages by import path. First match wins. |
| `GOBUILDD_EXEC_URL` | URL | `GOBUILDD_URL` | The remote executor's base URL. `GOBUILDD_TOKEN` and `GOBUILDD_NODE_TAG` are sent as for the cache. |
| `GOBUILDD_DISPATCH_TIMEOUT` | Duration | `10m` | Total dispatch timeout for one compile. The server limits resource waits to 90% of this duration. |
| `GOBUILDD_DISPATCH_QUEUE_TIMEOUT` | Duration | empty (off) | Optional shorter limit on time spent waiting for server resources, e.g. `500ms` or `2s`. Once the server grants resources, the queue timer stops. |
| `GOBUILDD_EXEC_DEBUG_RECORD` | Path | unset | A directory for exec debug output. Every action that ran remotely is recorded there with all its input blobs and its result, which is enough to replay it against an empty server. Recording problems go to the trace session's `warnings.log`. |

### Package matching and errors

Comma-separated RE2 rules matched against each compile's import path, with the same syntax as `GOBUILDD_SKIP_COMMANDS`: a `!` prefix makes a rule negative, the first match wins, `none` disables. The import path is `TOOLEXEC_IMPORTPATH` with its ` [p.test]` suffix removed, so `^example\.com/big$` matches the package and its internal test compile, `^example\.com/big(_test)?$` also matches the external test package, and `example\.com/big\.test` is the test main. Empty, `none` or only commas and spaces keeps toolexec's zero-cost exec path. With dispatch on, an invalid dispatch setting, such as a bad rule, `GOBUILDD_DISPATCH_TIMEOUT=bad` or a bad `GOBUILDD_NODE_TAG`, is a configuration error naming the variable: `gobuildd prog` fails at startup, and `gobuildd toolexec` runs no tool and exits 2, so the build stops at its first tool instead of compiling everything locally.

## Remote executor

| Variable | Type | Default | Effect |
| --- | --- | --- | --- |
| `GOBUILDD_EXEC` | Flag | unset | `1` serves the remote executor under `/exec/`, with the cache's token and node tag. |
| `GOBUILDD_EXEC_DIR` | Path | `gobuildd-exec` next to the cache dir | The scratch store (`cas/`) and the action directories (`actions/`, emptied at startup). |
| `GOBUILDD_EXEC_CAS_BYTES` | Bytes | `10737418240` (10 GiB) | Soft limit on distinct content bytes in scratch. Least recently used blobs are evicted first. The newest blob is kept even if it alone exceeds the limit. |
| `GOBUILDD_EXEC_GOROOTS` | Glob | empty | Comma-separated GOROOT globs searched for toolchains, for example `/opt/go/*`. |
| `GOBUILDD_EXEC_DEFAULT_GOROOTS` | Flag | `1` | Also search the default places: mise installs, `~/sdk/go*`, `GOTOOLCHAIN` modules in `GOMODCACHE` (`golang.org/toolchain@v0.0.1-go*`) and `/usr/local/go`. `0` turns this off. |
| `GOBUILDD_EXEC_RESOURCES` | Rules | `cpu=<number of CPUs>` | Capacity: `name=n,…`. |
| `GOBUILDD_EXEC_DEMAND` | Rules | empty | Rules mapping import paths to demand, `regex=>name=n,…;regex=>…`. The patterns use the shared rule syntax and the first match wins; `none` means no rules. Write a `,` or `;` in a pattern as `\x2c` or `\x3b`. |
| `GOBUILDD_EXEC_DEFAULT_DEMAND` | Rules | one unit of every dimension | Demand of a package no rule matches. Every demand must name only dimensions of the capacity. |

::: code-group

```sh [Linux / macOS]
export GOBUILDD_ADDR=127.0.0.1:8080
export GOBUILDD_EXEC=1
export GOBUILDD_EXEC_RESOURCES=cpu=32,mem=64
export GOBUILDD_EXEC_DEMAND='^example\.com/big$=>cpu=8,mem=32;^example\.com/=>cpu=2,mem=4'
gobuildd-server
```

```powershell [Windows]
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
$env:GOBUILDD_EXEC = '1'
$env:GOBUILDD_EXEC_RESOURCES = 'cpu=32,mem=64'
$env:GOBUILDD_EXEC_DEMAND = '^example\.com/big$=>cpu=8,mem=32;^example\.com/=>cpu=2,mem=4'
gobuildd-server
```

:::

**Resources.** Capacity and demand are abstract, unitless numbers in dimensions the operator names, because how much memory a package's compile needs is known from experience, not measurable up front. A compile starts only when every dimension of its demand fits what is free. Otherwise it waits in FIFO order, so a large compile is not starved by smaller ones behind it. A demand above the capacity is rejected at once. When the client disconnects, for example because its job was cancelled, the compile is killed, its resources are freed and its directory is removed.

**Toolchains.** The server has no internet access and downloads nothing. It probes each `compile` it finds with `-V=full` and logs the toolchains before its `listening on` line. A version found in several places resolves to the path that sorts first.

`GET /exec/status` reports the capacity, the resources in use, the queue length and the number of action directories.

## Local concurrency

| Variable | Type | Default | Effect |
| --- | --- | --- | --- |
| `GOBUILDD_SERIAL_PACKAGES` | Rules | unset | Group local compiles with RE2 rules. |
| `GOBUILDD_SERIAL_TIMEOUT` | Duration | `10m` | Maximum wait without lock progress. |

::: code-group

```sh [Linux / macOS]
export GOBUILDD_SERIAL_PACKAGES='!^example[.]com/a/small$,^example[.]com/(a|b)/,^example[.]com/(c|d)/'
export GOBUILDD_SERIAL_TIMEOUT=10m
```

```powershell [Windows]
$env:GOBUILDD_SERIAL_PACKAGES = '!^example[.]com/a/small$,^example[.]com/(a|b)/,^example[.]com/(c|d)/'
$env:GOBUILDD_SERIAL_TIMEOUT = '10m'
```

:::

Each positive comma-separated RE2 rule defines a group. The first matching rule wins. Here `a/foo` and `b/bar` under `example.com` share a lock. Packages under `c` and `d` share a separate lock and may run alongside them. The leading `!` excludes `example.com/a/small`. Matching uses the same import paths as remote dispatch, including removal of the ` [p.test]` suffix. Unset, empty, `none` or only spaces and commas disables grouping.

## Lock scope and timeouts

Only local `compile` runs participate, including fallbacks from remote dispatch. Each Go command has its own locks under its temporary work directory. Waiting wrappers occupy Go parallelism slots. With tracing on, the tool span records the total wait in `gobuildd.serial.wait_ms`. The `compile started` event marks when the compiler process starts, even if the wait timed out.

`GOBUILDD_SERIAL_TIMEOUT` is a positive duration (default `10m`). Each lock handoff restarts the waiters' timers. There is no FIFO ordering or total wait limit. After a full interval without progress a waiter compiles unlocked, so several packages may start together. Invalid serial settings, an unrecognized work directory or lock errors also allow compilation to proceed. Warnings go to the trace session's `warnings.log` when available.

## Tracing

| Variable | Type | Default | Effect |
| --- | --- | --- | --- |
| `GOBUILDD_TRACE` | String | unset | A nonempty value enables tool and cache spans in a parent trace context. |
| `OTEL_SERVICE_NAME` | String | unset | Service of new spans; `-s` overrides it. |
| `GOBUILDD_TRACE_ATTRS` | String | unset | Attributes of new spans, `k=v,...`; `-a` adds or overrides. |
| `GOBUILDD_NODE_TAG` | String | unset | Added to new spans as attribute `gobuildd.node_tag`. |
| `GOBUILDD_TRACE_KEY` | String | unset | Any string, such as a job ID. The outermost span's ID, and without an incoming `TRACEPARENT` the trace ID, are derived from it, so a rerun of the same job finds its span. It also names the session directory. Inner span IDs are random. |
| `GOBUILDD_TRACE_SESSION_DIR` | Path | unset | Session directory used as is (with a warning if it is not empty). |
| `GOBUILDD_TRACE_BASE_DIR` | Path | `<tmp>/gobuildd-trace` | Parent of the session directories (default `<tmp>/gobuildd-trace`), each named after the hash of `GOBUILDD_TRACE_KEY` or after the trace ID. |
| `GOBUILDD_TRACE_RUSAGE` | Flag | unset | Any value other than empty, `0` or `false` adds the resource usage of the child process to [toolexec spans](tracing.md#toolexec-spans) and `trace exec` spans: `gobuildd.cpu.user` and `gobuildd.cpu.system` (CPU seconds, doubles) and `gobuildd.memory.peak` (peak resident memory in bytes, an int: `Maxrss` on Linux and macOS, the peak working set on Windows; left out when unknown). Off by default. |
| `GOBUILDD_TRACE_FILE` | Path | unset | Export by appending one OTLP JSON document per export to this file. |
| `OTEL_EXPORTER_OTLP_ENDPOINT`, `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`, `..._HEADERS`, `..._TIMEOUT`, `..._COMPRESSION` | String | unset | Export to an OTLP/HTTP endpoint as JSON. `OTEL_EXPORTER_OTLP_[TRACES_]COMPRESSION` is `gzip` or `none` (default). gRPC is not supported. |
| `GOBUILDD_TRACE_EXPORT_BATCH`, `GOBUILDD_TRACE_EXPORT_CONCURRENCY` | Integer | `512`, `4` | Most spans per export request (default 512) and most requests at once (default 4). |
| `GOBUILDD_TRACE_URL_TEMPLATE` | String | unset | Trace URL printed after an export, with `{trace_id}` replaced. |

See [span filters](tracing.md) for `GOBUILDD_TRACE_SKIP` and `GOBUILDD_SERVER_TRACE_SKIP`.

## Installer

| Variable | Type | Default | Effect |
| --- | --- | --- | --- |
| `SERVER` | Flag | unset | Set to `1` to install `gobuildd-server` instead |
| `VERSION` | String | latest | Release to install, e.g. `v0.15.3` |
| `INSTALL_DIR` | Path | `/usr/local/bin` on Linux/macOS, `%LOCALAPPDATA%\Programs\gobuildd\bin` on Windows | Install directory (uses `sudo` if needed on Linux/macOS) |
| `NO_MODIFY_PATH` | Flag | unset | Set to `1` on Windows to skip PATH updates. |
| `GITHUB_URL` | URL | `https://github.com/yanang007/gobuildd` | Base URL, e.g. an internal mirror |

::: code-group

```sh [Linux / macOS]
export VERSION=v0.15.3
export INSTALL_DIR="$HOME/.local/bin"
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
unset VERSION INSTALL_DIR
```

```powershell [Windows]
$env:VERSION = 'v0.15.3'
$env:INSTALL_DIR = Join-Path $HOME '.local/bin'
iwr -UseBasicParsing https://github.com/yanang007/gobuildd/releases/latest/download/install.ps1 | iex
$env:VERSION = $null
$env:INSTALL_DIR = $null
```

:::
