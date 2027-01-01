English | [简体中文](../../zh-CN/guides/analyze-build.md)

# Analyze build time

Use a trace to see which packages compiled again and which steps still ran on a warm cache.

## Trace two builds

Run these commands in a Go module. Use a fresh shell with no exporter configured. Each run writes a separate trace.

::: code-group

```sh [Linux / macOS]
export GOBUILDD_SHARE=0
export GOBUILDD_DIR="$(mktemp -d)"
export GOBUILDD_TRACE_FILE=first.jsonl
gobuildd trace exec --go -n build -- go build ./...
export GOBUILDD_TRACE_FILE=second.jsonl
gobuildd trace exec --go -n build -- go build ./...
unset GOBUILDD_TRACE_FILE
```

```powershell [Windows]
$env:GOBUILDD_SHARE = '0'
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
$env:GOBUILDD_TRACE_FILE = 'first.jsonl'
gobuildd trace exec --go -n build -- go build ./...
$env:GOBUILDD_TRACE_FILE = 'second.jsonl'
gobuildd trace exec --go -n build -- go build ./...
$env:GOBUILDD_TRACE_FILE = $null
```

:::

Check that `first.jsonl` and `second.jsonl` contain data. For a quick comparison, read `hit_local` and `miss` in each build summary.

Open each file in the [trace viewer](capture-trace.md#viewer) and search for `compile` or `link` to compare individual calls.

## Find the slowest compiler and linker calls

With Python 3 installed, run the script in the same directory to list the five longest compiler and linker calls per build in milliseconds.

Save the following script as `slowest.py`.

<<< @/../examples/build-tracing/slowest.py

[View source](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/slowest.py)

::: code-group

```sh [Linux / macOS]
python3 slowest.py first.jsonl second.jsonl
```

```powershell [Windows]
python slowest.py first.jsonl second.jsonl
```

:::

A filename with no calls means that run recorded no compiler or linker spans. Concurrent calls overlap, so their times do not add up to elapsed time.

## What did the cache save?

In the [single-job example](../examples/build-tracing/single-job.md), the GoBuild.d build step ran twice on Windows with Go 1.25.12 using the same local cache.

| Build step | Time | Compiler calls | Local hits |
| --- | ---: | ---: | ---: |
| Empty cache | 15.07 s | 274 | 0 |
| Same cache | 1.19 s | 0 | 778 |

The second build skipped compilation but still spent 0.43 s linking. If your trace looks similar, investigate the link step before tuning the cache.

[Recorded span tree](../../assets/examples/build-tracing/span-tree.txt) · [Client summaries](../../assets/examples/build-tracing/stderr.txt)

## Investigate a slow job

- **Packages keep recompiling.** Compare [cache settings](connect-cache.md) across runners.
- **One package dominates.** Find its `compile` span and check `gobuildd.memory.peak` before considering [remote compilation](offload-package.md).
- **Several runners slow down together.** Check the executor queue and host load in [Grafana](../examples/docker-compose.md).

[Trace a CI pipeline](../examples/build-tracing/multi-job.md) · [Export and span fields](../reference/tracing.md)
