[English](../../en/guides/connect-cache.md) | 简体中文

# 接入远程缓存

让现有项目或 CI 任务复用远端的编译产物。准备 Go 1.24+、`gobuildd` 和可访问的服务端。首次使用请先[启动本机服务](../getting-started.md)。

## 配置构建环境

在 Go 模块目录打开新终端。通过环境变量追加 `-trimpath`，沿用原有构建命令。

::: code-group

```sh [Linux / macOS]
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_URL=http://127.0.0.1:8080
export GOFLAGS="$(go env GOFLAGS) -trimpath"
```

```powershell [Windows]
$env:GOCACHEPROG = "gobuildd prog"
$env:GOBUILDD_URL = "http://127.0.0.1:8080"
$env:GOFLAGS = "$(go env GOFLAGS) -trimpath"
```

:::

> [!NOTE]
> 在每个 CI 任务中使用相同的 HTTPS 服务地址。通过 CI 密钥管理注入 `GOBUILDD_TOKEN`。部署方式见[服务端示例](../deployment/server.md)。

## 验证两次构建

以下步骤用两个独立的临时目录模拟新 runner。只想接入项目时，直接执行 `go build ./...` 即可。

::: code-group

```sh [Linux / macOS]
export GOBUILDD_SHARE=0
cache_dir="$(mktemp -d)"
```

```powershell [Windows]
$env:GOBUILDD_SHARE = '0'
$cacheDir = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
```

:::

**第一次构建** · 空服务端收到三个对象，上传没有失败。

::: code-group

```sh [Linux / macOS]
export GOBUILDD_DIR="$cache_dir/first"
go build ./...
```

```powershell [Windows]
$env:GOBUILDD_DIR = Join-Path $cacheDir 'first'
go build ./...
```

:::

```console
gobuildd: get=1 hit_local=0 hit_remote=0 miss=1 put=3 upload_ok=3 upload_fail=0 ...
```

**第二次构建** · 换到另一个空目录。

::: code-group

```sh [Linux / macOS]
export GOBUILDD_DIR="$cache_dir/second"
go build ./...
```

```powershell [Windows]
$env:GOBUILDD_DIR = Join-Path $cacheDir 'second'
go build ./...
```

:::

```console
gobuildd: get=3 hit_local=0 hit_remote=2 miss=1 put=1 upload_ok=0 upload_fail=0 ...
```

**`hit_remote=2`** 表示从远端取回两个对象。以上为 Windows、Go 1.25.12、单包小模块的实测节选。对象数量随项目变化，已有数据的服务端在第一轮也可能命中。

如果第二次没有远程命中，先检查第一轮的 `upload_fail`，再[核对构建条件](../troubleshooting.md#没有远程命中)。

::: details 没有现成项目？运行独立的小模块

<<< @/../examples/remote-cache/run.sh

[查看脚本](https://github.com/yanang007/gobuildd/blob/master/examples/remote-cache/run.sh)

:::

[复用本机 Go 缓存](share-cache.md) · [查询统计字段](../reference/cache.md)
