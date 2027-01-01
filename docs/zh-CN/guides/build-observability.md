[English](../../en/guides/build-observability.md) | 简体中文

# 编译可观测性

追踪能定位一次构建中耗时的包，指标能看出多个 runner 是否同时受到服务端负载的影响。

```mermaid
flowchart LR
    B[go build] --> C[缓存查询与写入]
    B --> T[compile / link]
    C --> S[构建追踪]
    T --> S
    S --> F[JSONL / OTLP]
    R[gobuildd-server] --> P[Prometheus] --> G[Grafana]
```

左侧的一次构建会产生多个 span，右下方的看板则汇总一段时间内的服务请求。

## 如何关联一次编译

`gobuildd trace exec --go` 为命令建立父 span。Go 通过 `GOCACHEPROG` 记录缓存操作，通过 `-toolexec` 记录编译器和链接器调用。对同一个 `gobuildd.action_id`，可以沿着未命中、编译、写入查看耗时。命中缓存时通常看不到该包的编译调用。

并行 span 的耗时相加可能超过父 span 的耗时。判断构建延迟时，先看父 span 的实际时长，再找结束最晚的工作。

## 开始使用

- [采集构建追踪](capture-trace.md) · [分析构建耗时](analyze-build.md)
- [导出 Prometheus 指标](export-metrics.md)
- [追踪多任务流水线](../examples/build-tracing/multi-job.md) · [搭建 Grafana 监控环境](../examples/docker-compose.md)
