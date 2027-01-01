English | [简体中文](../../../zh-CN/examples/build-tracing/single-job.md)

# Trace a build and static analysis together

Record `go build` and `staticcheck` in one trace to see how much time each stage takes.

## What you will see

```mermaid
flowchart TB
    A["Cold cache · ci 20.50 s"] --> B["build 15.07 s"]
    A --> C["staticcheck 5.12 s"]
    B --> D["compile × 274"]
    B --> E["link 0.42 s"]
    F["Warm cache · ci 2.65 s"] --> G["build 1.19 s"]
    F --> H["staticcheck 1.14 s"]
    G --> I["hit_local × 778"]
    G --> J["link 0.43 s"]
```

Each run produces one trace. The second **build** made no compiler calls, yet linking took 0.43 s. These [recorded runs](../../../assets/examples/build-tracing/span-tree.txt) built GoBuild.d on Windows with Go 1.25.12 and Staticcheck 0.8.2, reusing a local cache.

## Run locally

Open a fresh shell at the root of a Go module that builds and passes static analysis. Install Go 1.24+, `gobuildd` and `staticcheck`. Create the `ci` directory and save the script as `ci/build-and-lint.sh`.

<<< @/../examples/build-tracing/single-job/ci/build-and-lint.sh{12,15,20,24}

[Script source](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/single-job/ci/build-and-lint.sh)

Use one fresh cache directory and separate job keys and output files.

On Windows, add the Git for Windows `bin` directory to your PowerShell session’s `PATH` so it can run `sh` scripts.

::: code-group

```sh [Linux / macOS]
export GOBUILDD_DIR="$(mktemp -d)"
export GOBUILDD_SHARE=0
export GOBUILDD_TRACE_KEY=run-1
export GOBUILDD_TRACE_FILE=first.jsonl
sh ci/build-and-lint.sh
export GOBUILDD_TRACE_KEY=run-2
export GOBUILDD_TRACE_FILE=second.jsonl
sh ci/build-and-lint.sh
```

```powershell [Windows]
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
$env:GOBUILDD_SHARE = '0'
$env:GOBUILDD_TRACE_KEY = 'run-1'
$env:GOBUILDD_TRACE_FILE = 'first.jsonl'
sh ci/build-and-lint.sh
$env:GOBUILDD_TRACE_KEY = 'run-2'
$env:GOBUILDD_TRACE_FILE = 'second.jsonl'
sh ci/build-and-lint.sh
```

:::

## Check the result

Open each file in the [trace viewer](../../guides/capture-trace.md#viewer) and inspect the build and static analysis under `ci`. The terminal prints a trace ID per export. Here are excerpts from the [recorded output](../../../assets/examples/build-tracing/stderr.txt).

```console
gobuildd: get=779 hit_local=778 hit_remote=0 miss=1 ...
gobuildd: get=390 hit_local=390 hit_remote=0 miss=0 ...
gobuildd trace: exported 2486 spans of trace 99838402f58771432449e8cb76999d27
```

The first summary is from the build and the second from static analysis. A failing check sets `ci` to error. A failed build skips the check.

In the [attribute sample](../../../assets/examples/build-tracing/span-attributes.txt), match `gobuildd.action_id` across the lookup, compiler call and write for one package. `gobuildd.backend` distinguishes local and remote hits. [Look up trace fields](../../reference/tracing.md)

## Run in CI

Set `OTEL_EXPORTER_OTLP_ENDPOINT` to an OTLP/HTTP collector reachable from every runner. On GitLab, also replace or remove `GOBUILDD_TRACE_URL_TEMPLATE`.

Save the GitHub Actions workflow in `.github/workflows/trace.yml` and trigger it manually from the default branch. For GitLab CI, merge the configuration into `.gitlab-ci.yml`.

::: code-group

<<< @/../examples/build-tracing/single-job/github-actions.yml [GitHub Actions]

<<< @/../examples/build-tracing/single-job/gitlab-ci.yml [GitLab CI]

:::

[GitHub Actions source](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/single-job/github-actions.yml) · [GitLab CI source](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/single-job/gitlab-ci.yml)

[Split the build and check into separate jobs](multi-job.md)
