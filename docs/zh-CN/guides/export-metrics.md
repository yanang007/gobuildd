[English](../../en/guides/export-metrics.md) | 简体中文

# 导出 Prometheus 指标

在本机向 Prometheus 提供缓存请求数和服务端耗时。准备[原生服务端](../deployment/server.md)和同机运行的 Prometheus，确保 8080 端口空闲。

## 启动指标端点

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
> `/metrics` 无需令牌。跨机器采集时，限制网络访问范围并将下方目标改为采集器可达的地址。

## 配置采集

将以下任务加入 Prometheus 的 `scrape_configs`，然后重载配置。

```yaml
- job_name: gobuildd
  static_configs:
    - targets: ["127.0.0.1:8080"]
```

先查询 `up{job="gobuildd"}`，预期为 `1`。从另一个终端[运行一次接入缓存的构建](connect-cache.md)，再检查请求计数。

::: code-group

```sh [Linux / macOS]
curl -fsS http://127.0.0.1:8080/metrics | grep '^gobuildd_requests_total'
```

```powershell [Windows]
(iwr -UseBasicParsing http://127.0.0.1:8080/metrics).Content -split "`n" | Select-String '^gobuildd_requests_total'
```

:::

没有数据时检查构建是否全部命中本地缓存。仅服务端实际收到的请求会出现在这里。

[指标与 Pushgateway](../reference/metrics.md) · [搭建 Grafana 监控环境](../examples/docker-compose.md)
