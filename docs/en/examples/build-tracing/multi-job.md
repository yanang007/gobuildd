English | [简体中文](../../../zh-CN/examples/build-tracing/multi-job.md)

# Trace a multi-job CI pipeline

Show builds and checks on separate runners under one pipeline trace without sharing a disk.

## What you will see

```mermaid
flowchart TD
    P["pipeline"] --> B["build"]
    P --> L["staticcheck"]
    B --> G[gocacheprog]
    B --> C[compile]
    L --> K[gocacheprog]
    F["Final job"] -. Records and exports .-> P
```

The two jobs have distinct span IDs and share the `pipeline` parent. The final job attempts to export the parent even after a failed build.

## Run the pipeline

This example needs a Go project in CI and a trace backend. For local runs see the [single-job example](single-job.md).

Set `OTEL_EXPORTER_OTLP_ENDPOINT` to an OTLP/HTTP collector reachable from every runner. On GitLab, also replace or remove `GOBUILDD_TRACE_URL_TEMPLATE`.

Save the GitHub Actions workflow in `.github/workflows/trace.yml` and trigger it manually from the default branch. For GitLab CI, merge the configuration into `.gitlab-ci.yml`.

::: code-group

<<< @/../examples/build-tracing/multi-job/github-actions.yml [GitHub Actions]

<<< @/../examples/build-tracing/multi-job/gitlab-ci.yml [GitLab CI]

:::

[GitHub Actions source](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/multi-job/github-actions.yml) · [GitLab CI source](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/multi-job/gitlab-ci.yml)

## Check the result

Find the trace ID in the build and lint export logs. Check that both jobs appear in that trace in your backend. For separate traces, compare `PIPELINE_KEY` and the collector URL. Each job needs a distinct `GOBUILDD_TRACE_KEY`.

## How the jobs connect

- `trace begin --key … --no-record` derives the same parent context from the pipeline key. Each job’s `trace exec` exports its own spans.
- The final job opens and closes `pipeline` in one session directory, so runners need no shared session storage.
- GitLab uses `CI_PIPELINE_CREATED_AT` for the start time. GitHub combines `run_id` and `run_attempt` to separate reruns. Its parent starts in the final job. Child spans retain their original timings.

To include server requests, send both sides to the same collector and set `GOBUILDD_SERVER_TRACE_SKIP=none`. [Server fields](../../reference/tracing.md#server-spans) · [Trace commands](../../reference/cli.md#trace-commands)
