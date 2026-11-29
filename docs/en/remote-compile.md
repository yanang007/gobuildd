# Remote compile dispatch

Use a larger machine for the packages that exhaust memory on a CI runner. Go still checks its build cache first. On a miss, `gobuildd toolexec` can send the selected `compile` invocation to one `gobuildd-server -executor`. Go handles the returned archive, build ID and cache put on the runner. A cache hit skips the compiler entirely.

## Select packages on the client

Start an executor with a matching Go installation, then set these variables in the client shell. Replace the URL and import path with those of your executor and package.

```sh
export GOBUILDD_EXEC_URL=http://builder.intranet:8080
export GOBUILDD_DISPATCH_PACKAGES='^example[.]com/big(_test)?$'
export GOCACHEPROG='gobuildd prog'
go test -trimpath -toolexec='gobuildd toolexec' example.com/big
```

Both `-trimpath` and `-toolexec` are required. The first removes machine-specific paths from outputs, and the second lets Go invoke the wrapper. To apply the flags to multiple commands, set `GOFLAGS="-trimpath '-toolexec=gobuildd toolexec'"`. `GOCACHEPROG` enables the cache client and its per-command stats line. On memory-constrained runners, unset `GOCACHEPROG` to use Go's disk cache with remote dispatch and avoid buffering whole archives in the cache client during transfer.

| Client variable | Default | Purpose |
| --- | --- | --- |
| `GOBUILDD_EXEC_URL` | `GOBUILDD_URL` | HTTP(S) executor base URL. Set it explicitly when cache and executor are on different hosts or only an executor is configured. Both services use `GOBUILDD_TOKEN` and `GOBUILDD_NODE_TAG`. |
| `GOBUILDD_DISPATCH_PACKAGES` | Empty | Comma-separated RE2 patterns on `TOOLEXEC_IMPORTPATH`. First match wins. A leading `!` excludes, and an unmatched package runs locally. Empty or `none` selects nothing. |
| `GOBUILDD_DISPATCH_TIMEOUT` | `10m` | Total deadline for preparing inputs, transfer, queueing, execution and retrieving outputs. Use a positive Go duration or seconds. |
| `GOBUILDD_EXEC_DEBUG_RECORD` | Unset | Record each prepared action under `<dir>/<action hash>/` with `action.json`, `blobs/<sha256>` for every input, and `result.json` (including output digests). These inputs, which include source and dependency archives, allow replay against an empty executor. Recording errors go to `warnings.log` in the configured directory. |

Go names an internal test build `example.com/big [example.com/big.test]`. Matching strips the ` [example.com/big.test]` suffix. External tests retain `example.com/big_test`, hence `(_test)?` above. To include the generated test main too, append `,^example[.]com/big[.]test$`. Put exclusions before wider matches, e.g. `!^example[.]com/big/small$,^example[.]com/big/`.

The wrapper understands the Go 1.25–1.27 compiler argument formats. It can send generated Go sources from cgo, embed files, assembly headers, coverage config and PGO profiles when it can map all inputs to local files. Other tools, including the C compiler, assembler and linker, run locally. Version probes (`-V=full`) pass through unchanged so local and dispatched builds share Go cache keys.

## Configure the executor

| Server variable | Default | Purpose |
| --- | --- | --- |
| `GOBUILDD_EXECUTOR` | Off | Set to `1` or start `gobuildd-server -executor` to enable `/exec/` alongside the cache API. A configured bearer token protects both. |
| `GOBUILDD_EXEC_GOROOTS` | Unset | Additional absolute GOROOT paths or globs, in search order. Separate entries with `:` on Unix and `;` on Windows. |
| `GOBUILDD_EXEC_DIR` | `<cache dir>/executor` | Private, writable scratch directory for one executor. Startup removes abandoned action directories and partial uploads. |
| `GOBUILDD_EXEC_CAS_BYTES` | `4294967296` (4 GiB) | Positive byte limit for the scratch content-addressed store (CAS), including uploads in progress and compiled outputs. Least recently used blobs are evicted. Staging directories need extra disk space. |
| `GOBUILDD_EXEC_CAPACITY` | `cpu=` followed by `GOMAXPROCS(0)` | Total unitless resources as `name=count` pairs, e.g. `cpu=8,mem=16`. Counts are nonnegative integers. |
| `GOBUILDD_EXEC_DEFAULT_DEMAND` | One unit of every capacity dimension | Demand per compile when no positive rule applies. An explicit demand replaces the entire vector, so omitted dimensions cost zero. |
| `GOBUILDD_EXEC_DEMAND_RULES` | Unset | Ordered JSON array of objects with `match` (package rule list) and `demand` (resource assignments). The first matching pattern decides. A negative match uses the default demand. |

```sh
export GOBUILDD_EXEC_CAPACITY='cpu=8,mem=16'
export GOBUILDD_EXEC_DEFAULT_DEMAND='cpu=1,mem=1'
export GOBUILDD_EXEC_DEMAND_RULES='[{"match":"^example[.]com/big(_test)?$","demand":"cpu=2,mem=9"}]'
gobuildd-server -executor
```

