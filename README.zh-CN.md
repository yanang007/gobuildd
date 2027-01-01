[![GoBuild.d — Go Build Distributed](docs/assets/header.svg)](https://gobuildd.clind.tech/)

[文档](https://gobuildd.clind.tech/zh-CN/) · [快速开始](https://gobuildd.clind.tech/zh-CN/getting-started.html) · [使用指南](https://gobuildd.clind.tech/zh-CN/#使用指南) · [示例](https://gobuildd.clind.tech/zh-CN/examples/README.html) · [技术参考](https://gobuildd.clind.tech/zh-CN/reference/configuration.html) · [故障排查](https://gobuildd.clind.tech/zh-CN/troubleshooting.html) · [更新日志](CHANGELOG.md)

[English](README.md) | 简体中文

[![Release](https://img.shields.io/github/v/release/yanang007/gobuildd)](https://github.com/yanang007/gobuildd/releases) [![CI](https://github.com/yanang007/gobuildd/actions/workflows/ci.yml/badge.svg)](https://github.com/yanang007/gobuildd/actions/workflows/ci.yml) [![Go 1.24+](https://img.shields.io/badge/Go-1.24%2B-00ADD8.svg)](https://go.dev/dl/)

**GoBuild.d** 加速 CI 中的 Go 构建。你可以通过自建缓存跨机器复用编译产物，也可以将瓶颈包发送给高性能构建机。

## 功能

| 模块 | 功能 |
| :---: | --- |
| [<img src="docs/assets/remote-cache.svg" width="104" alt="三个构建节点共享缓存"><br>远程缓存](https://gobuildd.clind.tech/zh-CN/guides/remote-cache.html) | 多个 runner 复用编译产物，本地命中无需访问网络。 |
| [<img src="docs/assets/remote-compilation.svg" width="104" alt="Gopher 把包交给远端执行器并取回编译产物"><br>远程编译](https://gobuildd.clind.tech/zh-CN/guides/remote-compilation.html) | 将瓶颈包发送给高性能构建机，其余包留在本地编译。 |
| [<img src="docs/assets/build-observability.svg" width="104" alt="Gopher 用放大镜检查构建追踪中的一个 span"><br>编译可观测性](https://gobuildd.clind.tech/zh-CN/guides/build-observability.html) | 借助追踪和 Prometheus 指标定位慢包和缓存未命中。 |
| [<img src="docs/assets/build-workflow.svg" width="104" alt="Gopher 指挥串行和并行的编译任务"><br>编译流程](https://gobuildd.clind.tech/zh-CN/guides/build-workflow.html) | 控制本地编译并发，让同组的大包依次编译，降低内存峰值。 |

## 快速开始

在本机搭建一个远程缓存服务，让现有 Go 项目把编译产物存到服务端。已有服务？[直接接入项目](https://gobuildd.clind.tech/zh-CN/guides/connect-cache.html)。

准备 Docker、Go 1.24 或更高版本，以及一个可以正常构建的 Go 模块。在模块目录打开新终端，确保 8080 端口空闲。Windows 请使用 PowerShell。

### 1. 启动缓存服务

```sh
docker run -d --name gobuildd-demo -p 127.0.0.1:8080:8080 -e GOBUILDD_SHARE=0 -e GOBUILDD_DIR=/tmp/gobuildd ghcr.io/yanang007/gobuildd-server:0.15.3
```

**Linux / macOS**

```sh
curl --retry 5 --retry-connrefused -fsS http://127.0.0.1:8080/healthz
```

**Windows PowerShell**

```powershell
(iwr -UseBasicParsing http://127.0.0.1:8080/healthz).Content
```

看到 `ok` 后继续。如果容器还在启动，稍后重新运行健康检查。服务只对本机开放，缓存保存在临时容器中。

> [!NOTE]
> 多台机器共用时，先设置持久化目录、认证和 TLS。见[部署独立缓存服务](https://gobuildd.clind.tech/zh-CN/deployment/server.html)。

### 2. 安装客户端

**Linux / macOS**

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
gobuildd version
```

**Windows PowerShell**

```powershell
iwr -UseBasicParsing https://github.com/yanang007/gobuildd/releases/latest/download/install.ps1 | iex
gobuildd version
```

确认终端显示版本号。找不到命令时重新打开终端，或查看[安装选项](https://gobuildd.clind.tech/zh-CN/reference/configuration.html#安装选项)。

### 3. 接入项目

使用新的本地缓存目录，确保已有编译产物不会掩盖这次上传。

**Linux / macOS**

```sh
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_URL=http://127.0.0.1:8080
export GOFLAGS="$(go env GOFLAGS) -trimpath"
export GOBUILDD_DIR="$(mktemp -d)"
go build ./...
```

**Windows PowerShell**

```powershell
$env:GOCACHEPROG = "gobuildd prog"
$env:GOBUILDD_URL = "http://127.0.0.1:8080"
$env:GOFLAGS = "$(go env GOFLAGS) -trimpath"
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
go build ./...
```

### 确认上传

查看构建结束时的 `gobuildd:` 摘要。以下是 Windows 上用 Go 1.25.12 首次构建单包模块、上传到空缓存服务时的输出节选。

```console
gobuildd: get=1 hit_local=0 hit_remote=0 miss=1 put=3 upload_ok=3 upload_fail=0 ...
```

`upload_ok=3` 表示成功上传了 3 个缓存对象，`upload_fail=0` 表示没有上传失败。对象数量因项目而异。即使服务离线，本地构建也可能成功。

保留容器可继续[验证跨节点复用](https://gobuildd.clind.tech/zh-CN/guides/connect-cache.html)。如果上传失败，先[排查连接](https://gobuildd.clind.tech/zh-CN/troubleshooting.html#没有远程命中)。

## 参与贡献

使用 Go 1.25 及以上版本运行 `go build ./cmd/...` 编译源码。

[文档编写规范](docs/README.zh-CN.md) · [打包与发布（英文）](.github/RELEASING.md) · [提交问题](https://github.com/yanang007/gobuildd/issues)
