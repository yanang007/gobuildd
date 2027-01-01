[English](../../en/guides/share-cache.md) | 简体中文

# 复用本机 Go 缓存

常驻 runner 上，普通 Go 构建和使用 `gobuildd` 的构建可以共用一个磁盘目录。整个过程无需服务端。

## 用同一目录构建

在已安装 Go 1.24+ 和 `gobuildd` 的机器上，从 Go 模块目录打开新终端。先让 Go 填充自身的缓存，再启用共享。

::: code-group

```sh [Linux / macOS]
unset GOBUILDD_DIR
unset GOBUILDD_URL
unset GOCACHEPROG
go env GOCACHE
go build ./...

export GOBUILDD_SHARE=1
export GOCACHEPROG="gobuildd prog"
go build ./...
```

```powershell [Windows]
$env:GOBUILDD_DIR = $null
$env:GOBUILDD_URL = $null
$env:GOCACHEPROG = $null
go env GOCACHE
go build ./...

$env:GOBUILDD_SHARE = '1'
$env:GOCACHEPROG = "gobuildd prog"
go build ./...
```

:::

## 确认本地命中

同一环境再次构建时，查看 `hit_local` 是否大于零。若没有命中，检查两次构建的 `go env GOCACHE` 和编译选项是否相同。`GOBUILDD_DIR` 会覆盖自动选择的路径。

关闭终端即可恢复原有设置。共享目录的回收规则见[管理缓存空间](../deployment/storage.md)。
