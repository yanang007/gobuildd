[English](../../en/reference/cli.md) | 简体中文

# 命令行

运行 `gobuildd help` 或 `gobuildd-server help` 查看命令。两者均支持 `version`。客户端 [`prog`](../guides/remote-cache.md) 由 Go 调用。[服务端](../deployment/server.md)无子命令时在前台运行，常驻部署见[系统服务](../deployment/system-service.md)。

## Toolexec 包装器

`gobuildd toolexec` 是一个 [`-toolexec`](https://pkg.go.dev/cmd/go#hdr-Build_flags) 包装器，构建追踪基于它实现。它运行 go 启动的每个工具（compile、link 等），参数、环境变量、输入、输出和退出码都保持不变，并原样转发每个工具的 `-V=full` 版本行，因此用与不用它的构建算出相同的 action ID，共用同一份缓存。gobuildd 不会替你设置 `GOFLAGS`，`gobuildd trace exec --go` 除外（见[构建追踪](../guides/build-observability.md)）：

::: code-group

```sh [Linux / macOS]
export GOFLAGS="$(go env GOFLAGS) '-toolexec=gobuildd toolexec'"
```

```powershell [Windows]
$wrapper = Join-Path (Split-Path (Get-Command gobuildd.exe).Source) 'gobuildd-mock\compile.exe'
$env:GOFLAGS = "$(go env GOFLAGS) '-toolexec=`"$wrapper`"'"
```

:::

go 会在空格处把 `GOFLAGS` 拆成多个 flag，除非 flag 被引号括起，所以整个 `-toolexec=...` 在变量值里需要再加一层引号。

`gobuildd toolexec` 收到 `@file` 参数时，会根据调用它的 Go 命令提供的 `GOVERSION` 解码响应文件。手动传入响应文件时，请将 `GOVERSION` 设为写入该文件的 Go 版本。版本缺失或无效时，包装器会在启动工具前以退出码 2 结束。直接传递参数时无需设置版本。

**Windows 包装器。** PowerShell 安装脚本将 `gobuildd.exe` 复制到安装目录下的 `gobuildd-mock\compile.exe`，并让 `-toolexec` 直接指向该副本。无需追加 `toolexec` 子命令，请勿将 `gobuildd-mock` 加入 `PATH`。Linux 和 macOS 直接使用 `gobuildd toolexec`。

### Windows 命令行长度

 设置 `-toolexec` 包装器后，只有当包装器程序名为 `compile`、`link`、`cgo`、`asm` 或 `cover` 时，go 才会用 `@` 响应文件传递过长的工具参数（[golang/go#70046](https://github.com/golang/go/issues/70046)）。因此自行在 `GOFLAGS` 中设置 `gobuildd toolexec` 时，编译命令行超过 Windows 32 KiB 上限的包会以 `The filename or extension is too long` 失败。这需要一个文件很多、路径又很长的包，例如位于超过 100 个字符的模块缓存路径下的大型生成 SDK 包（约 130 个文件）。请让 `GOMODCACHE` 和检出路径保持简短。`gobuildd trace exec --go` 不受此限制：由它自己添加 `-toolexec` 时（在所有操作系统上），它运行 gobuildd 可执行文件的一个名为 `compile`（Windows 上为 `compile.exe`）的别名，位于 `<用户缓存目录>/gobuildd/toolexec/<key>/` 下，`<key>` 随 gobuildd 可执行文件变化，因此 go 会使用响应文件。该别名直接运行 `toolexec`，第一个参数就是工具路径。`GOFLAGS` 中已有的 `-toolexec` 保持不变。无法创建该别名时，它打印一行提示并改为运行 gobuildd 本身。每次工具运行还会多花约 55 ms。见 [docs/research/toolexec-windows.md](https://github.com/yanang007/gobuildd/blob/master/docs/research/toolexec-windows.md)。

未开启追踪、远程分发和串行编译时，包装器展开响应文件后直接运行工具，跳过工具调用解析。

## 追踪命令

使用 `gobuildd trace exec` 追踪一条命令。跨多个步骤记录同一个父 span 时，配合使用 `begin` 和 `end`。

| 子命令 | 输出或副作用 |
| --- | --- |
| [`exec`](#trace-exec) | 执行子命令并返回其退出码。 |
| [`begin`](#trace-begin) | 输出新 span 的 `traceparent`。 |
| [`end`](#trace-end) | 关闭 span 并输出父上下文。 |
| [`set`](#trace-set) | 添加属性，无标准输出。 |
| [`export`](#trace-export) | 导出已记录的 span。 |

### trace exec

```text
gobuildd trace exec [--go] [--preset name[,name]]... [-n name] [-s service] [-k kind] [-a k=v]... -- cmd [args...]
```

- `-n` 默认使用命令名，`-k` 的取值与 `begin` 相同。子进程继承 `TRACEPARENT`。最外层命令结束时导出会话。
- `--preset` 可重复或传入逗号分隔的列表。`--go` 是 `--preset go` 的简写。预设作用于子进程及其启动的 Go 命令。
- 预设只补充未设置的 `GOBUILDD_TRACE`、`GOCACHEPROG`、`GOBUILDD_TRACE_RUSAGE`。未指定 `GOBUILDD_DIR` 时还会设置 `GOBUILDD_SHARE`，没有导出器时使用 `GOBUILDD_TRACE_FILE=gobuildd-trace.jsonl`。
- 预设在 `GOFLAGS` 缺少 `-toolexec` 时添加工具包装器。子工具覆盖 `GOFLAGS` 或 `GOCACHEPROG` 可能丢失相应 span。

退出时记录 `process.exit.code`，非零会标记为错误。中断与终止信号会转发给子进程。

| 退出码 | 含义 |
| --- | --- |
| `127` | 找不到命令 |
| `126` | 命令不可执行 |
| `1` | 其他启动失败 |
| `128+n` | 子进程因信号 n 终止 |
| 其他 | 沿用子进程退出码 |

### trace begin

```text
gobuildd trace begin [-n name] [-s service] [-k kind] [-a k=v]... [--key K] [--start T] [--no-record]
```

在当前 span 下开启一个子 span（没有当前 span 时开启新的根 span），并打印它的 traceparent。`-k` 设置 span kind：`internal`（默认）、`server`、`client`、`producer` 或 `consumer`。`--key K` 仅对本次 begin 替代 `GOBUILDD_TRACE_KEY`（span ID、没有父 span 时的 trace ID 以及会话目录都由 K 派生）。`--start T` 设置开始时间，格式为 RFC 3339 或 Unix 秒。`--no-record` 只打印 traceparent，不写入任何内容。

### trace end

```text
gobuildd trace end [-a k=v]... [--exit-code N] [--status ok|error] [-m message] [--export]
```

关闭当前 span，打印其父 span 的 traceparent，在根 span 处为空。`--exit-code N` 设置属性 `process.exit.code`，N 非 0 时状态为错误，与 `trace exec` 相同；`--status` 直接设置状态（覆盖 `--exit-code`），`-m` 设置状态消息。`--export` 同时导出该会话。

### trace set

```text
gobuildd trace set -a k=v...
```

给当前 span 添加属性，该 span 必须处于打开状态（由 `trace begin` 或 `trace exec` 开启）。每次调用在 span 旁写入自己的文件，因此并发调用是安全的；属性在 span 结束或被导出时合并，后面的调用覆盖前面的，`trace end -a` 覆盖两者。不打印任何内容。

### trace export

```text
gobuildd trace export [--all]
```

导出当前会话；加 `--all` 时导出基目录下的所有会话。仍未关闭的 span 在此时以错误状态关闭。
