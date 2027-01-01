[English](../../en/examples/README.md) | 简体中文

# 示例

按想要得到的结果选择完整案例。每篇包含效果图、操作步骤和验收方法。

## 部署与运维

| 目标 | 完成后 |
| --- | --- |
| [部署独立缓存服务](../deployment/server.md) | 多个构建节点可以接入同一缓存。 |
| [部署远程编译服务](../deployment/executor.md) | 选中的包在执行器上完成编译。 |
| [使用 Docker 部署](../deployment/docker.md) | 容器重建后仍可复用宿主机缓存。 |
| [管理系统服务](../deployment/system-service.md) | 由操作系统启动和管理服务进程。 |
| [管理缓存空间](../deployment/storage.md) | 区分可清理的目录与共享数据。 |

## CI 集成

- [追踪构建与静态检查](build-tracing/single-job.md) · 对比两轮构建的编译与链接耗时。
- [追踪多任务流水线](build-tracing/multi-job.md) · 在同一条追踪里查看多个 runner。

## 监控与分析

[使用 Docker Compose 搭建监控环境](docker-compose.md) · 在 Grafana 中同时查看缓存、执行器和节点指标。

只想试一项功能？[验证缓存复用](../guides/connect-cache.md) · [远程编译一个包](../guides/offload-package.md) · [限制并行编译](../guides/serial-packages.md)
