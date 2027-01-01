[English](../../en/guides/remote-cache.md) | 简体中文

# 远程缓存

CI 每次分配新 runner 时，本地缓存可能是空的。共享一个缓存服务，让新 runner 直接获取其他节点编译好的包。

![三个构建节点共用一个远程缓存服务](../../assets/remote-cache.svg)

每个节点都有自己的本地缓存。只有本地缺少的对象才需要向服务端查询。

## 工作原理

```mermaid
flowchart LR
    A[本地查询] -->|命中| B[复用产物]
    A -->|未命中| C[远程查询]
    C -->|命中| D[回填本地] --> B
    C -->|未命中| E[编译并写入本地]
    E -. 后台上传 .-> F[远程缓存]
```

Go 通过 `GOCACHEPROG` 查询已完成的构建动作。客户端按动作 ID 查找产物，下载后按输出 ID 校验。服务端暂时不可达时，Go 仍可在本机编译。

## 哪些构建可以复用

工具链、目标平台和构建参数都会影响动作 ID。使用 `-trimpath` 可以减少不同检出路径产生的差异。即使所有包都命中缓存，最终链接仍可能执行。

`GOBUILDD_SHARE` 控制是否与**同一台机器**上的普通 Go 命令共用目录。不同 runner 之间通过服务地址共享产物，两者可以独立选择。

## 开始使用

- [接入远程缓存](connect-cache.md)
- [复用本机 Go 缓存](share-cache.md)
- [部署独立缓存服务](../deployment/server.md) · [缓存行为与统计](../reference/cache.md)
