[English](../en/index.md) | 简体中文

# GoBuild.d

在 CI 中共享 Go 编译产物，把大包交给远端编译，或追踪本地构建。客户端 `gobuildd` 接入现有 Go 命令，服务端 `gobuildd-server` 提供缓存和可选的执行器。

## 从这里开始

- **首次使用** → [在本机搭建缓存服务](getting-started.md)
- **已有服务** → [接入项目并验证缓存复用](guides/connect-cache.md)
- **构建很慢** → [在本机采集追踪](guides/capture-trace.md)

## 使用指南

| 模块 | 适用场景 |
| :---: | --- |
| [<img src="../assets/remote-cache.svg" width="104" alt="三个构建节点共享缓存">远程缓存](guides/remote-cache.md) | 临时 runner 反复编译相同的依赖。 |
| [<img src="../assets/remote-compilation.svg" width="104" alt="Gopher 把包交给远端执行器并取回编译产物">远程编译](guides/remote-compilation.md) | 单个包就会耗尽构建节点的内存。 |
| [<img src="../assets/build-observability.svg" width="104" alt="Gopher 用放大镜检查构建追踪中的一个 span">编译可观测性](guides/build-observability.md) | 需要区分缓存未命中、编译耗时与排队等待。 |
| [<img src="../assets/build-workflow.svg" width="104" alt="Gopher 指挥串行和并行的编译任务">编译流程](guides/build-workflow.md) | 多个大包同时编译才会耗尽内存。 |

## 常用场景

[部署独立缓存服务](deployment/server.md) · [关联多个 CI 任务](examples/build-tracing/multi-job.md) · [搭建 Grafana 监控环境](examples/docker-compose.md) · [全部示例](examples/README.md)

## 查询与排障

[命令行](reference/cli.md) · [环境变量](reference/configuration.md) · [缓存统计](reference/cache.md) · [追踪字段](reference/tracing.md) · [指标](reference/metrics.md) · [HTTP API](reference/http-api.md) · [故障排查](troubleshooting.md)
