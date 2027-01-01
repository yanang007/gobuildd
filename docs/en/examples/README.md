English | [简体中文](../../zh-CN/examples/README.md)

# Examples

Choose a scenario by its outcome. Each example illustrates the result and shows how to reproduce and verify it.

## Deployment and operations

| Goal | Result |
| --- | --- |
| [Deploy a cache server](../deployment/server.md) | Runners can use the same cache. |
| [Deploy an executor](../deployment/executor.md) | An executor compiles selected packages. |
| [Run with Docker](../deployment/docker.md) | A replacement container can reuse the host cache. |
| [Manage a system service](../deployment/system-service.md) | The operating system starts and manages the process. |
| [Manage cache storage](../deployment/storage.md) | Identify what can be reclaimed safely. |

## CI integration

- [Trace a build and static analysis](build-tracing/single-job.md) · Compare compile and link time across two runs.
- [Trace a multi-job pipeline](build-tracing/multi-job.md) · Inspect different runners in one trace.

## Monitoring

[Set up monitoring with Docker Compose](docker-compose.md) · View cache, executor and host metrics together in Grafana.

Trying a single feature? [Verify cache reuse](../guides/connect-cache.md) · [Offload a package](../guides/offload-package.md) · [Limit parallel compilation](../guides/serial-packages.md)
