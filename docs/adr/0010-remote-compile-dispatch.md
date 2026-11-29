# Dispatch selected Go compiles to a single executor

Some CI runners run out of memory compiling a large package even though its archive fits comfortably on disk. The operator can select these packages for compilation on a larger host. Success means the runner can finish the build without a material slowdown. One configured executor suffices for this workload, so v1 has no scheduler. [Parent issue #65](https://github.com/yanang007/gobuildd/issues/65)

## Eligibility and cache identity

Dispatch supersedes the “Not now” decision in [ADR 0006](0006-toolexec-observes-only.md) for `compile`. The wrapper forwards `-V=full` unchanged, preserving Go's action IDs. A dispatched compile must produce byte-identical output to a local compile so both can share Go's cache. The compiler owns its stdout, stderr and exit code. The wrapper never writes its own diagnostics to the tool's stderr because Go replays compiler output on cache hits.

`GOBUILDD_DISPATCH_PACKAGES` defaults to empty. With dispatch disabled, the wrapper does no dispatch work and keeps the existing direct-exec path when tracing is off. With rules configured, it matches `TOOLEXEC_IMPORTPATH` after removing the ` [p.test]` suffix. The rules use the same comma-separated RE2 syntax, first-match order and `!` exclusions as `GOBUILDD_SKIP_COMMANDS`. [ADR 0009](0009-skip-remote-by-parent-command.md)

Only `compile` is eligible in v1, though an action names its tool so other tools can be added later. A compile without `-trimpath` stays local because its output embeds absolute source paths. The client must also be able to map every input the compiler reads to a local file. The version-specific argument model in `protocol/toolexec` distinguishes input paths, output paths and values. It reports unknown flags and `@` response files to the caller, which runs the original command locally. Generated cgo files and PGO profiles qualify under the same rule as ordinary sources.

## Recreate the compile on the executor

The client rewrites file paths to relative paths under the input root, using `/` separators across host platforms. It produces new blobs for importcfg and embedcfg so their embedded paths resolve there too. The compiler requires absolute prefixes for `-trimpath` to take effect. The client therefore represents the staging directory with the literal `${INPUT_ROOT}` in these prefixes. Only the server knows the absolute staging path. It substitutes that path only inside `-trimpath`.

For source line directives, the action can carry the original filename and its logical name for each staged source. Go 1.27 resolves these filenames against the source argument directory before applying `-trimpath`. The client computes the logical name with its native path rules. The executor computes the compiler's staged spelling with its own native path rules and adds an exact trimpath rewrite. This preserves the source bytes across operating systems.

For each action the client computes the digest of every input, asks the server which blobs it lacks, uploads those from local disk, requests execution and downloads the outputs. The server decides completeness. A dependency archive may still be waiting in the upload queue of `gobuildd prog`, but it is already available on the runner. There is no initialization request or execution session. Prewarming from a repository and commit SHA could be added later as an optional native-executor capability.

The executor first looks up each digest among the SHA-256-named output files in the host GOCACHE, which it treats as read-only. It then checks a separate scratch CAS with a size cap and LRU eviction. New uploads go only to the scratch CAS. A dependency archive already present in the host GOCACHE saves an upload and consumes no scratch space.

The wire uses HTTP and JSON shaped like the Remote Execution API (REAPI). Messages carry digests, input files, a Command, a Platform, FindMissingBlobs and an ExecuteResponse. Custom platform properties start with `gobuildd.`. Separate endpoints stream raw blobs. Go already caches by action ID, so the executor has no ActionCache. On go1.25.12, linking gRPC and remote-apis grew the client from 7.1 MB to 13.7 MB and added about 35 ms per process start on Windows. Go starts the wrapper once per tool invocation. A server gRPC adapter, a build-tagged gRPC client and moving the cache protocol to REAPI remain future evaluations.

The response carries each compiler diagnostic stream inline up to 1 MiB. Clients advertise support for larger streams with the `X-Gobuildd-Diagnostic-Blobs: 1` HTTP header. The executor then returns a CAS digest (`stdoutDigest` or `stderrDigest`) for a larger stream. When the client lacks this capability, the executor permits a local retry so Go receives complete diagnostics. The client streams output files such as `-o` and `-asmhdr` back to their local destinations and checks their digests. The local Go command still rewrites the build ID and performs the cache put. As a consequence, `gobuildd prog` uploads the rewritten archive again in v1.

## Toolchains, isolation and admission

A flag enables the executor in `gobuildd-server`, reusing its token authentication, node tag and metrics. Operators preinstall toolchains for the offline server. Discovery searches mise installs, `~/sdk/go*`, GOTOOLCHAIN modules in GOMODCACHE, `/usr/local/go` and configured paths. The server probes each native `compile` with `-V=full` and requires an exact match, including the patch release. For a missing toolchain it logs the exact version to install. It never downloads tools on demand.

Cross-platform dispatch is cross compilation. The executor runs its registered native compiler with the client's target settings, including `GOOS`, `GOARCH`, architecture options such as `GOAMD64` and `GOARM`, and `GOEXPERIMENT`. Host OS and architecture are outside the toolchain match key. The client supplies a tool name, version string and target. The server runs only registered tools and builds the environment from an allowlist without inheriting its own environment. Each action has a private execution directory. The compiler cannot write to the host GOCACHE or another action's directory.

The operator models capacity using abstract, unitless resource dimensions such as `cpu=32,mem=64`. Server-side import-path regexes assign demand by first match, with a default for unmatched packages. This lets the operator reserve more capacity for known large packages. Demand above any dimension's capacity is rejected immediately. Other actions wait in FIFO order and start when all their dimensions fit. `GOBUILDD_EXEC_URL` defaults to `GOBUILDD_URL`. The client's `GOBUILDD_DISPATCH_TIMEOUT` covers queueing and execution together. A dropped request cancels the action, kills the compiler, releases its resources and removes its directory. Startup clears directories left by interrupted actions.

## Failure and fallback

An ExecuteResponse carries `status`, `fallback` and `message`. The server classifies execution failures and the client obeys its fallback decision. A compiler diagnostic must reach Go only once, while an unavailable executor should let the build proceed locally.

| Outcome | Status | Client behaviour |
| --- | --- | --- |
| Compiler exits non-zero, including an internal compiler error | `compile_error` | Return stdout, stderr and the exit code unchanged. No fallback. |
| Server lacks input blobs | `missing_inputs` | Upload the missing blobs and retry once. Fall back if they are still missing. |
| Compiler cannot start or is killed by a signal, including OOM or a limit | `exec_failed` | Fall back. |
| No matching compiler, demand exceeds capacity, or the queue wait expires | `no_toolchain`, `rejected_resources`, `queue_timeout` | Fall back. |
| Staging failure, disk full or another internal error | `internal_error` | Fall back. |
| Network failure, HTTP 5xx or unparsable response | No usable execution response | The client decides to fall back. |

## Measurement and verification

Each tool span records `gobuildd.dispatch` as `remote`, `fallback:<reason>` or `local`. The wrapper appends outcomes to a spool that `gobuildd prog` reads at exit for its stats line, for example `dispatch=12 fallback=3(no_toolchain:go1.25.12)`. Server metrics include the node tag (`node_tag`) and report:

- Action counts in `gobuildd_exec_actions_total{tool,go_version,goos,goarch,result}`.
- Queue, stage and run durations in `gobuildd_exec_duration_seconds{tool,go_version,phase}`.
- Capacity and in-use gauges per resource dimension, and queue length.
- Input bytes in `gobuildd_exec_input_bytes_total{source}`, with `gocache`, `cas` and `upload` as sources.

The server validates and length-caps `go_version` labels. The public `executor/` package represents execution and the cache backend tree becomes `cache/{disk,remote,breaker,chain}`. This gives storage and execution distinct public interfaces.

Round 1 compares local and dispatched compiler output byte for byte in each OS job and requires a tool span with `gobuildd.dispatch=remote`. Fixtures cover a multi-package build, internal and external tests and testmain, cgo, embedding, assembly, coverage, PGO and cross-compiled targets. Failure fixtures cover an unknown flag, a missing toolchain, a server outage and a compiler error that must reach Go without fallback. `GOBUILDD_EXEC_DEBUG_RECORD=<dir>` collects execution debug output, including each dispatched action, every input blob and its result, so a fresh executor can replay it.

Cross-host byte identity is a claim that round 2 must confirm. Linux, macOS and Windows each replay round 1 recordings from the other two operating systems against an initially empty executor and compare their outputs to the recorded bytes. Together the six directed client-to-server pairs exercise path rewriting and the native compiler on different hosts.
