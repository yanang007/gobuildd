English | [简体中文](../../zh-CN/guides/build-workflow.md)

# Build workflow

When two heavy packages fit in memory individually but exceed it together, let them take turns. Other packages can still run in parallel.

```mermaid
flowchart LR
    A[Default parallelism] --> B[Compile A]
    A --> C[Compile B]
    D[Same group] --> E[Compile A] --> F[Compile B]
    D --> G[Other packages]
```

The diagram shows A going first. Either package can acquire the lock first.

## Lock scope

Each positive rule defines one group. Within a single Go command, local compiles in that group share a lock, including local retries after failed dispatch. Cache hits skip the compiler.

Waiting consumes a Go parallelism slot. By default, after 10 minutes without progress a waiter can proceed unlocked. Groups cannot enforce a memory limit. For a package that exceeds memory by itself, consider [remote compilation](remote-compilation.md).

[Limit parallel compilation](serial-packages.md) · [Group rules and timeouts](../reference/configuration.md#local-concurrency)
