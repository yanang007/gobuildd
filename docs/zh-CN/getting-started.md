[English](../en/getting-started.md) | 简体中文

# 快速开始

在本机搭建一个远程缓存服务，让现有 Go 项目把编译产物存到服务端。已有服务？[直接接入项目](guides/connect-cache.md)。

准备 Docker、Go 1.24 或更高版本，以及一个可以正常构建的 Go 模块。在模块目录打开新终端，确保 8080 端口空闲。Windows 请使用 PowerShell。

## 1. 启动缓存服务

```sh
docker run -d --name gobuildd-demo -p 127.0.0.1:8080:8080 -e GOBUILDD_SHARE=0 -e GOBUILDD_DIR=/tmp/gobuildd ghcr.io/yanang007/gobuildd-server:0.15.3
```

::: code-group

```sh [Linux / macOS]
curl --retry 5 --retry-connrefused -fsS http://127.0.0.1:8080/healthz
```

```powershell [Windows]
(iwr -UseBasicParsing http://127.0.0.1:8080/healthz).Content
```

:::

看到 `ok` 后继续。如果容器还在启动，稍后重新运行健康检查。服务只对本机开放，缓存保存在临时容器中。

> [!NOTE]
> 多台机器共用时，先设置持久化目录、认证和 TLS。见[部署独立缓存服务](deployment/server.md)。

## 2. 安装客户端

::: code-group

```sh [Linux / macOS]
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
gobuildd version
```

```powershell [Windows]
iwr -UseBasicParsing https://github.com/yanang007/gobuildd/releases/latest/download/install.ps1 | iex
gobuildd version
```

:::

确认终端显示版本号。找不到命令时重新打开终端，或查看[安装选项](reference/configuration.md#安装选项)。

## 3. 接入项目

使用新的本地缓存目录，确保已有编译产物不会掩盖这次上传。

::: code-group

```sh [Linux / macOS]
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_URL=http://127.0.0.1:8080
export GOFLAGS="$(go env GOFLAGS) -trimpath"
export GOBUILDD_DIR="$(mktemp -d)"
go build ./...
```

```powershell [Windows]
$env:GOCACHEPROG = "gobuildd prog"
$env:GOBUILDD_URL = "http://127.0.0.1:8080"
$env:GOFLAGS = "$(go env GOFLAGS) -trimpath"
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
go build ./...
```

:::

## 确认上传

查看构建结束时的 `gobuildd:` 摘要。以下是 Windows 上用 Go 1.25.12 首次构建单包模块、上传到空缓存服务时的输出节选。

```console
gobuildd: get=1 hit_local=0 hit_remote=0 miss=1 put=3 upload_ok=3 upload_fail=0 ...
```

`upload_ok=3` 表示成功上传了 3 个缓存对象，`upload_fail=0` 表示没有上传失败。对象数量因项目而异。即使服务离线，本地构建也可能成功。

保留容器可继续[验证跨节点复用](guides/connect-cache.md)。如果上传失败，先[排查连接](troubleshooting.md#没有远程命中)。
