English | [简体中文](../../zh-CN/guides/export-metrics.md)

# Export Prometheus metrics

Expose cache request counts and server latency to Prometheus. Use the [native server](../deployment/server.md) and Prometheus on the same host with port 8080 free.

## Start the metrics endpoint

::: code-group

```sh [Linux / macOS]
export GOBUILDD_ADDR=127.0.0.1:8080
export GOBUILDD_METRICS_PULL=1
gobuildd-server
```

```powershell [Windows]
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
$env:GOBUILDD_METRICS_PULL = '1'
gobuildd-server
```

:::

> [!NOTE]
> `/metrics` requires no token. When scraping across hosts, restrict network access and use a target reachable from the scraper.

## Configure scraping

Add this job under Prometheus `scrape_configs` and reload the configuration.

```yaml
- job_name: gobuildd
  static_configs:
    - targets: ["127.0.0.1:8080"]
```

Query `up{job="gobuildd"}` and expect `1`. In another terminal, [build with the cache](connect-cache.md), then check the request counters.

::: code-group

```sh [Linux / macOS]
curl -fsS http://127.0.0.1:8080/metrics | grep '^gobuildd_requests_total'
```

```powershell [Windows]
(iwr -UseBasicParsing http://127.0.0.1:8080/metrics).Content -split "`n" | Select-String '^gobuildd_requests_total'
```

:::

If counters are missing, check whether all requests hit local disk. Only requests reaching the server appear here.

[Metrics and Pushgateway](../reference/metrics.md) · [Set up Grafana](../examples/docker-compose.md)
