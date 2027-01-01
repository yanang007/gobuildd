# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/),
and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.15.3] - 2026-12-27

### Changed

- `gobuildd prog` batches small writes from the Base64 decoder to reduce file and SHA-256 calls when storing large archives. `GOBUILDD_WRITE_BUFFER_BYTES` limits the buffer to 16 MiB per concurrent put by default. Set it to `0` to disable buffering. [#205](https://github.com/yanang007/gobuildd/pull/205)

## [0.15.2] - 2026-12-26

### Changed

- The remote executor stores finalized Go archives by output ID. Go can bind its action ID to the same bytes later, eliminating the extra private action entry per archive.
- The executor's scratch store now uses the GOCACHE directory layout and restores access order on restart. Old files directly under `GOBUILDD_EXEC_DIR/cas/` are neither migrated nor counted toward `GOBUILDD_EXEC_CAS_BYTES`. See [Cleanup](docs/en/deployment/server.md#cleanup) to reclaim that space.
- The Go `cache.Backend` API now accepts action and output IDs in batch reads and writes. The HTTP cache protocol is unchanged. Custom clients uploading executor blobs must send the exact `Content-Length`, including zero for empty inputs.

## [0.15.1] - 2026-12-26

### Changed

- The remote executor stores finalized Go archives through the cache server's local backend. Each distinct archive uses one extra local action entry. Go's later cache put reuses the same archive bytes.
- Upgrade the client and server together. The execute response now supplies an ordered `queries` array per output in place of the `ref` field. Blob download URLs are unchanged.

## [0.15.0] - 2026-12-24

### Added

- The remote executor can store complete pure Go archives directly in its GOCACHE. It restores the compiler's original build ID during download so Go can finish its normal cache write. Setting `GOBUILDD_SKIP_KINDS` to `archive` or `all` on either side keeps these outputs out of the executor's persistent cache.
- `gobuildd prog` sends upload metadata to `PUT /cache/batch-ref` first. If the destination already has an output, it records the action without receiving the bytes again. This also works when the executor and cache server share storage through different URLs. Missing outputs are uploaded normally.

### Changed

- `gobuildd prog` keeps one Base64 copy of each incoming cache put in memory and decodes it as the handler reads it. Large puts no longer require a second full buffer for decoded content.
- By default, objects of 8 MiB or more upload individually (`GOBUILDD_UPLOAD_SMALL_MAX`). The default multi-object batch limit is now 16 MiB on both client and server (`GOBUILDD_UPLOAD_BATCH_BYTES`). Upgrade servers first. Older servers receive full uploads and may reject larger batches.

## [0.14.2] - 2026-12-24

### Changed

- With remote dispatch enabled, `gobuildd toolexec` now looks up the parent Go process ID only when recording a remote compile or a fallback. On Windows, tools that stay local avoid a system process snapshot on every invocation.

## [0.14.1] - 2026-12-23

### Added

- When tracing local compiles selected by `GOBUILDD_SERIAL_PACKAGES`, `gobuildd toolexec` now records a `compile started` event on the tool span as soon as the compiler process starts. The `gobuildd.serial.wait_ms` attribute still reports the time spent waiting for the lock.

## [0.14.0] - 2026-12-23

### Added

- Use `gobuildd-server service` to install and manage systemd, launchd and Windows services. Linux and macOS also support per-user services. Installation registers the current executable in place. New service configurations listen on `127.0.0.1:8080` by default. Uninstalling preserves the configuration and cache.
- The new Windows installer, `install.ps1`, supports amd64 and arm64 and installs for the current user by default. Both PowerShell and shell installers print Go setup commands and leave existing Go settings unchanged.

### Changed

- Foreground runs of `gobuildd-server` now look for `server.env` in the user configuration directory and then the system directory. Select a different file with `--env-file` or `GOBUILDD_ENV_FILE`. Process environment variables override file values. The server initializes a missing file with the foreground default address `:8080`. An unreadable or invalid existing file prevents startup.

## [0.13.1] - 2026-12-20

### Changed

- Client commands now use Go's `log/slog` for runtime warnings. With only serial compilation enabled, `gobuildd toolexec` skips tracing setup. Dispatch still validates tracing settings. On the first warning, `toolexec` looks up the session and appends to its `warnings.log` if available, keeping diagnostics out of cached tool output.
- **Go API (unstable)** — The `serial.Config.Warn` callback has been removed. Wrappers that use the interceptors should install a default logger with `slog.SetDefault` before running the chain. The new public `warnlog.NewHandler` accepts a writer and a command prefix. Use `warnlog.New(dir)` as the writer to keep warnings in the session directory.

### Fixed

- With a malformed `TRACEPARENT`, `gobuildd trace export` now prints and removes warnings when an explicit session directory or key identifies the session. Spans remain available for export after you fix or unset `TRACEPARENT`.

### Added

- `go run ./bench/client` measures warning handling, interceptor setup and end-to-end tool startup on Windows, macOS and Linux. The client benchmarks workflow publishes a report and raw samples for each platform.

## [0.13.0] - 2026-12-20

### Added

- `gobuildd toolexec` can reduce peak memory use by letting large packages take turns compiling within one Go command. Set `GOBUILDD_SERIAL_PACKAGES` to a comma-separated list of regular expressions. Each positive rule defines a group, the first match wins and a leading `!` excludes a package. Only local compiles wait, including fallbacks from remote dispatch. The tool span records the wait in `gobuildd.serial.wait_ms`.
- `GOBUILDD_SERIAL_TIMEOUT` sets how long a compile waits without a lock handoff (default `10m`). Each handoff restarts the timer. If the timer expires or coordination fails, compilation proceeds unlocked, so several packages may start together.
- **Go API (unstable)** — `executor/serial.Interceptor` accepts a `serial.Config` with package rules or a custom `Group` function. `protocol/toolexec.Event.WorkDir` identifies the Go command's temporary work directory from tool outputs. The public `envx` package provides environment lookup, parsing and reusable types such as `Rules` and `Duration`.

## [0.12.0] - 2026-12-13

### Added

- `gobuildd toolexec` uses the calling Go command's `GOVERSION` to read `@file` arguments. Go 1.26 and earlier use one escaped argument per line. Go 1.27 and later use GCC quoting and also pass response files to `pack`. A missing or invalid version stops the wrapper with exit code 2 only when it needs to expand a file.
- **Go API (unstable)** — `protocol/toolexec.GoVersion` implements `encoding.TextUnmarshaler`. Its `Format` method and `ForGoVersion` select `LineFormat` or `GCCFormat`. `ExpandArgs` expands nested files using the specified format. `NeedsResponseFile` checks the tool name and `ExecArgLengthLimit`. `WriteResponseFile` returns the replacement arguments and a cleanup function.

### Changed

- A compile whose arguments arrive in an `@file` response file is now expanded and dispatched to the executor like an inline one. It no longer falls back to a local compile with `response_file`.
- When `gobuildd trace exec` injects `-toolexec` itself, on every OS, it now runs the toolexec wrapper through an alias of the gobuildd binary named `compile` (`compile.exe` on Windows) in `<user cache dir>/gobuildd/toolexec/<key>/`. `<key>` changes with the gobuildd binary. The alias takes the tool path directly. go then passes long tool command lines in response files instead of failing on Windows' 32 KiB limit. A `-toolexec` already in `GOFLAGS` is left as it is. Old key directories are not removed. When the alias cannot be created, it prints a one-line note on stderr and runs gobuildd itself.
- **Go API (unstable):** `protocol/toolexec.Exec` now writes a response file for the started tool when its command line needs one, as cmd/go decides, and removes it afterwards. Hooks, events, interceptors and traces still see the full argv; only the started process sees `@file`. The format is that of the Go version in the tool's build info; when that cannot be read, the tool gets the full argv.
- `gobuildd` now names an unknown command on stderr. When the name looks like a tool path, it adds a hint to use `-toolexec="gobuildd toolexec"`.

## [0.11.0] - 2026-12-10

### Added

- **Go API (unstable):** `reqtrace` is what the cache server and the executor handler share about a request's server span. It depends only on the OpenTelemetry API. `reqtrace.Handle(mux, pattern, h)` registers `h` on a `net/http` `ServeMux` for `pattern`; each request it serves renames the span in the request context `{METHOD} {route}`, such as `PUT /exec/blob/{digest}`, and sets `http.route` and, when the client sends one, `gobuildd.node_tag`. `reqtrace.TraceID` and `reqtrace.LogSuffix` build the `trace_id=` and `node_tag=` fields of log lines.
- `GOBUILDD_SERVER_TRACE_SKIP` lists the request groups `gobuildd-server` records no span for: `cache` (every `/cache/` request) and `exec` (every `/exec/` request), or `none` to trace both. The default, also for an empty value, is `cache`. An unknown key, or `none` with a key, stops the server at startup. Server spans come from `otelhttp` and are named `{METHOD} {route}`; a request no route matches is named by its method alone. `/healthz` and `/metrics` are never traced.
- With the executor on, `gobuildd-server` runs each dispatched compile through the same interceptor chain as `gobuildd toolexec`: tracing, then rusage, then `Exec`. The remote compile span is a child of the `POST /exec/execute` request span. It has the client tool span's name, such as `compile example.com/p`, and its attributes, plus `gobuildd.cpu.user`, `gobuildd.cpu.system` and `gobuildd.memory.peak`. Its `gobuildd.output` is relative to the action directory the executor compiles in. A test variant keeps its ` [p.test]` suffix in the span name and `gobuildd.package`: the client now sends its `TOOLEXEC_IMPORTPATH` as the `gobuildd.import_path` platform property (`executor.PropImportPath`).
- An `admission` span, a child of the `POST /exec/execute` span, covers the executor's wait for resources. `gobuildd.exec.result` records how the wait ended: `ok` (`execserver.ExecResultAdmitted`) when the action was admitted, otherwise the result status, such as `rejected_resources` or `queue_timeout`, and the span then has status error.

### Changed

- A dispatched compile that the executor kills, because the request was cancelled or because of a signal, is now `exec_failed` with fallback on every OS, so the client compiles the package locally. This holds even when the compile had already written output. On Windows, a cancelled compile that had written output used to be `compile_error`, which the client returned without falling back.
- The `exec_failed` message for a remote compile killed by a signal now ends with the tool and package, as in `gobuildd toolexec`, for example `signal: killed (compile [example.com/p])`.

## [0.10.2] - 2026-12-06

### Changed

- When a signal terminates a tool, `gobuildd toolexec` now includes the tool and package in the error, for example `signal: killed (compile [example.com/p])`. When Go supplies no package, the suffix is `(compile)`. The wrapper writes the diagnostic to stderr even with tracing off. With tracing enabled, the tool span records the same message.

## [0.10.1] - 2026-12-05

### Added

- Set `GOBUILDD_DISPATCH_QUEUE_TIMEOUT` on the toolexec client to limit how long a remote compile waits for executor resources. If the wait expires, the executor returns `queue_timeout` and the client compiles locally. The setting defaults to off. When set, the shorter of this duration and 90% of `GOBUILDD_DISPATCH_TIMEOUT` applies. The queue timer stops when the executor grants resources.

## [0.10.0] - 2026-12-05

### Added

- **Go API (unstable):** `protocol/toolexec` runs tools through an interceptor chain: `Invocation`, `Handler`, `Interceptor`, `Chain`, the pass-through terminal `Exec` (ctx cancellation, a bounded wait delay, and shell exit codes: the child's code, 128+N on signal N, 127 not found, 126 not executable, 1 other start failure), `ProcessHook` and `Run`, the main of a `-toolexec` program. The package imports only the standard library, which a test enforces. `examples/noop-toolexec` is the smallest `-toolexec` program built on it. `gobuildd toolexec` behaves as before. See `docs/adr/0011-toolexec-interceptor-chain.md`.
- **Go API (unstable):** `protocol/toolexec` exports the compile flag table as `FlagKind` (`FlagBool`, `FlagValue`, `FlagOptional`, `FlagInput`, `FlagOutput`, `FlagPath`) with `CompileFlagKind`, and the `-trimpath` matching compile applies as `MatchTrimpath`. `Event.Compile()` returns the compile view of a compile event: `Parse` leaves it unparsed, the first call parses the arguments with `ParseCompile`, and later calls and copies made by `Event.Clone` share the cached result (or error). `Event.Clone` copies an event deeply.
- **Go API (unstable):** `executor/tracing` and `executor/rusage` are the tool span and resource usage interceptors for the `protocol/toolexec` chain. They depend only on the OpenTelemetry API, and the tracing interceptor receives its `TracerProvider` from the program that builds the chain. `gobuildd toolexec` now runs each tool through tracing, dispatch, rusage and `Exec`, in that order, adding each interceptor only when it is enabled; with none enabled the tool goes straight to `Exec`.
- **Go API (unstable):** `executor/sigforward` is a `protocol/toolexec` interceptor that, while the tool runs, catches interrupt and terminate signals (or the signals it is given) and forwards them to the tool through a `ProcessHook`, so the wrapper survives them. `gobuildd trace exec` installs it; `gobuildd toolexec` does not.
- **Go API (unstable):** `executor/dispatch` is the remote dispatch interceptor for the `protocol/toolexec` chain. `dispatch.New` builds a `Dispatcher` once from `Options`: the `executor.Executor`, the package selection, a timeout, an optional recorder and an outcome reporter. `Dispatcher.Interceptor` keeps a remote run by returning its `Result` and falls back to a local compile by calling `next`. It reads the compile view cached on the `Event`, never parsing the arguments again, and writes its decision, including the fallback reason, to `gobuildd.dispatch` (`dispatch.Attr`) on the span in ctx. It imports no `internal/` package, which a test enforces. `gobuildd toolexec` builds the dispatcher once when it assembles the chain and behaves as before, including `GOBUILDD_EXEC_DEBUG_RECORD` and the dispatch counts in the `gobuildd prog` stats line.

### Changed

- **Breaking (Go API):** `CheckCompileInRoot` moves from `protocol/toolexec` to `executor`, and `execserver.InputRootPlaceholder` becomes `executor.InputRootPlaceholder`. `toolexec.ParseCompile` no longer fails on a missing `-trimpath`: `Compile.Trimpath` is then empty. A compile `Event.Outputs` now includes the `-asmhdr` file.
- With dispatch on, an invalid dispatch setting, such as a bad `GOBUILDD_DISPATCH_PACKAGES` rule or `GOBUILDD_DISPATCH_TIMEOUT=bad`, now fails `gobuildd prog` at startup with an error naming the variable and its value, and makes `gobuildd toolexec` run no tool and exit 2. Before, it was only a warning in the trace session's `warnings.log`, and every compile ran locally. A `GOBUILDD_DISPATCH_PACKAGES` that is empty, `none` or only commas and spaces leaves dispatch off, and toolexec then reads no other setting.
- `GOBUILDD_EXEC_DEMAND` accepts `none` for no rules, like the other rule variables. One parser now decodes `GOBUILDD_SKIP_COMMANDS`, `GOBUILDD_DISPATCH_PACKAGES` and `GOBUILDD_EXEC_DEMAND`, and an invalid value names the variable and the failing rule.
- Tool spans record only what happened to the tool. `gobuildd.exit_code` is set only when the tool exited by itself, to its real code. A tool that could not be started or was killed by a signal no longer gets `gobuildd.exit_code` 1: the attribute is left out, and the span has status error. Its description is the start error, or the signal followed on the next line by any separate error of the run (such as a wait error), and the wrapper prints the same text on stderr, where it used to print only the error and drop the signal. The wrapper's own exit code is unchanged.
- `GOBUILDD_TRACE_RUSAGE=0` and `GOBUILDD_TRACE_RUSAGE=false` now leave resource usage off. Before, any non-empty value turned it on.
- An invalid tracing setting, such as `GOBUILDD_TRACE_EXPORT_BATCH=0` or a malformed `GOBUILDD_TRACE_ATTRS`, is now a configuration error that names the variable and its value, and no part of the tracing config is used. `gobuildd prog` refuses to start; `gobuildd toolexec`, with `GOBUILDD_TRACE` set or dispatch on, runs no tool and exits 2, so the build stops at its first tool; a `gobuildd trace` command exits 2 before it does anything. Before, it was a warning, and the rest of the config was used or nothing was traced. A malformed `TRACEPARENT` is still only a warning. See `docs/adr/0007-trace-context-in-traceparent-spans-in-a-spool.md`.
- `gobuildd-server` parses `GOBUILDD_EXEC_RESOURCES`, `GOBUILDD_EXEC_DEMAND` and `GOBUILDD_EXEC_DEFAULT_DEMAND` once, when it loads its config, and a bad value, or a `GOBUILDD_EXEC_RESOURCES` with no dimensions such as `,`, fails startup before the port opens, with an error naming the variable. The defaults are unchanged.
- An invalid `GOBUILDD_NODE_TAG` is now also a configuration error for the `gobuildd trace` commands, which exit 2, and for `gobuildd toolexec` with tracing or dispatch on, which runs no tool and exits 2. `gobuildd prog` already refused it at startup.
- Every invalid setting now reads `VARIABLE "value": reason`, for example `GOBUILDD_TIMEOUT "x": want a duration such as 2s or a number of seconds`. Before, the client and server settings read `invalid VARIABLE "value": reason`, and some tracing settings named only the Go field.
- `gobuildd trace exec` runs its command through `protocol/toolexec`'s `Exec`, with `executor/sigforward` and `executor/rusage`, instead of its own process code. The span keeps its name and attributes, and a command killed by signal N still makes it exit 128+N. Its exit code now follows `Exec` when the command cannot start: 127 when it is not found, 126 when it is not executable and 1 for any other start failure, where all of these used to give 127. The span description of a signal is now `signal: <name>`, as on tool spans, instead of `killed by <name>`, and a command that did not start gets no resource usage attributes instead of zero CPU times.

### Removed

- **Breaking (Go API):** `executor.ErrFallback`, which nothing returned. Whether a failed dispatch may fall back is `executor.Result.Fallback`.
- **Breaking (Go API):** `toolexec.ErrNoTrimpath`. Check `len(Compile.Trimpath) == 0` instead; dispatch still falls back with `no_trimpath`.

### Fixed

- A compile using `-memprofilerate`, or any other compile flag without a path, can now be dispatched. Before, dispatch kept its own copy of the flag table, which missed some of these flags and fell back with `unsupported_flag`.

## [0.9.0] - 2026-12-02

### Added

- Remote compile dispatch: `gobuildd toolexec` sends the `compile` of the packages matched by `GOBUILDD_DISPATCH_PACKAGES` to an executor in `gobuildd-server` (`GOBUILDD_EXEC=1`), so large packages no longer run small CI runners out of memory. Dispatched output is byte-identical to a local compile and shares its cache entries; any failure compiles locally. Every compile shape is covered: tests, cgo, embed, assembly, `-cover`, PGO and cross-compiled targets. Client settings: `GOBUILDD_EXEC_URL`, `GOBUILDD_DISPATCH_TIMEOUT`, `GOBUILDD_EXEC_DEBUG_RECORD`. Server settings: `GOBUILDD_EXEC_DIR`, `GOBUILDD_EXEC_CAS_BYTES`, `GOBUILDD_EXEC_GOROOTS`, `GOBUILDD_EXEC_DEFAULT_GOROOTS`, `GOBUILDD_EXEC_RESOURCES`, `GOBUILDD_EXEC_DEMAND`, `GOBUILDD_EXEC_DEFAULT_DEMAND`. Tool spans carry `gobuildd.dispatch`, the `gobuildd prog` stats line gains `dispatch=` and `fallback=`, and the server exports `gobuildd_exec_*` metrics. The public `executor` package holds the protocol. See the README and `docs/adr/0010-remote-compile-dispatch.md`.

### Changed

- **Breaking (Go API):** the cache backend packages are renamed: `backend` is `cache`, `backend/disk` is `cache/disk`, `backend/remote` is `cache/remote`, `backend/breaker` is `cache/breaker`, and the top-level `chain` is `cache/chain`. The behaviour is unchanged. See `docs/adr/0010-remote-compile-dispatch.md`.

## [0.8.0] - 2026-11-29

### Added

- `GOBUILDD_SKIP_COMMANDS` skips the remote backend for the whole session when the parent process command line matches a rule, so a plain `go list` no longer sends remote gets for index entries that no other machine can use. The default is `!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`: it skips a plain `go list` but not `go list -export` or `go list -compiled`, which compile packages. `none` disables it. Local disk stays active either way. See `docs/adr/0009-skip-remote-by-parent-command.md`.

## [0.7.0] - 2026-11-28

### Changed

- **Breaking (Go API):** the Go toolchain protocols are public packages under `protocol/`, documented as unstable: `protocol/cacheprog`, `protocol/toolexec` (`Event` and argument parsing), `protocol/gocache` (the GOCACHE disk format and entry kinds as `gocache.Kind`) and `protocol/gocache/fsx`. `backend/gocache` is now `backend/disk`, and `backend` uses `gocache.Kind`, so other modules can implement a backend. The commands behave as before.
- **Breaking:** the server is its own binary, `gobuildd-server`, which serves when run with no command: `gocached serve` becomes `gobuildd-server` with no subcommand, and `gobuildd-server serve` is a usage error. `gobuildd` keeps `prog`, `toolexec` and `trace`, and no longer links the server or Prometheus. Both binaries have `help` and `version`. Releases ship one archive per binary (`gobuildd_<version>_<os>_<arch>`, `gobuildd-server_<version>_<os>_<arch>`), the image `ghcr.io/yanang007/gobuildd-server` holds only the server (entrypoint `gobuildd-server`, no `serve` argument), and `install.sh` installs the client unless `SERVER=1`. The binaries are built from `cmd/gobuildd` and `cmd/gobuildd-server`; there is no `package main` at the module root.
- **Breaking:** the project is renamed to **GoBuild.d - Go Build Distributed**, `gobuildd` in every identifier. The repository and module are `github.com/yanang007/gobuildd`. Old names are not read as fallbacks: rename every variable in CI configs, dashboards and alerts. Trace and span IDs derived from `--key` and `GOBUILDD_TRACE_KEY` change, because the derivation hashes a domain string that contains the project name; this matters only when one trace mixes old and new binaries.

  | Kind | Old | New |
  | --- | --- | --- |
  | Repository, module | `github.com/yanang007/gocached` | `github.com/yanang007/gobuildd` |
  | Binary, package | `gocached`, `cmd/gocached` | `gobuildd`, `cmd/gobuildd` |
  | Binary, package | `gocached-server`, `cmd/gocached-server` | `gobuildd-server`, `cmd/gobuildd-server` |
  | Release archives | `gocached_<version>_<os>_<arch>`, `gocached-server_<version>_<os>_<arch>` | `gobuildd_<version>_<os>_<arch>`, `gobuildd-server_<version>_<os>_<arch>` |
  | Image | `ghcr.io/yanang007/gocached` | `ghcr.io/yanang007/gobuildd-server` |
  | Install script | `https://github.com/yanang007/gocached/releases/latest/download/install.sh` | `https://github.com/yanang007/gobuildd/releases/latest/download/install.sh` |
  | Env var prefix | `GOCACHED_` | `GOBUILDD_` |
  | Env vars | `GOCACHED_ADDR`, `GOCACHED_DIR`, `GOCACHED_DRAIN_TIMEOUT`, `GOCACHED_METRICS_PULL`, `GOCACHED_NODE_TAG`, `GOCACHED_PUSHGATEWAY`, `GOCACHED_PUSH_INTERVAL`, `GOCACHED_QUIET`, `GOCACHED_SHARE`, `GOCACHED_SKIP_KINDS`, `GOCACHED_TIMEOUT`, `GOCACHED_TOKEN`, `GOCACHED_URL` | `GOBUILDD_ADDR`, `GOBUILDD_DIR`, `GOBUILDD_DRAIN_TIMEOUT`, `GOBUILDD_METRICS_PULL`, `GOBUILDD_NODE_TAG`, `GOBUILDD_PUSHGATEWAY`, `GOBUILDD_PUSH_INTERVAL`, `GOBUILDD_QUIET`, `GOBUILDD_SHARE`, `GOBUILDD_SKIP_KINDS`, `GOBUILDD_TIMEOUT`, `GOBUILDD_TOKEN`, `GOBUILDD_URL` |
  | Upload env vars | `GOCACHED_UPLOAD_BATCH_BYTES`, `GOCACHED_UPLOAD_BATCH_DELAY`, `GOCACHED_UPLOAD_BATCH_ITEMS`, `GOCACHED_UPLOAD_BUFFER_BYTES`, `GOCACHED_UPLOAD_CONCURRENCY`, `GOCACHED_UPLOAD_SMALL_MAX`, `GOCACHED_UPLOAD_TIMEOUT` | `GOBUILDD_UPLOAD_BATCH_BYTES`, `GOBUILDD_UPLOAD_BATCH_DELAY`, `GOBUILDD_UPLOAD_BATCH_ITEMS`, `GOBUILDD_UPLOAD_BUFFER_BYTES`, `GOBUILDD_UPLOAD_CONCURRENCY`, `GOBUILDD_UPLOAD_SMALL_MAX`, `GOBUILDD_UPLOAD_TIMEOUT` |
  | Trace env vars | `GOCACHED_TRACE`, `GOCACHED_TRACE_ATTRS`, `GOCACHED_TRACE_BASE_DIR`, `GOCACHED_TRACE_EXPORT_BATCH`, `GOCACHED_TRACE_EXPORT_CONCURRENCY`, `GOCACHED_TRACE_FILE`, `GOCACHED_TRACE_KEY`, `GOCACHED_TRACE_RUSAGE`, `GOCACHED_TRACE_SESSION_DIR`, `GOCACHED_TRACE_SKIP`, `GOCACHED_TRACE_URL_TEMPLATE` | `GOBUILDD_TRACE`, `GOBUILDD_TRACE_ATTRS`, `GOBUILDD_TRACE_BASE_DIR`, `GOBUILDD_TRACE_EXPORT_BATCH`, `GOBUILDD_TRACE_EXPORT_CONCURRENCY`, `GOBUILDD_TRACE_FILE`, `GOBUILDD_TRACE_KEY`, `GOBUILDD_TRACE_RUSAGE`, `GOBUILDD_TRACE_SESSION_DIR`, `GOBUILDD_TRACE_SKIP`, `GOBUILDD_TRACE_URL_TEMPLATE` |
  | Metrics | `gocached_requests_total`, `gocached_bytes_total`, `gocached_request_duration_seconds`, `gocached_batch_size` | `gobuildd_requests_total`, `gobuildd_bytes_total`, `gobuildd_request_duration_seconds`, `gobuildd_batch_size` |
  | Pushgateway job, auth realm | `gocached` | `gobuildd` |
  | HTTP header | `Gocached-Node-Tag` | `Gobuildd-Node-Tag` |
  | Batch part headers | `Gocached-Action-Id`, `Gocached-Output-Id`, `Gocached-Size`, `Gocached-Kind`, `Gocached-Time` | `Gobuildd-Action-Id`, `Gobuildd-Output-Id`, `Gobuildd-Size`, `Gobuildd-Kind`, `Gobuildd-Time` |
  | Span attributes | `gocached.*`: `action_id`, `backend`, `batch_size`, `cache.result`, `cpu.system`, `cpu.user`, `exit_code`, `failed`, `kind`, `memory.peak`, `node_tag`, `output`, `package`, `size`, `skipped`, `tool`, `upload`, `uploaded` | `gobuildd.*`, same suffixes |
  | Private cache dir | `<user cache dir>/gocached` | `<user cache dir>/gobuildd` |
  | Trace session base dir | `<temp dir>/gocached-trace` | `<temp dir>/gobuildd-trace` |
  | Trace file of `trace exec --go` without an exporter | `gocached-trace.jsonl` | `gobuildd-trace.jsonl` |
  | Log and error prefixes | `gocached: `, `gocached prog`, `gocached toolexec: `, `gocached trace: `, `gocached upload: ` | `gobuildd: `, `gobuildd prog`, `gobuildd toolexec: `, `gobuildd trace: `, `gobuildd upload: `; server log lines use `gobuildd-server: ` |

## [0.6.2] - 2026-11-21

### Added

- `trace exec --preset name[,name]` (repeatable) and its shorthand `--go` put a preset in the command's environment, so the go commands of any command (sh, make, ...) inherit it. The `go` preset sets what `trace go` set.

### Removed

- **Breaking:** `gocached trace go`. Use `gocached trace exec --go -- go <go args>`.

## [0.6.0] - 2026-11-21

### Added

- `trace begin` and `trace exec` take `-k internal|server|client|producer|consumer` (default `internal`) to set the span kind; tool and `GOCACHEPROG` spans stay internal.
- `trace end --exit-code N` sets `process.exit.code` and, when N is not 0, status error, as `trace exec` does; `--status ok|error` sets the status directly and `-m` its message.
- `gocached trace set -a k=v...` adds attributes to the open span in `TRACEPARENT`. Each call writes its own file, merged when the span ends or is exported, so concurrent calls are safe. Like the other trace commands it warns and exits 0 on runtime errors.
- `gocached trace go [-n name] [-s service] [-k kind] [-a k=v]... -- [go args...]`: `trace exec` of `go` with build tracing preset. Only variables absent from the environment are set (set but empty counts as set): `GOCACHED_TRACE=1`, `GOCACHEPROG=<gocached> prog`, `GOCACHED_SHARE=1` (not with `GOCACHED_DIR`) and `GOCACHED_TRACE_RUSAGE=1`; `-toolexec=<gocached> toolexec` is appended to `GOFLAGS` unless it has a `-toolexec`. Paths with spaces are quoted for go's field splitting. With `GOCACHE=off` nothing cache-related is set; without an exporter it exports to `gocached-trace.jsonl`. It is the one opt-in exception to gocached never setting `GOFLAGS` (ADR 0006) and to private mode by default (ADR 0003).
- `GOCACHED_TRACE_RUSAGE`: when set, toolexec tool spans and `trace exec` spans carry the child process's CPU user and system time (`gocached.cpu.user`, `gocached.cpu.system`, double seconds) and peak memory (`gocached.memory.peak`, int bytes; `Rusage.Maxrss` on Unix, `PeakWorkingSetSize` on Windows). Off by default.
- Batched trace export: spans are sent in batches of `GOCACHED_TRACE_EXPORT_BATCH` (default 512), `GOCACHED_TRACE_EXPORT_CONCURRENCY` (default 4) at once, built from whole spool files, so a large session no longer hits a collector's body limit. A spool file is removed once all its spans are sent; a failed batch keeps only its files for the next export.
- `OTEL_EXPORTER_OTLP_TRACES_COMPRESSION` / `OTEL_EXPORTER_OTLP_COMPRESSION`: `gzip` or `none` (default) for OTLP/HTTP export.
- Each session export prints `gocached trace: exported N spans of trace <trace_id>` on stderr, one line per trace in the session, or the trace URL from `GOCACHED_TRACE_URL_TEMPLATE` (`{trace_id}` is replaced).
- `trace begin --key K` derives the span (its span ID, the trace ID without a parent, and the session directory) from K instead of `GOCACHED_TRACE_KEY`, so every job of a pipeline computes the same pipeline traceparent from, say, the pipeline ID; each job's own spans keep its own `GOCACHED_TRACE_KEY` and become children of the pipeline span. `--no-record` only prints the traceparent, for jobs that do not close the pipeline span. `--start T` sets the start time, RFC 3339 or Unix seconds.
- Docs: build tracing examples in `docs/en/examples/` (single job with `trace go` and staticcheck, with output from a real run; multi-job pipelines for GitLab CI and GitHub Actions), translated under `docs/zh-CN/`.

### Changed

- **Breaking:** span attributes are typed. `process.exit.code`, `gocached.exit_code`, `gocached.size` (bytes) and `gocached.batch_size` are now exported as OTLP `intValue` instead of `stringValue`; queries and dashboards that compare them as strings must change. Attributes from `-a` and `GOCACHED_TRACE_ATTRS` stay strings. Spooled spans are read back with their types.
- **Breaking:** `cache upload` is one span per upload request instead of one per object, with a span link (OTLP `links`) to the `cache put` span of each object in the batch (none when `cache.put` is skipped). Objects dropped because their kind was refused while queued count in `gocached.batch_size` and `gocached.skipped`; a batch of only such objects still has its span. Its attributes are `gocached.batch_size` and the int counts `gocached.uploaded`, `gocached.skipped` and `gocached.failed`; it no longer has `gocached.action_id`, `gocached.kind`, `gocached.size` or `gocached.upload`. Each failed object is an `upload failed` span event (OTLP `events`) with its action ID, kind, size and `exception.message`. Links and events round trip through the spool.

## [0.5.0] - 2026-11-21

### Added

- `gocached trace begin|end|export`: open and close build trace spans from a CI script (`export TRACEPARENT=$(gocached trace begin -n build)`), with flags `-n`, `-s` and repeatable `-a k=v`. The current span is the standard `TRACEPARENT`/`TRACESTATE`; an incoming one is the parent. `GOCACHED_TRACE_KEY` makes the outermost span ID (and, without a parent, the trace ID) repeatable. Spans are spooled as OTLP JSON in a trace session directory (`GOCACHED_TRACE_SESSION_DIR`, or `GOCACHED_TRACE_BASE_DIR`, default `<tmp>/gocached-trace`) and exported by `trace end --export` or `trace export [--all]` to `GOCACHED_TRACE_FILE` and/or an OTLP/HTTP endpoint (`OTEL_EXPORTER_OTLP_*`). Service and attributes default from `OTEL_SERVICE_NAME`, `GOCACHED_TRACE_ATTRS` and `GOCACHED_NODE_TAG`. Trace commands fail only on misuse (bad flags, unknown subcommand); on runtime errors they warn and exit 0, and tracing never blocks or changes go's own build. See ADR 0007.
- `gocached trace exec [-n name] [-s service] [-a k=v]... -- cmd [args...]`: runs one command in a span (status error and `process.exit.code` on failure), exports at the outermost level, forwards interrupt and terminate signals and exits with the command's exit code.
- Tool spans: with `GOCACHED_TRACE` set, `gocached toolexec` spools one span per tool run, named `<tool> <package>`, under the current `TRACEPARENT`, with the tool, package, `gocached.action_id` from `-buildid`, output and exit code. `-V=full` probes are not recorded, and nothing is recorded without a `TRACEPARENT`. `GOCACHED_TRACE_SKIP` drops them by skip key (`tool.compile`, `tool.asm`, `tool.link`, `tool.cgo`, `tool.vet`, `tool.other`). Tracing warnings never reach the tool's stderr, which go caches and replays: they go to a capped `warnings.log` in the trace session, printed and removed by `trace export`.
- Prog spans: with `GOCACHED_TRACE` set and a `TRACEPARENT`, `gocached prog` records a `gocacheprog` session span and spans `cache get` (attribute `gocached.cache.result` `hit` or `miss`), `cache put` and `cache upload`, each with `gocached.action_id` (the 20-character prefix of compile's `-buildid`), spooled on close after the upload drain. `GOCACHED_TRACE_SKIP` drops them by skip key (`cache.session`, `cache.get.hit`, `cache.get.miss`, `cache.put`, `cache.upload`).

## [0.4.0] - 2026-11-17

The wire protocol changes in a way that breaks compatibility with v0.3: client and server must be upgraded together.

### Added

- Batched uploads: the client queues uploads and sends many small objects in one request. Tuned by `GOCACHED_UPLOAD_BATCH_ITEMS` (256), `GOCACHED_UPLOAD_BATCH_BYTES` (4194304), `GOCACHED_UPLOAD_SMALL_MAX` (1048576), `GOCACHED_UPLOAD_BATCH_DELAY` (10ms), `GOCACHED_UPLOAD_CONCURRENCY` (4), `GOCACHED_UPLOAD_BUFFER_BYTES` (67108864) and `GOCACHED_UPLOAD_TIMEOUT` (30s, per request). The server reads the first two as hard limits and answers `413` beyond them.
- `gocached_batch_size` histogram: objects per request.
- `GOCACHED_NODE_TAG` on the client, sent as the `Gocached-Node-Tag` header. The server adds it as a `node_tag` label to every metric (`invalid` for a malformed header) and to its error logs.

### Changed

- **Breaking:** the cache API is `PUT /cache/batch` (`multipart/mixed`, per-object JSON results) and `POST /cache/batch-get`. `GET`/`PUT /cache/{actionID}` are removed, and so are `415` and `Gocached-Rejected-Kind`: a refused kind is the per-object result `skipped`. See ADR 0005.
- **Breaking:** the stats line's `kinds=<kind>:<put>/<skipped>` is replaced by `upload_kinds(skipped/uploaded)=<kind>:<skipped>/<uploaded>`. Failed uploads count in neither number. See the README for each field.
- **Breaking:** `gocached_requests_total` and `gocached_bytes_total` count objects, not requests; `gocached_bytes_total` counts content bytes of stored puts and get hits. `gocached_request_duration_seconds` is per batch request. Every metric gains a `node_tag` label.

## [0.3.1] - 2026-11-15

### Fixed

- A unit test for skipped kinds assumed uploads finish in order and failed intermittently on Windows. No change to the binaries.

## [0.3.0] - 2026-11-14

Defaults and metrics change in ways that break compatibility with v0.2.0.

### Added

- Entry kinds: gocached recognizes each uploaded object as `index`, `archive`, `testlog`, `empty` or `other` from its first bytes.
- `GOCACHED_SKIP_KINDS`, for both `prog` and `serve`: a comma-separated list of kinds, `none` or `all`. The client stores those kinds locally but does not upload them; the server refuses them with `415` and a `Gocached-Rejected-Kind` header. Gets are not affected.
- Uploads declare their kind with `?kind=`. The server refuses a declared skipped kind without reading the body, and otherwise checks the body itself.
- The client stats line gains `skip`, `rejected` and a per-kind `kinds=` field. A refused kind is not an upload failure, does not trip the breaker, and is not uploaded again in that go command.
- README: recommends `GODEBUG=goindex=0` in CI, with its source.

### Changed

- **Breaking:** `gocached_requests_total` gains a `kind` label (the kind of a put object, empty otherwise) and the put results `skipped` and `corrupt`. `corrupt` replaces `gocached_verify_failures_total`, which is removed; such puts no longer count as `rejected`.
- **Breaking:** by default, package and module indexes are no longer uploaded or accepted (`GOCACHED_SKIP_KINDS=index`). Set `GOCACHED_SKIP_KINDS=none` on both sides for the old behavior.

## [0.2.0] - 2026-11-08

Configuration changes break compatibility with v0.1.0.

### Removed

- **Breaking:** `GOCACHED_CACHE_DIR` is removed, with no alias. `gocached serve` now reads its cache dir from `GOCACHED_DIR`, like `gocached prog`.

### Changed

- **Breaking:** `gocached serve` defaults to the private cache dir `<user cache dir>/gocached`, created if missing, instead of requiring a cache dir to be set.
- **Breaking:** the check for go's `README` in the cache dir moved behind `GOCACHED_SHARE=1`. In the default private mode, neither `serve` nor `prog` checks for it.
- The Docker image sets `GOCACHED_DIR=/cache` and `GOCACHED_SHARE=1`, so it serves a host GOCACHE mounted at `/cache`.
- The module targets Go 1.25.

### Added

- `GOCACHED_SHARE=1` turns on shared mode for both `prog` and `serve`: the cache dir is the host GOCACHE (`GOCACHED_DIR`, otherwise `go env GOCACHE`, otherwise `$GOCACHE` or `<user cache dir>/go-build`, with a log line, if `go` is unusable). The dir must hold go's `README`, and `GOCACHE=off` is an error.
- On Windows, renames in the cache dir retry on transient sharing-violation and access-denied errors.

## [0.1.0] - 2026-11-08

- Initial release: `gocached prog` GOCACHEPROG client and `gocached serve` HTTP cache server.

[0.15.3]: https://github.com/yanang007/gobuildd/compare/v0.15.2...v0.15.3
[0.15.2]: https://github.com/yanang007/gobuildd/compare/v0.15.1...v0.15.2
[0.15.1]: https://github.com/yanang007/gobuildd/compare/v0.15.0...v0.15.1
[0.15.0]: https://github.com/yanang007/gobuildd/compare/v0.14.2...v0.15.0
[0.14.2]: https://github.com/yanang007/gobuildd/compare/v0.14.1...v0.14.2
[0.14.1]: https://github.com/yanang007/gobuildd/compare/v0.14.0...v0.14.1
[0.14.0]: https://github.com/yanang007/gobuildd/compare/v0.13.1...v0.14.0
[0.13.1]: https://github.com/yanang007/gobuildd/compare/v0.13.0...v0.13.1
[0.13.0]: https://github.com/yanang007/gobuildd/compare/v0.12.0...v0.13.0
[0.12.0]: https://github.com/yanang007/gobuildd/compare/v0.11.0...v0.12.0
[0.11.0]: https://github.com/yanang007/gobuildd/compare/v0.10.2...v0.11.0
[0.10.2]: https://github.com/yanang007/gobuildd/compare/v0.10.1...v0.10.2
[0.10.1]: https://github.com/yanang007/gobuildd/compare/v0.10.0...v0.10.1
[0.10.0]: https://github.com/yanang007/gobuildd/compare/v0.9.0...v0.10.0
[0.9.0]: https://github.com/yanang007/gobuildd/compare/v0.8.0...v0.9.0
[0.8.0]: https://github.com/yanang007/gobuildd/compare/v0.7.0...v0.8.0
[0.7.0]: https://github.com/yanang007/gobuildd/compare/v0.6.2...v0.7.0
[0.6.2]: https://github.com/yanang007/gobuildd/compare/v0.6.1...v0.6.2
[0.6.0]: https://github.com/yanang007/gobuildd/compare/v0.5.0...v0.6.0
[0.5.0]: https://github.com/yanang007/gobuildd/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/yanang007/gobuildd/compare/v0.3.1...v0.4.0
[0.3.1]: https://github.com/yanang007/gobuildd/compare/v0.3.0...v0.3.1
[0.3.0]: https://github.com/yanang007/gobuildd/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/yanang007/gobuildd/compare/v0.1.0...v0.2.0
[0.1.0]: https://github.com/yanang007/gobuildd/releases/tag/v0.1.0
