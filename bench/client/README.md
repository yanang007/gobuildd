# Client benchmarks

On Windows, macOS or Linux, install native Go 1.25.12 on `PATH` and run the
command below from the root of a clean Git checkout. The first run downloads
the pinned benchstat tool. On WSL keep the checkout, Go build cache and
module cache in the Linux filesystem (for example under `~/src` and
`~/.cache`). On Linux the runner checks these mounts and the system temporary
directory with `findmnt`. Temporary builds, binaries and session files use
that directory.

```sh
go run ./bench/client
```

The command measures the current checkout once. Save `dist/client-bench/`
before the next run. It contains the Markdown report, environment and revision
(`environment.txt`), raw Go benchmark records (`micro.txt`), benchstat medians
and confidence intervals (`benchstat.csv`), and the wrapper file sizes and
ordered nanosecond samples for each process scenario (`process.json`).
The **client benchmarks** workflow runs the same command independently on
Windows, macOS and Linux for the PR head or manually selected revision. Each
job publishes its report in the job summary and uploads a
`client-bench-<OS>-<architecture>` artifact. Each runner uses its native
architecture, including arm64 on Apple Silicon.

## What the numbers cover

- **Warning handler.** Disabled measures level filtering. Plain, Structured
  and Grouped format to `io.Discard`. NoSession measures the writer returned by
  `warnlog.New("")`, currently equivalent to Plain after resolving the session.
  FileAppend checks and truncates the file outside the timer every 1,024
  writes to stay below the cap. FileFull starts with the truncation notice
  already written.
- **Setup.** `client.Toolexec(nil, opts)` configures the interceptors and
  installs and restores the logger when enabled. The missing tool stops
  execution before a child starts. InvalidSerial includes the warning and
  first session lookup without a session or file I/O. Both Go benchmark
  layers use ten 100 ms repetitions on one logical processor, one package
  at a time. The only inherited settings are the temporary directory and,
  on Windows, `SystemRoot`.
- **Process.** Direct runs the no-op Go compiler alone. Mini runs it through
  a Go wrapper that forwards standard streams, starts the tool and waits.
  MiniSame runs a copy of Mini with zeros appended to match gobuildd's file
  size. Off runs the same compiler through `gobuildd toolexec` with all
  interceptors disabled. These four scenarios use the same compiler arguments
  and environment. The remaining scenarios enable specific gobuildd features.
  Timing starts before launching the first process and ends when
  all processes have exited and their output has been collected.
  Each scenario gets 30 warm-ups and 300 measured invocations in rotating
  order. Percentiles use nearest rank.
  The harness checks exit status, distinct stdout and stderr markers, and
  session contents after the timer stops. Tracing and All must spool one
  child span. Only InvalidSerial may create a warning log, containing one
  serial configuration warning.

Each p50 and p95 cell shows milliseconds, followed in parentheses by the
signed difference from Direct at the same percentile in the same run.
For example, a p50 of `1.588 (+0.825)` means the median was 0.825 ms above
Direct. The Direct row shows only the measured values. The next table
breaks down Off − Direct at p50.

- **Mini − Direct** estimates the cost of adding a minimal Go wrapper process.
- **MiniSame − Mini** measures sensitivity to extra file bytes. The padding
  leaves the executable code unchanged and is written before timing starts.
- **Off − MiniSame** compares gobuildd with the minimal wrapper at equal
  file size. Differences include executable layout, package initialization
  and wrapper logic.

To estimate the additional cost of enabling a feature, subtract the Off p50
from that scenario's p50. Differences between medians can fluctuate with
system load. Direct, Mini and MiniSame skip gobuildd setup and appear only
in the process measurements.

Setup and process scenarios add 80 neutral `VAR_n=value` entries to a fixed
environment. Serial takes an uncontended group lock. Dispatch enables the
interceptor for other packages so this compile stays local. All enables
serial, dispatch, tracing and resource usage. The runner clears inherited
gobuildd, tracing and Go build settings, disables cgo and builds the client,
Mini and compiler with `-trimpath -buildvcs=false -ldflags="-s -w"`.

## Comparing future runs

Correctness failures, including allocations with all interceptors off, fail
the job. Timing and size are informational. Compare separate runs only on
equivalent hardware, architecture, OS, toolchain, build flags and sampling
settings. The future growth targets are at most 5% for setup time, **both**
1 ms and 5% for process p50, and 150 KiB for the client binary. Use the same
scenarios on each side and retain the original reports and raw data.
