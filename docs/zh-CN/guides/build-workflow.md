[English](../../en/guides/build-workflow.md) | 简体中文

# 编译流程

单个包能在本机编译，但两个大包同时编译会耗尽内存时，可以让它们轮流运行。其他包仍可并行。

```mermaid
flowchart LR
    A[默认并行] --> B[Compile A]
    A --> C[Compile B]
    D[同一组] --> E[Compile A] --> F[Compile B]
    D --> G[其他包]
```

图中 A 先运行仅作示意。实际顺序由谁先拿到锁决定。

## 锁的范围

每条正向匹配规则定义一个组。在一次 Go 命令内，同组本地编译共用锁，包括远程分发失败后的本地重试。命中缓存时无需启动编译器。

等待也会占用 Go 的并行槽位。默认连续 10 分钟没有进展时，等待者可以直接编译，因此分组无法保证内存上限。单个包就超出内存时可用[远程编译](remote-compilation.md)。

[限制大包并行编译](serial-packages.md) · [分组规则与超时](../reference/configuration.md#本地并发控制)
