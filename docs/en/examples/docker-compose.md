English | [简体中文](../../zh-CN/examples/docker-compose.md)

# Set up Grafana monitoring with Docker Compose

See cache hit rates, the remote compile queue and host load in one dashboard.

## What you will see

```mermaid
flowchart LR
    A[gobuildd-server] -->|Requests and compiles| B[Alloy]
    C[Host load] --> B
    B --> P[Prometheus]
    P --> G[Grafana]
    G --> D["Cache · Executor · Node"]
```

Alloy sends service and host metrics to Prometheus. Grafana places the three groups on a common timeline.

## Prepare the environment

Run the [four-service example](https://github.com/yanang007/gobuildd/tree/master/examples/docker-compose) locally with Docker Compose v2+, `sh`, Go and `gobuildd`.

> [!WARNING]
> Alloy collects host metrics with its built-in `prometheus.exporter.unix` component. Use a trusted host because Alloy mounts the host root read-only at `/host`. Docker Desktop reports its Linux VM.

## Start and verify

From the repository root, set `GO_VERSION` to match `go env GOVERSION` without the `go` prefix. The official Go image must have this tag. The default is `1.25.12`.

On Windows, add the Git for Windows `bin` directory to your PowerShell session’s `PATH` so it can run `sh` scripts.

::: code-group

```sh [Linux / macOS]
cd examples/docker-compose
export GO_VERSION="$(go env GOVERSION | sed 's/^go//')"
docker compose up -d --build
curl --retry 5 --retry-connrefused -fsS http://127.0.0.1:8080/healthz
```

```powershell [Windows]
Set-Location examples/docker-compose
$env:GO_VERSION = (go env GOVERSION) -replace '^go', ''
docker compose up -d --build
(iwr -UseBasicParsing http://127.0.0.1:8080/healthz).Content
```

:::

::: details Inspect the Compose file and demo script

<<< @/../examples/docker-compose/compose.yaml

<<< @/../examples/docker-compose/demo.sh

[View source](https://github.com/yanang007/gobuildd/tree/master/examples/docker-compose)

:::

Wait for `ok`, retrying the health check if necessary. Run `sh demo.sh` in the same terminal. Each of four rounds compiles a changed package remotely (`dispatch=1 fallback=0`), then a second runner fetches the cached package (`hit_remote` > 0). Rounds are spaced 12 seconds apart to span multiple Alloy scrapes.

## Read the dashboard

Open [GoBuild.d Overview](http://127.0.0.1:3000/d/gobuildd-overview) with `admin` / `local-demo`. Grafana provisions the Prometheus data source and dashboard on startup. Allow a minute for rates.

- **Remote cache** shows object hit ratio, writes, traffic and batch latency. Local hits never reach the server.
- **Remote execution** shows results, phase durations, input traffic, queue and capacity. Go version filters apply to actions and phases. Queue and capacity cover all clients.
- **Node information** shows CPU, memory, load, uptime, filesystems, disk and network I/O. Select `build-host` in the Node filter. Node tag filters client traffic only.

In Grafana Explore, query `up`. Both `gobuildd` and `node` should be 1. Check `docker compose logs alloy prometheus` for ingestion issues. Only metrics are sent to Prometheus. For spans see [build observability](../guides/build-observability.md).

On Docker Desktop, Alloy may log `disabling udev device properties` if the Linux VM lacks `/run/udev/data`. Disk I/O counters still come from `/proc/diskstats`. Only the optional device metadata is missing.

## Configuration and cleanup

The example binds ports 8080 and 3000 to loopback. For custom credentials copy `.env.example` to `.env` before first startup, edit both passwords and export the matching `GOBUILDD_TOKEN` for the script. Grafana initializes its admin password only on first startup. Keep the executor on a trusted network. Protect access with TLS before sharing.

`docker compose down` stops the stack and preserves named volumes.

> [!WARNING]
> `docker compose down -v` also deletes the example cache, metrics, Alloy queue and Grafana data.
