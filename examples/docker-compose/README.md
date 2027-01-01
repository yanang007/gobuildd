# GoBuild.d with Grafana

Run from this directory with Docker Compose v2+, Go and `gobuildd` on PATH. The stack runs GoBuild.d, Alloy, Prometheus and Grafana. Use a trusted host because Alloy mounts the host root read-only. On Docker Desktop, host metrics describe the Linux VM.

```sh
export GO_VERSION="$(go env GOVERSION | sed 's/^go//')"
docker compose up -d --build
curl --retry 5 --retry-connrefused -fsS http://127.0.0.1:8080/healthz
sh demo.sh
```

Wait for `ok` before running the demo. The toolchain image must match the client's exact version. Grafana opens [GoBuild.d Overview](http://127.0.0.1:3000/d/gobuildd-overview) with `admin` / `local-demo`. Allow a minute for samples. The demo token is `local-demo`. For custom settings, copy `.env.example` to `.env` before first startup and export the same `GOBUILDD_TOKEN` for the demo.

Alloy scrapes the cache server and its built-in `prometheus.exporter.unix` component every ten seconds and writes to Prometheus. The component exports host metrics as `job="node"`, `instance="build-host"`. Only Grafana and GoBuild.d publish ports, both on loopback. Change the example credentials and configure TLS before sharing with trusted clients.

Stop with `docker compose down`. Add `-v` only to discard all example volumes.

[Dashboard guide](../../docs/en/examples/docker-compose.md) · [中文说明](../../docs/zh-CN/examples/docker-compose.md)