Two such large compiles would need 18 memory units. The second waits until the first finishes. The queue is FIFO and its head must fit in every dimension. A request that exceeds total capacity in any dimension is rejected immediately. These numbers control admission. Set them according to measured package costs. A canceled request releases its resources, stops its compiler and removes its action directory.

The executor looks for each input by SHA-256 first in the cache directory (read-only for execution), then in its scratch CAS. The client uploads missing blobs directly. Each compiler gets an allowlisted environment and a private working directory. Writes are confined to its output directory using Landlock ABI 3 or later on Linux, `/usr/bin/sandbox-exec` on macOS, and a write-restricted token and directory ACL on Windows. If the OS or container cannot enforce write confinement, the compile falls back locally (`exec_failed`).

## Install toolchains

Install a complete Go distribution built for the **executor host's** OS and architecture. Use the same patch release as the client. For example, extract the host's Go 1.25.12 distribution to `/opt/toolchains/go1.25.12` and set `GOBUILDD_EXEC_GOROOTS='/opt/toolchains/*'`. Provision each version in its own directory before starting or restarting the service. The offline executor only uses installed compilers.

At startup, the executor searches these roots in order and logs the registered compilers. Within a glob it tries matches in lexical order. The first compiler with a given `go tool compile -V=full` string wins. A client requires an exact full-string match, including patch and experiment suffixes. The executor supplies the client's target (`GOOS`, `GOARCH`, architecture settings and `GOEXPERIMENT`) to its own native compiler, so a Windows runner can use a Linux executor.

1. `GOBUILDD_EXEC_GOROOTS`.
2. The mise data directory (`MISE_DATA_DIR`, otherwise the platform data directory under `mise`), at `installs/go/*` and `installs/go/*/go`.
3. `~/sdk/go*`.
4. `$GOMODCACHE/golang.org/toolchain@v*-go*.<host-os>-<host-arch>` (module cache defaults to `pkg/mod` under the first GOPATH entry).
5. `/usr/local/go` on Unix, then the server binary's build GOROOT when absolute.

### Linux container examples

