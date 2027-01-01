[English](../../en/examples/docker-compose.md) | 简体中文

# 使用 Docker Compose 搭建 Grafana 监控环境

在一个看板中观察缓存命中率、远程编译队列和主机负载。

## 示例效果

```mermaid
flowchart LR
    A[gobuildd-server] -->|请求与编译指标| B[Alloy]
    C[主机负载] --> B
    B --> P[Prometheus]
    P --> G[Grafana]
    G --> D["缓存 · 执行器 · 节点"]
```

Alloy 将服务端和主机指标写入 Prometheus，Grafana 在同一时间轴上展示三组数据。

## 准备环境

用 Docker Compose v2 及以上版本、`sh`、Go 和 `gobuildd` 在本机运行[四服务示例](https://github.com/yanang007/gobuildd/tree/master/examples/docker-compose)。

> [!WARNING]
> Alloy 使用内置的 `prometheus.exporter.unix` 组件采集节点指标。它会将宿主机根目录只读挂载到 `/host`，请在可信机器上运行。在 Docker Desktop 中，节点指标来自 Linux 虚拟机。

## 启动并验证

从仓库根目录开始。`GO_VERSION` 使用 `go env GOVERSION` 去掉 `go` 前缀后的版本号，官方 Go 镜像需要有对应标签。默认版本为 `1.25.12`。

Windows 下请将 Git for Windows 的 `bin` 目录加入 PowerShell 会话的 `PATH`，以便运行 `sh` 脚本。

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

::: details 查看 Compose 配置与演示脚本

<<< @/../examples/docker-compose/compose.yaml

<<< @/../examples/docker-compose/demo.sh

[查看源码](https://github.com/yanang007/gobuildd/tree/master/examples/docker-compose)

:::

看到 `ok` 后，在同一终端执行 `sh demo.sh`。如果服务还在启动，稍后重新运行健康检查。脚本分四轮运行，每轮改变包内容并远程编译（`dispatch=1 fallback=0`），另一个 runner 从缓存复用该包（`hit_remote` > 0）。各轮间隔 12 秒，便于 Alloy 多次抓取。

## 查看看板

使用 `admin` / `local-demo` 登录 [GoBuild.d Overview](http://127.0.0.1:3000/d/gobuildd-overview)。Grafana 启动时自动配置 Prometheus 数据源和看板。速率图可能需要等待一分钟。

- **缓存**展示远程对象命中率、写入、流量及批次延迟。本地命中不会到达服务端。
- **远程执行**展示执行结果、各阶段耗时、输入流量、队列及容量。Go 版本筛选应用于执行动作和阶段耗时。队列与容量覆盖全部客户端。
- **节点信息**展示 CPU、内存、负载、运行时间、文件系统、磁盘与网络 I/O。在 Node 中选择 `build-host`，Node tag 仅筛选客户端流量。

在 Grafana Explore 查询 `up`，`gobuildd` 和 `node` 均应为 1。通过 `docker compose logs alloy prometheus` 查看采集错误。Prometheus 只接收指标，追踪见[编译可观测性](../guides/build-observability.md)。

如果 Docker Desktop 的 Linux 虚拟机缺少 `/run/udev/data`，Alloy 可能记录 `disabling udev device properties`。这只影响可选的设备元数据，磁盘读写计数仍从 `/proc/diskstats` 采集。

## 配置与清理

示例仅将 8080 和 3000 端口映射到本机。首次启动前可将 `.env.example` 复制到 `.env`，更换 token 和密码，运行脚本前需另行导出相同的 `GOBUILDD_TOKEN`。Grafana 仅在首次启动时初始化管理员密码。执行器仅适用于可信网络，共享前请配置 TLS。

`docker compose down` 停止服务并保留命名卷。

> [!WARNING]
> `docker compose down -v` 还会删除本示例的缓存、指标、Alloy 队列与 Grafana 数据。
