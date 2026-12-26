# Remote compile dispatch to an executor

Some CI runners are old and small, and compiling a few large monolithic packages on them runs out of memory and kills the job, although the compiled output is only a few hundred MB. `gobuildd toolexec` may now send the `compile` of selected packages to an **executor** on a bigger machine (#65). This is offloading, not distributed compilation: there is no scheduler and v1 has one execution node. The goal is that matching packages no longer OOM the runner; build time should not get noticeably worse, but speed is not the main metric.

This supersedes the "Not now" section of [ADR 0006](0006-toolexec-observes-only.md). toolexec may now move where `compile` runs, but it keeps the rest of ADR 0006:

- it forwards `-V=full` unchanged, so action IDs do not change;
- dispatched output is byte-identical to a local compile, so dispatched and local builds share one cache;
- it never writes to the tool's stderr, because `go` replays a compile's output on every cache hit;
- with `GOBUILDD_DISPATCH_PACKAGES` empty it keeps the zero-cost exec path.

The package selection uses the rule language of `GOBUILDD_SKIP_COMMANDS` ([ADR 0009](0009-skip-remote-by-parent-command.md)), matched against `TOOLEXEC_IMPORTPATH` with its ` [p.test]` suffix removed.

## What is dispatched

v1 dispatches only `compile`; the interfaces leave room for other tools. cgo and PGO packages can be dispatched, because cgo's generated files and the profile are plain local inputs. A compile is dispatched only when the client can map every input it reads to a local file: an unknown flag or an `@` response file means a local compile, and the flag table is tied to Go versions so a newer Go with new flags is safely unknown.

**No `-trimpath`, no dispatch.** Without it the output embeds absolute source paths, so it cannot equal a local build and would poison the shared cache.

## Paths and the input root

The executor runs each action in its own directory, the **input root**. The client rewrites every path in the command line to a relative path under the input root with `/` separators, and writes rewritten copies of importcfg and embedcfg as new blobs. `-trimpath` prefixes are the one place an absolute path is needed: compile honours only absolute `-trimpath` prefixes (verified), so the client writes `${INPUT_ROOT}` there and only the server fills it in, and only inside `-trimpath`. The placeholder is not expanded anywhere else, so a source file or flag value cannot smuggle in a server path. With the rewritten prefix trimmed to the same replacement as on the client, the output contains the same paths as a local `-trimpath` build.

The outputs (`-o`, `-asmhdr`) are streamed back and digest-checked; stdout and stderr come inline. Go performs the final build ID rewrite and cache put locally.

For a complete packed Go archive with the standard placeholder, a client that accepts references can download the original bytes from a finalized cache object. When policy permits, the server hashes the archive with every placeholder zeroed and rewrites every occurrence with Go's content ID. Only the subsequent cache put has Go's full action ID. The executor can already store the finalized bytes by their SHA-256 output ID, so it creates no action entry. If either side skips `archive`, the client declines references or publication fails, the executor stores the original output in scratch.

Each execute response output retains its original digest and size. Its optional `queries` array holds ordered pairs of unescaped `key` and `value` strings. For an archive the single pair is `ref` and `cache:<outputID>`. The client escapes each component once and appends the pairs in order to the blob GET, preserving repeated keys. A plain blob has no query. The executor opens the finalized archive by output ID and reverses the rewrite only in the download stream. The client verifies the original digest. An invalid reference, a trim or a corrupt download can thus trigger local compilation.

The separate reference commit in [ADR 0005](0005-batched-wire-and-client-upload-queue.md) binds Go's action ID to the same finalized bytes by output ID, regardless of endpoint URLs. If the destination lacks the output at commit time, it replies `need_body` and the ordinary upload supplies the bytes.

## Inputs in a content-addressed store

The model follows REAPI and addresses content by sha256 digest: the client computes the digest of every input, the server answers which blobs it is missing (like REAPI `FindMissingBlobs`), the client uploads those from local disk, the server executes, and the client downloads the outputs. The server decides whether the inputs are complete. Correctness therefore does not depend on whether `gobuildd prog` has finished uploading dependency archives: at toolexec time every input is on local disk, so anything missing is uploaded directly.

The executor receives one `cas.CAS` from `executor/cas` at startup. `cas.Digest` holds the SHA-256 hash alone. `Missing` checks a batch using metadata only. For each missing input, the client sends the exact `Content-Length` (including zero) and the server verifies the size and SHA-256. `Put` takes the size explicitly. Staging copies each `Open` stream into an action-private file, so storage needs no local path and later eviction cannot affect a running compile.

A standalone executor can wrap one scratch backend in `cas.CacheAdapter`, which uses only output IDs and ignores hints. `gobuildd-server` uses `cas.Router` over two adapters, one for its local cache (the host GOCACHE in shared mode) and one for private scratch. `CacheArtifact` writes go to the server cache. `Input`, `Output` and `Unknown` writes go to scratch. Reads check the server cache first, except for raw `Output` reads, which try scratch first. Only misses consult the second store. A hit never fills the other store.

Only scratch uses `disk.WithCapacity`. It requires an exclusive directory and counts each distinct output once. On restart it rebuilds least-recently-used order from output file modification times. The soft cap lets scratch keep a newly stored blob even if it alone exceeds the limit. Ordinary cache directories incur no capacity scan or eviction. The old flat scratch files are ignored and excluded from the byte count.

## Wire: REAPI-shaped HTTP + JSON

v1 uses HTTP + JSON whose messages mirror REAPI fields (Digest, input files, Command, Platform, ExecuteResponse, FindMissingBlobs); blobs travel as raw bytes on their own endpoints. Custom platform properties use a `gobuildd.` prefix. Like `internal/wire`, the protocol is unversioned because client and server ship together (ADR 0008).

We left gRPC out. Measured on go1.25.12, linking gRPC and remote-apis grows the client from 7.1 MB to 13.7 MB and adds about 35 ms to each process start on Windows, and toolexec pays that once per tool run, thousands of times per build. A gRPC adapter on the server, a gRPC client behind a build tag, and moving the cache protocol to REAPI are later evaluations.

There is no REAPI ActionCache, because `go` already caches by action ID. There is no session or `init` call in v1; prewarming from repo and commit may come later as an optional capability. There is no scheduler: one executor URL, one node.

## Failure classes and fallback

An ExecuteResponse carries `status`, `fallback` and `message`. `fallback` says whether the client may compile locally instead. The server decides it and the client obeys, because only the server knows whether a failure belongs to the code or to the executor.

| Case | status | fallback |
|---|---|---|
| compile exited non-zero (code error, including an ICE) | `compile_error` | no; stdout, stderr and exit code are returned as is |
| input blobs missing | `missing_inputs` | the client uploads once and retries, then falls back |
| compile killed by a signal (OOM, limits) or could not start | `exec_failed` | yes |
| no matching toolchain, demand above capacity, queue timeout | `no_toolchain`, `rejected_resources`, `queue_timeout` | yes |
| staging error, disk full, other server errors | `internal_error` | yes |
| network error, 5xx, unparsable response | decided by the client | yes |

A `compile_error` does not fall back because a local compile would fail the same way and run twice. Fallback messages never go to the tool's stderr; they appear in the tool span attribute `gobuildd.dispatch` (`remote`, `fallback:<reason>` or `local`) and in the `gobuildd prog` stats line.

## Toolchains and cross-platform dispatch

The server has no internet access, so the operator preinstalls toolchains and the server discovers them by glob (mise installs, `~/sdk/go*`, GOTOOLCHAIN modules in GOMODCACHE, `/usr/local/go`, plus configured paths). Each `compile` found is run with `-V=full`, and that output is the match key, exact down to the patch release and any experiment suffix; this is the same string `go` hashes into the action ID. There is no download on demand; a missing toolchain is logged once with the exact version to install. The server runs only tools it has registered, never a path the client names.

**Cross-platform dispatch is cross compilation.** The server runs its own native compile with the client's target `GOOS`, `GOARCH`, `GOAMD64`, `GOARM`, `GOEXPERIMENT` and similar variables, so any client OS can dispatch to any server OS and the host platform is not part of the toolchain key. That cross-host output is byte-identical is a claim, not a given: the cross-platform replay test (round 2, #75) must confirm it for every client→server OS pair.

The environment is built from an allowlist and never inherits the server's own. Each action gets its own directory, and the executing process cannot write to the host GOCACHE, the scratch CAS or other actions' directories. A dropped request connection cancels the action: the server kills compile, releases its resources and removes the directory; leftover directories are cleared at startup.

## Admission with abstract resources

The executor protects its own machine with abstract, unitless resource dimensions, each with a capacity (e.g. `cpu=32,mem=64`). Server-side rules in the same rule language map import paths to demand, first match wins, and unmatched packages use a default. An action starts only when every dimension fits, otherwise it waits in FIFO order. Demand above capacity is rejected at once, and a wait past the client's deadline (`GOBUILDD_DISPATCH_TIMEOUT`) falls back. The units are left to the operator because the memory a compile needs is known from experience with the package, not measurable up front.

## Client settings and observability

The client reads `GOBUILDD_EXEC_URL` (default `GOBUILDD_URL`), `GOBUILDD_DISPATCH_PACKAGES` (empty by default, which keeps the zero-cost path), `GOBUILDD_DISPATCH_TIMEOUT` (total time for queueing and execution before falling back) and `GOBUILDD_EXEC_DEBUG_RECORD=<dir>`, the directory for all exec debug output. In v1 it records each dispatched action with all its input blobs and the result, which is enough to replay the action against an empty server.

Users see the outcome in the tool span attribute `gobuildd.dispatch` and in the `gobuildd prog` stats line, e.g. `dispatch=12 fallback=3(no_toolchain:go1.25.12)`. toolexec appends one record per decision to a spool file that prog reads at exit, because toolexec cannot print anything itself. The server exports RED metrics with `node_tag`: `gobuildd_exec_actions_total{tool,go_version,goos,goarch,result}`, `gobuildd_exec_duration_seconds{tool,go_version,phase}`, per-dimension resource in-use and capacity gauges, queue length and `gobuildd_exec_input_bytes_total{source}`. `go_version` comes from the client, so its label values are validated and length-capped.

`cas.MetricsWrapper` reports bytes read once when an input stream closes. The router wraps each store so the callback receives the actual source (`gocache` or `cas`) and request context. Standalone storage can use the same wrapper with the default source `cas`. The HTTP handler counts successful input uploads separately as `upload`. Probes, storage writes and output downloads add no input bytes.

## Tests

Round 1 is the e2e suite on each OS: dispatched output must equal a local compile byte for byte, over shared fixtures (multi-package build, internal and external tests and testmain, cgo, embed, assembly, `-cover`, PGO, cross-compiled targets, and the fallback cases). These runs record their actions with `GOBUILDD_EXEC_DEBUG_RECORD`. Round 2 replays each OS's recordings against the servers of the other two, covering all six client→server pairs; this is what backs the cross-host byte-identity claim above.

## Package layout

`backend/` is renamed to `cache/` (`cache/{disk,remote,breaker,chain}`) so that "backend" stops meaning both storage and execution, and a new public `executor/` package holds the Action/result interface with `executor/remote` as its HTTP client. Like `cache`, it is documented as unstable (ADR 0008).

_Amended by #161: an `@` response file no longer means a local compile. `gobuildd toolexec` expands every `@file` argument before building the invocation, so dispatch plans from the full argv, and a compile whose arguments arrive in a response file is dispatched like an inline one. The `response_file` fallback reason stays only as a backstop: it appears if an `@` argument is left after expansion. An unknown flag still means a local compile. The response file is only how the local command line is passed, never an input: the dispatched Command carries the expanded arguments, rewritten as above, so it does not depend on the client OS's command line limit._

_Amended: the executor never passes compile an argument that starts with `@`. compile expands every such argument as a response file before it parses flags, including a flag's separate value, so `executor.CheckCompileInRoot` refuses any `@` argument in a dispatched command line. Otherwise a staged input could carry arguments the input-root check never sees. A joined `-flag=@x` starts with `-`, compile does not expand it, and it is checked like any other value._