Both examples use `gobuildd-server:local`, a nonroot image with a writable private cache. To build it for a Linux amd64 executor, run the following at the repository root (use `GOARCH=arm64` for an arm64 executor). Move the resulting binary into an empty Docker build context and run the remaining Docker commands there.

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o gobuildd-server ./cmd/gobuildd-server
```

Save the following as `Dockerfile.base`.

```dockerfile
FROM alpine:3.22
RUN mkdir /cache && chown 65532:65532 /cache
COPY gobuildd-server /usr/local/bin/gobuildd-server
USER 65532:65532
ENV GOBUILDD_DIR=/cache
ENTRYPOINT ["/usr/local/bin/gobuildd-server"]
```

```sh
docker build -f Dockerfile.base -t gobuildd-server:local .
```

**Persistent volume.** Copy each Go release once into a new directory on the volume. Mount the populated volume read-only on each executor container.

```sh
docker volume create gobuildd-toolchains
docker run --rm -v gobuildd-toolchains:/opt/toolchains golang:1.25.12 cp -a /usr/local/go /opt/toolchains/go1.25.12
docker run -d --name gobuildd-volume-example -p 127.0.0.1::8080 -v gobuildd-toolchains:/opt/toolchains:ro -e 'GOBUILDD_EXEC_GOROOTS=/opt/toolchains/*' gobuildd-server:local -executor
```

**Multi-stage image.** Save this as `Dockerfile.executor`. Add another `golang` stage and a separate versioned destination for each additional release.

```dockerfile
FROM golang:1.25.12 AS go125
FROM gobuildd-server:local
COPY --from=go125 /usr/local/go /opt/toolchains/go1.25.12
ENV GOBUILDD_EXEC_GOROOTS=/opt/toolchains/*
```

```sh
docker build -f Dockerfile.executor -t gobuildd-executor:local .
docker run -d --name gobuildd-image-example -p 127.0.0.1::8080 gobuildd-executor:local -executor
```

Use `docker logs gobuildd-volume-example` or `docker logs gobuildd-image-example` to check the registered version. Each example publishes port 8080 on an automatically chosen loopback port. Run `docker port gobuildd-volume-example 8080/tcp` or `docker port gobuildd-image-example 8080/tcp` and set `GOBUILDD_EXEC_URL` to `http://` followed by that address on the Docker host.

## Read a dispatch decision

For a trace of the selected package, run `gobuildd trace exec --go -- go test -trimpath example.com/big` with the client settings above. Look for its compile span. A cache hit, a version probe or a span excluded by `GOBUILDD_TRACE_SKIP=tool.compile` produces no such span.

On a tool span, `gobuildd.dispatch=local` means the wrapper ran the tool locally without selecting it. `remote` means the remote outcome reached Go, including a compiler error. `fallback:<reason>` means the wrapper ran the original invocation locally after a dispatch problem. The span carries only the reason class. Fallback diagnostics stay off compiler stderr because Go can replay it from cache.

| Reason | What happened |
| --- | --- |
| `no_trimpath`, `unknown_flag`, `response_file` | Missing usable `-trimpath` mappings, an unsupported compiler flag or an `@` response file prevented path rewriting. |
| `unsupported_invocation` | The wrapper could not reproduce the invocation, e.g. an unsupported Go release, an unmappable input, or compiler debug settings such as `GOSSAFUNC` or `GODEBUG=asyncpreemptoff=1`. |
| `invalid_config` | Check the package regex, executor URL, node tag or dispatch timeout. |
| `no_toolchain` | The executor log gives the exact compiler version to install. |
| `rejected_resources`, `queue_timeout` | Demand exceeded total capacity, or the deadline expired in the queue. |
| `missing_inputs` | The executor lacked inputs during staging. The client uploads the requested blobs and retries once before falling back. |
| `exec_failed`, `internal_error` | The compiler could not be run, was killed (e.g. OOM), or write confinement failed. `internal_error` covers staging and storage failures, including a full disk. |
| `network_error`, `timeout`, `invalid_response` | An HTTP or transport error, the client deadline, or an unusable response/output prevented completion. |

An ordinary nonzero compiler exit, including an internal compiler error, is `compile_error`. Go receives the compiler's exit code and diagnostics once. Each diagnostic stream up to 1 MiB travels inline. Larger streams travel as digest-verified blobs. Upgrade both ends for complete large diagnostics. A server with this extension permits local fallback when an older client cannot receive a large stream. With `GOCACHEPROG='gobuildd prog'` and a nonempty package setting, the usual stats line includes a suffix like one of these (unless `GOBUILDD_QUIET=1`).

```text
dispatch=1 fallback=0
dispatch=12 fallback=3(no_toolchain:go1.25.12)
dispatch=1 fallback=10(exec_failed,internal_error,invalid_response,missing_inputs,network_error,no_toolchain:go1.25.12*2,queue_timeout,rejected_resources,unknown_flag)
```

`dispatch` counts remote decisions, including `compile_error`. `fallback` counts local retries. Local selections and cache hits add to neither count. The middle line has one reason for all three retries. With several distinct reasons, keys are sorted and `*N` marks keys seen more than once. A missing toolchain's validated Go release follows `no_toolchain:` in stats (a missing or invalid release leaves the bare key). Its span still reads `fallback:no_toolchain`.

## Executor metrics

Enable pull (`GOBUILDD_METRICS_PULL=1` for `/metrics`) or configure `GOBUILDD_PUSHGATEWAY` to collect these series alongside the cache metrics. Every series has `node_tag`. For request activity this is `GOBUILDD_NODE_TAG`, empty when absent and `invalid` for a malformed header.

| Metric | Labels | Meaning |
| --- | --- | --- |
| `gobuildd_exec_actions_total` | `tool`, `go_version`, `goos`, `goarch`, `result`, `node_tag` | Execute responses, including retries. `result` is `ok`, `compile_error`, `missing_inputs`, `no_toolchain`, `rejected_resources`, `queue_timeout`, `exec_failed` or `internal_error`. |
| `gobuildd_exec_duration_seconds` | `tool`, `go_version`, `phase`, `node_tag` | Histogram of elapsed seconds in each phase reached, including failures. `phase` is `queue`, `stage` or `run`. |
| `gobuildd_exec_resource_capacity` | `dimension`, `node_tag` | Shared configured capacity per dimension, always with `node_tag=""`. |
| `gobuildd_exec_resource_in_use` | `dimension`, `node_tag` | Units held by each node's admitted actions per dimension. |
| `gobuildd_exec_queue_length` | `node_tag` | Actions waiting for admission per node. |
| `gobuildd_exec_input_bytes_total` | `source`, `node_tag` | Bytes successfully staged from `gocache` or `cas`, or received by `upload`. An uploaded blob can later contribute to `cas` each time it is staged. |

`go_version` uses only the release or prerelease token (at most 32 bytes). For example `compile version go1.25.12 X:boringcrypto` reports `go1.25.12`. Malformed, custom or overlong tokens report `invalid`. `tool` is `compile` or `invalid`. `goos` and `goarch` describe the target, and both are `invalid` if the action environment fails validation.

Usage and queue gauges show only tags with active or waiting work. When the executor is idle, it exposes zero usage for every dimension and zero queue length under the empty tag. For example, after jobs from `worker-1` finish, a scrape may contain these lines.

```text
gobuildd_exec_actions_total{go_version="go1.25.12",goarch="amd64",goos="linux",node_tag="worker-1",result="ok",tool="compile"} 2
gobuildd_exec_resource_capacity{dimension="cpu",node_tag=""} 2
gobuildd_exec_resource_in_use{dimension="cpu",node_tag=""} 0
gobuildd_exec_queue_length{node_tag=""} 0
```
