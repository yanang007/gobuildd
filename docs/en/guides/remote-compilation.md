English | [简体中文](../../zh-CN/guides/remote-compilation.md)

# Remote compilation

When one package can exhaust a runner’s memory, send that compile to a larger executor. Other packages and the final link stay on the runner.

```mermaid
sequenceDiagram
    participant R as Runner
    participant E as Remote executor
    R->>E: Check missing inputs
    E-->>R: List required files
    R->>E: Supply inputs and request compilation
    E->>E: Compile the selected package
    E-->>R: Download compiler output
    R->>R: Continue the build and link
```

Only missing inputs cross the network. The executor can also reuse dependencies already in its server cache.

## Which packages run remotely

A cache hit skips compilation. When Go runs the compiler, `gobuildd toolexec` matches the import path against your rules. The executor uses the matching toolchain. Missing toolchains and network failures can trigger local retries. Source compilation errors go back to Go.

If memory only runs out when compiles overlap, [limit local parallelism](serial-packages.md) to avoid transfer overhead.

[Offload a package](offload-package.md) · [Deploy an executor](../deployment/executor.md) · [Executor API](../reference/http-api.md)
