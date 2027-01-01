[English](../../en/deployment/executor.md) | 简体中文

# 部署远程编译服务

让一台安装了 Go 工具链的主机为构建节点编译选中的包。先在本机运行两个进程，检查工具链和可用容量。

```mermaid
flowchart LR
    R[Runner] -->|/exec/execute| E[gobuildd-server]
    E --> T["GOROOT/pkg/tool"]
    E --> S[(GOBUILDD_EXEC_DIR)]
    T -->|编译产物| R
```

执行器使用服务端工具链，在独立工作目录中编译。最终链接留在 runner。

## 启动执行器

先[安装服务端](server.md)，准备与客户端补丁版本一致的 Go、可写的临时目录和空闲的 8080 端口。

> [!WARNING]
> 只允许可信构建节点提交编译任务。跨机器使用前配置认证、TLS 和访问限制，确保每个执行器有独立的临时目录。

::: code-group

```sh [Linux / macOS]
export GOBUILDD_ADDR=127.0.0.1:8080
export GOBUILDD_DIR="$HOME/.gobuildd/server-cache"
export GOBUILDD_EXEC=1
export GOBUILDD_EXEC_GOROOTS="$(go env GOROOT)"
export GOBUILDD_EXEC_DIR="$HOME/.gobuildd/executor"
gobuildd-server
```

```powershell [Windows]
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
$env:GOBUILDD_DIR = Join-Path $HOME '.gobuildd/server-cache'
$env:GOBUILDD_EXEC = '1'
$env:GOBUILDD_EXEC_GOROOTS = go env GOROOT
$env:GOBUILDD_EXEC_DIR = Join-Path $HOME '.gobuildd/executor'
gobuildd-server
```

:::

## 确认工具链与容量

在启动日志中查找 `executor toolchain` 并核对版本。在另一个终端查询状态。下方节选来自本机测试，容量取决于主机。

::: code-group

```sh [Linux / macOS]
curl -fsS http://127.0.0.1:8080/exec/status
```

```powershell [Windows]
(iwr -UseBasicParsing http://127.0.0.1:8080/exec/status).Content
```

:::

```console
{"capacity":{"cpu":24},"inUse":{"cpu":0},"queue":0,"actions":0}
```

[在客户端分发一个包](../guides/offload-package.md)，确认 `dispatch=1 fallback=0`。若出现 `no_toolchain`，核对工具链路径和补丁号后重启。

[容量与调度配置](../reference/configuration.md#远程执行器) · [在容器中提供工具链](docker.md)
