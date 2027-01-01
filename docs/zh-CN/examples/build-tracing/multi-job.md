[English](../../../en/examples/build-tracing/multi-job.md) | 简体中文

# 追踪多任务 CI 流水线

让不同 runner 的构建和检查显示在同一条流水线追踪下，无需共享磁盘。

## 示例效果

```mermaid
flowchart TD
    P["pipeline"] --> B["build"]
    P --> L["staticcheck"]
    B --> G[gocacheprog]
    B --> C[compile]
    L --> K[gocacheprog]
    F["收尾任务"] -. 记录并导出 .-> P
```

图中两个任务有不同的 span ID，父节点都是 `pipeline`。收尾任务即使在构建失败后也会尝试导出父节点。

## 运行流水线

这个示例需要托管 Go 模块的 CI 项目和追踪后端。本机体验见[单任务追踪](single-job.md)。

将 `OTEL_EXPORTER_OTLP_ENDPOINT` 换成所有 runner 可访问的 OTLP/HTTP 收集器地址。GitLab 用户还需替换或删除 `GOBUILDD_TRACE_URL_TEMPLATE`。

将 GitHub Actions 配置保存到 `.github/workflows/trace.yml`，从默认分支手动触发。GitLab CI 用户将配置合并到 `.gitlab-ci.yml`。

::: code-group

<<< @/../examples/build-tracing/multi-job/github-actions.yml [GitHub Actions]

<<< @/../examples/build-tracing/multi-job/gitlab-ci.yml [GitLab CI]

:::

[GitHub Actions 源码](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/multi-job/github-actions.yml) · [GitLab CI 源码](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/multi-job/gitlab-ci.yml)

## 确认结果

在构建和检查任务的导出日志中找到 trace ID，打开后端检查两个任务是否属于同一条追踪。若分成两条，核对 `PIPELINE_KEY` 和收集器地址。不同任务的 `GOBUILDD_TRACE_KEY` 应各不相同。

## 跨任务关联

- `trace begin --key … --no-record` 从流水线标识计算同一个父上下文。每个任务的 `trace exec` 独立导出自己的 span。
- 收尾任务在同一个会话目录内开启并结束 `pipeline`，因此不需要跨机器同步会话目录。
- GitLab 用 `CI_PIPELINE_CREATED_AT` 设置开始时间。GitHub 用 `run_id` 和 `run_attempt` 区分重跑，父 span 从收尾任务开始计时，子任务仍显示真实时间。

需要关联服务端请求时，让两端导出到同一个收集器，设置 `GOBUILDD_SERVER_TRACE_SKIP=none`。[服务端字段](../../reference/tracing.md#服务端-span) · [追踪命令](../../reference/cli.md#追踪命令)
