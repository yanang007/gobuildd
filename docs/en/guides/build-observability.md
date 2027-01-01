English | [简体中文](../../zh-CN/guides/build-observability.md)

# Build observability

A trace locates expensive packages in one build. Metrics reveal whether server load affects many runners at once.

```mermaid
flowchart LR
    B[go build] --> C[Cache reads and writes]
    B --> T[compile / link]
    C --> S[Build trace]
    T --> S
    S --> F[JSONL / OTLP]
    R[gobuildd-server] --> P[Prometheus] --> G[Grafana]
```

A single build produces many spans. The dashboard aggregates service requests over time.

## How a compile fits into a trace

`gobuildd trace exec --go` creates a parent span. Go records cache operations through `GOCACHEPROG` and compiler and linker calls through `-toolexec`. Follow one `gobuildd.action_id` from miss to compile to write. A cache hit usually removes the compile for that package.

Parallel spans can add up to more than their parent’s elapsed time. Start with the parent duration and inspect the work that finishes last.

## Get started

- [Capture a build trace](capture-trace.md) · [Analyze build time](analyze-build.md)
- [Export Prometheus metrics](export-metrics.md)
- [Trace a pipeline](../examples/build-tracing/multi-job.md) · [Set up Grafana](../examples/docker-compose.md)
