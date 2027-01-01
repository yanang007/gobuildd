[English](../../en/reference/metrics.md) | 简体中文

# Prometheus 指标

服务端为缓存和执行器采集指标。[导出指标](../guides/export-metrics.md) · [查看 Grafana 看板](../examples/docker-compose.md)

| 指标 | 类型 | 单位 | 标签与含义 |
| --- | --- | --- | --- |
| `gobuildd_requests_total` | Counter | 对象 | 批次中每个对象计一次。`op`（`get`、`put`）；`result`：get 为 `hit`、`miss`，put 为各对象的结果 `stored`、`skipped`、`corrupt`、`rejected`、`error`；`kind` 为 put 对象的类型，get 及类型尚未确定时为空 |
| `gobuildd_bytes_total` | Counter | 字节 | 对象内容字节数；`direction`（get 命中为 `sent`，put 存储成功为 `received`） |
| `gobuildd_request_duration_seconds` | Histogram | 秒 | 每个 HTTP 请求计一次；`op` |
| `gobuildd_batch_size` | Histogram | 对象 | 每个 HTTP 请求包含的对象数；`op`。在处理第一个对象之前就被拒绝的请求计为 0。 |
| `gobuildd_exec_actions_total` | Counter | 动作 | 每个执行的动作计一次。`tool`（`compile`）；`go_version`，如 `go1.25.12`，客户端的值格式错误时为 `invalid`；目标平台 `goos` 和 `goarch`；`result`：`ok` 或失败状态，如 `compile_error`、`no_toolchain`、`rejected_resources`、`queue_timeout`、`exec_failed` |
| `gobuildd_exec_duration_seconds` | Histogram | 秒 | 动作各阶段的耗时；`tool`、`go_version`、`phase`：`queue`（等待资源）、`stage`（复制输入）、`run`（compile） |
| `gobuildd_exec_input_bytes_total` | Counter | 字节 | 每次读取的输入字节数只在实际来源 `source` 下统计一次，取值为 `gocache`（服务端缓存）或 `cas`（临时存储）。`upload` 单独统计客户端上传的字节数。检查输入是否存在和下载输出均不计入。 |
| `gobuildd_exec_resource_in_use`、`gobuildd_exec_resource_capacity` | Gauge | 资源单位 | 已占用和总计的抽象资源单位，每个 `dimension` 一个序列；没有 `node_tag` |
| `gobuildd_exec_queue_length` | Gauge | 动作 | 等待资源的动作数；没有 `node_tag` |

除远程执行器的 gauge 外，所有指标都带有 `node_tag` 标签：取客户端的 `GOBUILDD_NODE_TAG`，客户端未设置时为空，请求头格式错误时为 `invalid`。每个不同的 tag 都会产生一组独立的时间序列，因此 tag 应取值有限，例如 runner 组或仓库名，不要用每个 job 的 ID。

pull 和 push 都未开启时，不收集任何指标。

## Pushgateway

推送使用替换语义，grouping key 为 `job="gobuildd"`、`instance="<hostname>"`。抓取 Pushgateway 时请设置 `honor_labels: true`，以保留这些标签：

```yaml
scrape_configs:
  - job_name: pushgateway
    honor_labels: true
    static_configs:
      - targets: ["pushgateway.intranet:9091"]
```

pull 和 push 可以同时开启，它们来自同一个 registry，上报相同的计数。此时 Prometheus 会把每条序列存两份：一份来自 `/metrics`（`job` 是你的抓取任务名，`instance` 是 `host:port`），一份来自 Pushgateway（`job="gobuildd"`、`instance="<hostname>"`）。跨两者求和会得到双倍数值。可以在看板和告警中只选一个来源并按 `job` 标签过滤，也可以在抓取时丢弃其中一份，即在不用的那个 job 上用 `metric_relabel_configs` 丢弃 `gobuildd_.*`。
