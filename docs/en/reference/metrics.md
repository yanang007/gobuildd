English | [简体中文](../../zh-CN/reference/metrics.md)

# Prometheus metrics

The server reports cache and executor metrics. [Export metrics](../guides/export-metrics.md) · [View the Grafana dashboard](../examples/docker-compose.md)

| Metric | Type | Unit | Labels and meaning |
| --- | --- | --- | --- |
| `gobuildd_requests_total` | Counter | objects | One per object of a batch. `op` (`get`, `put`); `result`: `hit`, `miss` on get, and the per-object put results `stored`, `skipped`, `corrupt`, `rejected`, `error`; `kind` of a put object, empty for gets and when not yet known |
| `gobuildd_bytes_total` | Counter | bytes | Object content bytes; `direction` (`sent` on get hits, `received` on stored puts) |
| `gobuildd_request_duration_seconds` | Histogram | seconds | One per HTTP request; `op` |
| `gobuildd_batch_size` | Histogram | objects | Objects per HTTP request; `op`. A request refused before its first object counts as 0. |
| `gobuildd_exec_actions_total` | Counter | actions | One per executed action. `tool` (`compile`); `go_version`, such as `go1.25.12`, `invalid` when the client's is malformed; target `goos` and `goarch`; `result`: `ok` or a failure status such as `compile_error`, `no_toolchain`, `rejected_resources`, `queue_timeout`, `exec_failed` |
| `gobuildd_exec_duration_seconds` | Histogram | seconds | Time per action phase; `tool`, `go_version`, `phase`: `queue` (waiting for resources), `stage` (copying inputs), `run` (compile) |
| `gobuildd_exec_input_bytes_total` | Counter | bytes | Input bytes count once per read at the actual `source`, either `gocache` (server cache) or `cas` (scratch). `upload` counts bytes received from clients separately. Probes and output downloads are excluded. |
| `gobuildd_exec_resource_in_use`, `gobuildd_exec_resource_capacity` | Gauge | resource units | Abstract resource units in use and total capacity, one series per `dimension`; no `node_tag` |
| `gobuildd_exec_queue_length` | Gauge | actions | Actions waiting for resources; no `node_tag` |

Every metric except the remote executor gauges also has a `node_tag` label: the client's `GOBUILDD_NODE_TAG`, empty when the client sets none, and `invalid` when the header is malformed. Each distinct tag adds its own series, so pick tags with a bounded set of values, such as runner groups or repositories, not per-job IDs.

When neither pull nor push is enabled, no metrics are collected.

## Pushgateway

Pushes use replace semantics with the grouping key `job="gobuildd"`, `instance="<hostname>"`. Scrape the Pushgateway with `honor_labels: true` so these labels are kept:

```yaml
scrape_configs:
  - job_name: pushgateway
    honor_labels: true
    static_configs:
      - targets: ["pushgateway.intranet:9091"]
```

Pull and push can be enabled together and report the same counters from one registry. Prometheus then stores every series twice: once from `/metrics` (with your scrape job's `job` and `host:port` as `instance`) and once from the Pushgateway (`job="gobuildd"`, `instance="<hostname>"`). Summing across both doubles the numbers. Either pick one source for dashboards and alerts and filter on its `job` label, or drop one copy at scrape time with a `metric_relabel_configs` rule that drops `gobuildd_.*` on the job you do not use.
