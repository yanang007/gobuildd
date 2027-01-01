[English](../../en/guides/offload-package.md) | 简体中文

# 将指定包交给远程编译

让执行器只编译指定的包，保留项目原来的 `go build` 命令。准备 Go 1.24+ 和 `gobuildd`。

## 准备执行器

本机体验时，在另一个终端用[服务端程序](../deployment/server.md)启动执行器。客户端和服务端需要相同的 Go 版本，包括补丁号。

::: code-group

```sh [Linux / macOS]
export GOBUILDD_ADDR=127.0.0.1:8080
export GOBUILDD_DIR="$HOME/.gobuildd/server-cache"
export GOBUILDD_EXEC=1
export GOBUILDD_EXEC_GOROOTS="$(go env GOROOT)"
gobuildd-server
```

```powershell [Windows]
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
$env:GOBUILDD_DIR = Join-Path $HOME '.gobuildd/server-cache'
$env:GOBUILDD_EXEC = '1'
$env:GOBUILDD_EXEC_GOROOTS = go env GOROOT
gobuildd-server
```

:::

> [!NOTE]
> 已有[独立执行器](../deployment/executor.md)时，跳过启动步骤，将下方地址换成实际 HTTPS 地址，通过密钥管理注入 `GOBUILDD_TOKEN`。

## 选择包

在模块目录打开新终端，运行 `go list ./...`。把下方的 `example.org/offload` 换成选中的导入路径，正则中的点写成 `[.]`。

Windows 命令使用 [PowerShell 安装脚本提供的编译器包装器](../reference/cli.md)。

::: code-group

```sh [Linux / macOS]
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_EXEC_URL=http://127.0.0.1:8080
export GOBUILDD_DISPATCH_PACKAGES='^example[.]org/offload$'
export GOFLAGS="$(go env GOFLAGS) -trimpath '-toolexec=gobuildd toolexec'"
export GOBUILDD_DIR="$(mktemp -d)"
go build ./...
```

```powershell [Windows]
$env:GOCACHEPROG = "gobuildd prog"
$env:GOBUILDD_EXEC_URL = 'http://127.0.0.1:8080'
$env:GOBUILDD_DISPATCH_PACKAGES = '^example[.]org/offload$'
$wrapper = Join-Path (Split-Path (Get-Command gobuildd.exe).Source) 'gobuildd-mock\compile.exe'
$env:GOFLAGS = "$(go env GOFLAGS) -trimpath '-toolexec=`"$wrapper`"'"
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
go build ./...
```

:::

## 确认分发

单次成功分发的统计示意为 `dispatch=1 fallback=0`。`dispatch=0` 时检查包名和缓存命中；`fallback` 大于零时查看[回退原因](../troubleshooting.md#包仍在本地编译)。后续构建直接运行 `go build ./...`。

::: details 在新终端用独立模块验证

<<< @/../examples/remote-compilation/run.sh

[查看脚本](https://github.com/yanang007/gobuildd/blob/master/examples/remote-compilation/run.sh)

:::

[包匹配规则与超时](../reference/configuration.md#编译分发)
