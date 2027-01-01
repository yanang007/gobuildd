[English](../../en/deployment/server.md) | 简体中文

# 部署独立缓存服务

在 Linux、macOS 或 Windows 上运行独立的 `gobuildd-server`，用持久化目录为构建节点保存编译产物。只提供缓存时，服务端无需安装 Go。

```mermaid
flowchart LR
    A[本机客户端] --> S["127.0.0.1:8080"]
    R[其他 runner] -. HTTPS .-> P[可选反向代理] --> S
    S --> D[(私有缓存目录)]
```

先在本机验证。跨机器部署时，代理与服务端运行在同一台主机，只有代理对外开放。

## 安装

准备可写入的持久目录和空闲的 8080 端口。在服务账号的终端安装服务端。也可以[使用 Docker 部署](docker.md)。

::: code-group

```sh [Linux / macOS]
export SERVER=1
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
unset SERVER
```

```powershell [Windows]
$env:SERVER = '1'
iwr -UseBasicParsing https://github.com/yanang007/gobuildd/releases/latest/download/install.ps1 | iex
$env:SERVER = $null
```

:::

## 私有模式

使用独立于主机 Go 缓存的目录，首次启动时自动创建。

::: code-group

```sh [Linux / macOS]
export GOBUILDD_ADDR=127.0.0.1:8080
export GOBUILDD_DIR="$HOME/.gobuildd/server-cache"
export GOBUILDD_SHARE=0
gobuildd-server
```

```powershell [Windows]
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
$env:GOBUILDD_DIR = Join-Path $HOME '.gobuildd/server-cache'
$env:GOBUILDD_SHARE = '0'
gobuildd-server
```

:::

## 验证服务

在另一个终端检查服务地址。

::: code-group

```sh [Linux / macOS]
curl -fsS http://127.0.0.1:8080/healthz
```

```powershell [Windows]
(iwr -UseBasicParsing http://127.0.0.1:8080/healthz).Content
```

:::

```console
ok
```

继续[验证缓存写入和复用](../guides/connect-cache.md)。若服务无法启动，检查日志中的配置路径和目录权限。

> [!IMPORTANT]
> 接入其他节点之前，用密钥管理为服务端和客户端注入同一个 `GOBUILDD_TOKEN`，重启服务。配置 TLS 反向代理转发到 `127.0.0.1:8080`，仅允许可信节点访问。客户端使用代理的 HTTPS 根地址。

## 共享模式

需要复用主机已有的 GOCACHE 时，停止前台服务，以缓存所有者身份初始化目录并重新启动。

::: code-group

```sh [Linux / macOS]
unset GOCACHEPROG
go build std
export GOBUILDD_SHARE=1
export GOBUILDD_DIR="$(go env GOCACHE)"
export GOBUILDD_ADDR=127.0.0.1:8080
gobuildd-server
```

```powershell [Windows]
$env:GOCACHEPROG = $null
go build std
$env:GOBUILDD_SHARE = '1'
$env:GOBUILDD_DIR = go env GOCACHE
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
gobuildd-server
```

:::

## 配置文件

[配置路径与优先级](../reference/configuration.md#服务端配置文件) · [注册系统服务](system-service.md)

## 清理

[管理缓存与执行器临时存储](storage.md)
