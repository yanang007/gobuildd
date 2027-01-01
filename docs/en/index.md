English | [简体中文](../zh-CN/index.md)

# GoBuild.d

Share Go build outputs across CI jobs, offload heavy packages or trace a local build. The `gobuildd` client works with existing Go commands. The `gobuildd-server` process provides a cache and an optional executor.

## Start here

- **New to GoBuild.d** → [Start a cache service locally](getting-started.md)
- **Already running a server** → [Connect a project and verify reuse](guides/connect-cache.md)
- **Investigating a slow build** → [Capture a local trace](guides/capture-trace.md)

## Guides

| Module | When to use it |
| :---: | --- |
| [<img src="../assets/remote-cache.svg" width="104" alt="Three build nodes sharing a cache">Remote cache](guides/remote-cache.md) | Fresh runners keep compiling the same dependencies. |
| [<img src="../assets/remote-compilation.svg" width="104" alt="A Gopher sends a package to a remote executor and gets the result back">Remote compilation](guides/remote-compilation.md) | One package exceeds the runner’s memory budget. |
| [<img src="../assets/build-observability.svg" width="104" alt="A Gopher magnifies one span in a build trace">Build observability](guides/build-observability.md) | Separate cache misses, compiler time and queueing. |
| [<img src="../assets/build-workflow.svg" width="104" alt="A Gopher conducts sequential and parallel compilation tasks">Build workflow](guides/build-workflow.md) | Memory runs out only when heavy packages overlap. |

## Common scenarios

[Deploy a cache server](deployment/server.md) · [Connect CI jobs](examples/build-tracing/multi-job.md) · [Set up Grafana](examples/docker-compose.md) · [All examples](examples/README.md)

## Look up a setting or diagnose a failure

[CLI](reference/cli.md) · [Environment variables](reference/configuration.md) · [Cache statistics](reference/cache.md) · [Trace fields](reference/tracing.md) · [Metrics](reference/metrics.md) · [HTTP API](reference/http-api.md) · [Troubleshooting](troubleshooting.md)
