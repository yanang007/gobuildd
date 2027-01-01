[English](../../en/deployment/storage.md) | 简体中文

# 管理缓存空间

回收磁盘空间前，先区分构建缓存和执行器临时存储。

```mermaid
flowchart TD
    A[GOBUILDD_DIR] -->|SHARE=0| P[私有缓存 · 手动清理]
    A -->|SHARE=1| G[主机 GOCACHE · Go 清理]
    B[GOBUILDD_EXEC_DIR] --> C[临时存储 · 按容量淘汰]
```

只有执行器的容量上限由 `GOBUILDD_EXEC_CAS_BYTES` 控制。

## 确认路径与使用者

对照服务端启动日志、[目录设置](../reference/configuration.md)和同一账号的 `go env GOCACHE`，确认哪些进程共用目录。

> [!WARNING]
> 清理私有目录前停止使用它的构建和服务。`go clean -cache` 会清空整个 Go 缓存。

## 按缓存模式回收空间

- **共享服务端** · 使用同一账号定期运行未启用 `GOCACHEPROG` 的 `go build`。Go 每天最多清理一次超过 5 天未使用的条目。服务端命中每小时最多更新一次修改时间，保留 CI 仍在使用的条目。
- **服务端（私有模式）：** go 的清理不作用于私有缓存目录。请定期删除该目录以回收空间。
- **客户端（私有模式）：** go 不会清理通过 `GOCACHEPROG` 访问的缓存，所以私有缓存目录会无限增长。临时 runner 可以忽略这一点。常驻 runner 请定期删除该目录（例如每周通过 cron，在没有构建运行时执行），之后的构建会从服务端重新填充。
- **客户端（共享模式）：** 缓存目录就是本机自己的 GOCACHE，因此只要 go 在本机不设置 `GOCACHEPROG` 运行，就适用 go 自带的清理。

## 执行器临时存储

只有执行器的私有临时存储会按容量自动淘汰内容。每个执行器应使用独立的 `GOBUILDD_EXEC_DIR`。临时存储在 `cas/` 下采用 GOCACHE 的目录结构，重启时根据文件修改时间恢复访问顺序。

## 确认恢复

检查可用空间，重启服务，确认 `/healthz` 返回 `ok`。重新构建，确认缓存可以重新写入，`upload_fail=0`。
