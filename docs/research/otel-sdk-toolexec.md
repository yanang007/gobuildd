# OpenTelemetry SDK cost on traced toolexec runs

Spike for #139 (spec #136), measured 2026-12-03 on Windows 11 (10.0.26300, windows/amd64, Intel Core Ultra 9 275HX, 24 logical CPUs) with go1.25.12, at 609c590 plus the benchmark in `bench/otelsdk`. The machine runs third-party file-system filter drivers (Huorong `sysdiag`, Reason `rsRTP`) with Defender real-time protection off; #33 found that they add about 3.4 ms of start-up per MB of executable on this machine. It decides which `TracerProvider` the client's tracing interceptor uses (#140).

_Note, 2026-12-03 (#140): `internal/tooltrace` and the bench's `sdkHook` have since been replaced by the `executor/tracing` interceptor, which takes an injected `TracerProvider`; the bench now injects the SDK provider into that interceptor. The measurements below were taken on the code as of 609c590._

## Question

Interceptors depend only on the OTel API (`go.opentelemetry.io/otel/trace`), so the result does not change any interceptor code. It decides only which `TracerProvider` the client installs:

- the OTel SDK (`go.opentelemetry.io/otel/sdk/trace`) with a synchronous span processor and an exporter that writes the existing spool, or
- an in-house provider that embeds `go.opentelemetry.io/otel/trace/embedded` and records into the existing `internal/tracing` spans and spool.

Pass line, from #139: the SDK's p50 increase over the current implementation is at most 1 ms and at most 10%. If it exceeds either limit, the client uses the in-house provider.

## Method

Each measured run is one `gobuildd toolexec <tool> -o _pkg_.a -p example.com/bench -buildid ... -goversion go1.25.12 -pack -complete bench.go` process. The wall time is `time.Now` around `exec.Cmd.Run`. The tool is `bench/otelsdk/cmd/nooptool`, an empty `main` built as `compile`, so toolexec parses a compile invocation and the tool exits at once. A run's time is therefore the wrapper's own time plus one extra process start.

| Variant | Binary | `GOBUILDD_TRACE` | What it does |
|---|---|---|---|
| off | `cmd/gobuildd` of this checkout | unset | the current client, tracing off |
| custom | `cmd/gobuildd` of this checkout | `1` | the current tool span hook (`internal/tooltrace`) records the span with `internal/tracing` and writes it to the spool |
| sdk | `bench/otelsdk/cmd/gobuildd-otelsdk` | `1` | the same `toolexec.Run`, with the tool span hook replaced by one that creates an `sdktrace.TracerProvider` per process with a `SimpleSpanProcessor` and an exporter that converts each `ReadOnlySpan` to a `tracing.Span` and writes it with `tracing.Config.Record`. `After` ends the span and shuts the provider down, which exports it. |
| sdk-off | `bench/otelsdk/cmd/gobuildd-otelsdk` | unset | runs `client.RunToolexec` itself, so it differs from off only in the binary |

The SDK hook sets the same span name, kind, attributes, parent, resource, status, start time and end time as the in-house hook, and it reads the same configuration (`tracing.ConfigFromEnviron`, skip rules, rusage). It uses `AlwaysSample`, because the in-house hook records every span under a valid parent, sampled or not. Its own `toolexec.Run` call does not wire `Dispatch` and checks `GOBUILDD_TRACE` with `os.Getenv` rather than the client's unexported `tracingOn`, because `internal/client` does not export either; neither matters here, since the harness never sets the dispatch environment.

Both traced variants get the same `TRACEPARENT`, `TOOLEXEC_IMPORTPATH` and `GOBUILDD_TRACE_SESSION_DIR`. Any `GOBUILDD_*`, `OTEL_*`, `TOOLEXEC_*`, `TRACEPARENT` and `TRACESTATE` set by the caller are removed first. After every run the harness checks that:

- the wrapper exited 0 and wrote nothing to stdout or stderr,
- a traced run left exactly one span file in the session and an untraced run left none.

It also decodes the first span of each traced variant and checks:

- its name, trace ID, parent span ID, tool, package and exit code attributes,
- that its start and end fall within the wall-clock bounds of that wrapper run,
- that its service, span kind and full attribute set match the other traced variant's.

The session is emptied after every run.

Each variant gets 50 warm-up runs, then 1,000 measured runs. The variants are interleaved, rotating the order on every round, so drift spreads evenly. Percentiles are nearest-rank. All binaries are built with `-trimpath`, and their sizes are reported for a default build and for `-ldflags="-s -w"`. The benchmark was run twice, independently.

To reproduce:

```
cd bench/otelsdk
go run . -n 1000 -warmup 50
```

### Why a nested module

`bench/otelsdk` has its own `go.mod`, so the SDK and its dependencies stay out of the main module's `go.mod` and `go.sum`. The main module's `go build ./...` and `go vet ./...` skip the directory. A `replace github.com/yanang007/gobuildd => ../..` builds this checkout, so the SDK variant shares every package with `cmd/gobuildd` except the tool span hook. Its import path is under the main module's path, so it may import `internal/...`.

One confound: `go mod tidy` raises `golang.org/x/sys` from v0.35.0 (main module) to v0.47.0 in the bench module, because the SDK requires it. The SDK binaries therefore link a newer `x/sys`, which accounts for part of the size delta and possibly some start-up time. A client that adopted the SDK would carry the same upgrade.

## Results

Run 1:

| Variant | p50 | p90 | p99 | min | mean |
|---|---|---|---|---|---|
| off | 61.33 ms | 80.13 ms | 108.47 ms | 43.97 ms | 66.41 ms |
| custom | 63.60 ms | 81.19 ms | 98.73 ms | 46.76 ms | 65.91 ms |
| sdk | 67.31 ms | 86.68 ms | 112.20 ms | 50.49 ms | 71.21 ms |
| sdk-off | 63.99 ms | 82.89 ms | 112.31 ms | 48.71 ms | 67.43 ms |

Run 2:

| Variant | p50 | p90 | p99 | min | mean |
|---|---|---|---|---|---|
| off | 61.40 ms | 80.14 ms | 123.65 ms | 45.66 ms | 65.07 ms |
| custom | 63.60 ms | 83.93 ms | 140.65 ms | 48.25 ms | 68.07 ms |
| sdk | 67.10 ms | 88.57 ms | 139.86 ms | 49.54 ms | 71.30 ms |
| sdk-off | 64.74 ms | 84.85 ms | 143.17 ms | 46.86 ms | 69.03 ms |

Differences of p50:

| Difference | Run 1 | Run 2 |
|---|---|---|
| sdk - custom (pass line) | +3.71 ms (+5.8%) | +3.50 ms (+5.5%) |
| custom - off (in-house tracing) | +2.27 ms | +2.20 ms |
| sdk-off - off (SDK binary, tracing off) | +2.66 ms | +3.34 ms |
| sdk - sdk-off (SDK tracing) | +3.32 ms | +2.36 ms |

Binary size (bytes, identical in both runs):

| Binary | Default build | `-ldflags="-s -w"` |
|---|---|---|
| gobuildd | 10,889,216 | 7,596,544 |
| gobuildd-otelsdk | 11,845,120 | 8,282,624 |
| delta | +955,904 (+8.8%, +0.91 MiB) | +686,080 (+9.0%, +0.65 MiB) |

Reading the numbers:

- The SDK adds 3.5-3.7 ms (+5.5-5.8%) at p50. The two runs agree within about 0.2 ms. That is within the 10% limit but more than three times the 1 ms limit. p90 moves the same way (+4.6-5.5 ms). p99 is dominated by scheduling noise (up to 143 ms in run 2), so it is not used for the verdict.
- Most of the excess is not span work. With tracing off, the SDK binary is 2.7-3.3 ms slower than `cmd/gobuildd` while running the same code. With tracing on, the SDK span path costs 2.4-3.3 ms over its own baseline, against 2.2-2.3 ms for the in-house path. That 0.2-1.1 ms difference varies between runs by about as much as its size, so it is close to what this method can resolve. The larger, steady cost comes from the bigger file: the SDK binary is about 0.96 MB larger, and at the 3.4 ms per MB that #33 measured for this machine's per-exec file scanning, that predicts about 3.3 ms on every toolexec run, traced or not. That matches the measured 2.7-3.3 ms, so the cost is mostly the local security software scanning each executed file, not Windows image loading or package `init`. #33 found no such size dependence on GitHub's windows-latest or on Linux, where this part of the excess is expected to disappear.
- The size delta is +8.8% (+9.0% stripped). Part of it is the `x/sys` upgrade described above.

## Verdict

The SDK fails the pass line: its p50 increase is 3.5-3.7 ms, above the 1 ms limit, although +5.5-5.8% is within the 10% limit.

Recommendation for #140: the client uses an in-house `TracerProvider` that implements the OTel API by embedding `go.opentelemetry.io/otel/trace/embedded` and records into the existing `internal/tracing` spans and spool. The SDK is not linked into `gobuildd`. Most of the measured excess depends on this machine's per-exec scanning, so on CI runners the gap is likely smaller; the remaining span-path difference (0.2-1.1 ms) is still near the 1 ms limit, and the in-house provider avoids the SDK's +8.8% binary size and its dependencies either way. Interceptors use only the OTel API, so the choice is confined to where the client constructs its provider. It can be revisited if an SDK-only feature later becomes worth about 3.5 ms per tool run.

## Baseline for #33

These numbers also serve as a baseline for #33 on this machine, at 609c590:

- One `gobuildd toolexec` run of a no-op tool takes 61.3-61.4 ms at p50 with tracing off and 63.6 ms with tracing on. The no-op tool's own process start is included.
- The `gobuildd` binary is 10.4 MiB (7.2 MiB stripped).
- In-house tracing of one tool span costs about 2.2-2.3 ms at p50.
- A binary about 0.96 MB larger (the SDK) costs about 2.7-3.3 ms of start-up per run with tracing off, consistent with #33's 3.4 ms per MB of per-exec file scanning on this machine.

These are Windows numbers only. #33 also asks for Linux. They are not directly comparable to `docs/research/toolexec-windows.md`, which measured `compile -V=full` through the older `gocached` binary.
