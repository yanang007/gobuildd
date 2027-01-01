[English](../../en/reference/cache.md) | 简体中文

# 缓存行为与统计

查询单次 Go 命令的统计口径、目录选择和过滤规则。

[客户端统计](#客户端统计) · [缓存条目类型](#缓存条目类型) · [父命令过滤](#按父进程命令跳过远端) · [工作原理](../guides/remote-cache.md)

## 前提条件与跨机器命中

- 客户端需要 **Go 1.24 及以上**（`GOCACHEPROG` 从 Go 1.24 起正式可用）。
- **使用相同的 Go 版本。** go 用作缓存 key 的 action ID 包含 Go 版本、GOOS/GOARCH、构建参数和环境变量。只有这些一致时，各 runner 之间以及 runner 与服务端主机之间才能互相命中。
- **使用 `GOFLAGS=-trimpath`。** 不加 `-trimpath` 时，编译缓存的 key 包含包的源码目录，代码检出到不同目录就会 miss。标准库不受影响，依赖模块只有在模块缓存路径相同时才能命中。加上 `-trimpath` 后，key 中不再包含目录路径，同一模块在不同工作目录下的构建可以互相命中。
- **CI 环境使用 `GODEBUG=goindex=0`。**[^goindex] 包索引缓存用于在同一台机器上跳过未变化目录的重复解析，CI 每次重新检出代码，这部分缓存几乎不会命中。关闭后不影响构建结果，编译好的包仍然来自缓存，同时省去每个索引向服务端的一次查询。
- **使用固定的 `-o` 路径。** go 会把 `-o` 输出路径哈希进一个 action ID，所以 `go build -o /tmp/job-1234/app` 和 `go build -o /tmp/job-5678/app` 在这一步会 miss。请使用稳定的路径，例如相对检出目录的 `-o bin/app`。

[^goindex]: `goindex` 是未公开文档的设置：源码以 `godebug.New("#goindex")` 声明（[go1.25.7](https://github.com/golang/go/blob/go1.25.7/src/cmd/go/internal/modindex/read.go#L37)），`#` 前缀表示该设置未公开。Go 维护者在 golang/go#69179 中[表示](https://github.com/golang/go/issues/69179#issuecomment-2361218222)关闭索引不应导致正确性问题。详见 [docs/research/go-cache-entry-kinds.md](https://github.com/yanang007/gobuildd/blob/master/docs/research/go-cache-entry-kinds.md)。

## 客户端统计

每个 go 命令结束时，`gobuildd prog` 会向 stderr 输出一行统计：

```
gobuildd: get=812 hit_local=3 hit_remote=790 miss=19 put=19 upload_ok=12 upload_fail=0 skip=7 rejected=0 drain=41ms upload_kinds(skipped/uploaded)=index:7/0,archive:0/6,empty:0/6
```

| 字段 | 统计范围 |
| --- | --- |
| `get`、`put` | Go 发起的查询和写入次数。 |
| `hit_local`、`hit_remote` | 分别从本地和远端取得的命中数。 |
| `miss` | 未能返回缓存对象的查询次数。 |
| `upload_ok`、`upload_fail` | 成功与失败的上传对象数，按对象计数。 |
| `skip`、`rejected` | 按类型跳过的对象总数及其中被服务端拒绝的数量。 |
| `drain` | 命令结束时等待上传的时长。 |
| `dispatch`、`fallback` | 远程编译成功和回退本地的次数，分发启用时可见。 |

`skip` 统计因类型而只保存在本地、没有上传的对象（见[缓存条目类型](#缓存条目类型)），`rejected` 是其中被服务端拒绝的部分。

`upload_kinds(skipped/uploaded)=` 按类型拆分上传情况，格式为 `<类型>:<skipped>/<uploaded>`，字段名本身写明了顺序。示例中 7 个索引只保存在本地，6 个 archive 和 6 个空对象已上传。

- `skipped`：该类型中没有上传的对象数，原因是 `GOBUILDD_SKIP_KINDS` 包含该类型，或服务端拒绝了它。各类型之和等于 `skip`。
- `uploaded`：该类型中上传成功的对象数。各类型之和等于 `upload_ok`。

上传失败的对象两边都不计入，只计入 `upload_fail`。没有跳过也没有上传的类型不列出；一个都没有时（例如未设置 `GOBUILDD_URL`）该字段为 `-`。

## 私有模式（默认）

默认情况下，`gobuildd prog` 使用私有的本地缓存目录 `<用户缓存目录>/gobuildd`，不存在时自动创建。全新机器上无需任何准备。

## 共享模式

设置 `GOBUILDD_SHARE=1`，把本机自己的 `GOCACHE` 用作本地缓存目录。这样经由 `gobuildd prog` 的构建和本机上普通的 `go` 构建共享同一份缓存，谁都不必重复对方做过的工作。

缓存目录按以下顺序确定：

1. `GOBUILDD_DIR`（如果设置了）。
2. `go env GOCACHE`，它也会遵循 `go env -w` 的设置。
3. 如果 `go` 命令不存在或执行失败，按 go 自己的规则：`$GOCACHE`，否则 `<用户缓存目录>/go-build`。gobuildd 会在日志中说明发生了回退。

该目录必须已经是一个 GOCACHE：目录中没有 go 初始化缓存目录时写入的 `README` 文件时，gobuildd 拒绝启动。初始化一个新目录：

::: code-group

```sh [Linux / macOS]
export GOCACHE=/path/to/cache
go build std
```

```powershell [Windows]
$env:GOCACHE = 'C:\path\to\cache'
go build std
```

:::

将 `GOBUILDD_DIR` 设为刚初始化的目录，并设置 `GOBUILDD_SHARE=1`。

`gobuildd prog` 作为 go 的 `GOCACHEPROG` 运行时，新目录不需要这一步：go 在启动 `GOCACHEPROG` 之前就会创建自己的 `GOCACHE` 并写入 `README`（见 `cmd/go/internal/cache/default.go` 中的 `initDefaultCache`）。gobuildd 自己从不写这个 `README`。

共享模式下 `GOCACHE=off` 会报错。

其他客户端变量（`GOBUILDD_URL`、`GOBUILDD_TOKEN` 等）在两种模式下都适用。

## 服务端变慢或宕机时的行为

- **查询：** 远端 get 失败，或在 `GOBUILDD_TIMEOUT` 内没有开始响应，按 miss 处理，由 go 自己编译。连续 3 次远端失败后，本次 go 命令的剩余时间里客户端不再访问服务端。下一个 go 命令会启动新的客户端，重新尝试。
- **校验：** 下载内容按 sha256 output ID 校验，损坏的对象按 miss 处理。
- **上传：** go 编译出的对象先写入本地目录，go 立即继续。上传在后台批量进行，让一次构建的大量小对象只占用少量请求：批次中的对象达到 `GOBUILDD_UPLOAD_BATCH_ITEMS` 个或 `GOBUILDD_UPLOAD_BATCH_BYTES` 字节，或第一个对象入队已过 `GOBUILDD_UPLOAD_BATCH_DELAY` 时发送；不小于 `GOBUILDD_UPLOAD_SMALL_MAX` 字节的对象单独发送。最多同时 `GOBUILDD_UPLOAD_CONCURRENCY`（4）个批次，每批限时 `GOBUILDD_UPLOAD_TIMEOUT`（30s）。等待上传的数据超过 `GOBUILDD_UPLOAD_BUFFER_BYTES` 时，go 的下一个 put 等待腾出空间。上传失败计入 `upload_fail`，不会导致构建失败。
- **被拒绝的类型：** 服务端不接受某个类型时，对该对象返回 `skipped`。客户端将其计入 `skip` 和 `rejected`，不计入 `upload_fail`，也不会因此熔断，并在本次 go 命令的剩余时间里不再上传该类型。
- **go 命令结束：** 客户端最多等待 `GOBUILDD_DRAIN_TIMEOUT`（60s）让未完成的上传结束（统计行中的 `drain=`），超时后丢弃剩余上传。

## 缓存条目类型

gobuildd 根据上传对象的开头字节识别它是什么：

| 类型      | 含义 |
| --------- | ---- |
| `index`   | go 的包索引或模块索引，即源码目录的解析摘要。它的 key 包含绝对路径和文件修改时间，全新 checkout 后或在其他机器上几乎不会命中。 |
| `archive` | 编译好的包。 |
| `testlog` | 已缓存测试结果的输入日志。 |
| `empty`   | 大小为 0 的对象，主要是没有输出的编译 stdout。 |
| `other`   | 其他所有对象，例如测试输出、cgo 或 cover 生成的文件。 |

`GOBUILDD_SKIP_KINDS` 取逗号分隔的类型列表、`none` 或 `all`，在两端含义相同：客户端只在本地保存这些类型，服务端拒绝它们。默认值 `index` 让包索引不进入服务端：上传它们占用带宽，其他机器却用不上。它们在本地照常命中。服务端设为 `all` 时停止接受缓存上传。缓存读取和执行器输入上传不受影响。类型名无效时，`gobuildd` 启动即报错退出。

只有写入缓存时才会分类。`GOCACHEPROG` 的 get 请求只带 action ID。详见 [docs/adr/0004-entry-kinds-recognized-on-put-index-skipped-by-default.md](https://github.com/yanang007/gobuildd/blob/master/docs/adr/0004-entry-kinds-recognized-on-put-index-skipped-by-default.md) 和 [docs/research/go-cache-entry-kinds.md](https://github.com/yanang007/gobuildd/blob/master/docs/research/go-cache-entry-kinds.md)。

## 按父进程命令跳过远端

`GOBUILDD_SKIP_COMMANDS` 解决 index 问题的另一半：get。普通 `go list` 查询的 index 条目其他机器用不上，但 kind 跳过拦不住这些查询，因为 get 只带 action ID。prog 在 session 启动时读取父进程的命令行并与规则匹配。命中时，该 session 的 get 和 put 都绕过远端后端；本地磁盘照常工作，所以同一台机器上反复执行 `go list` 仍然命中本地。

规则是逗号分隔的 RE2 正则，匹配对象是父进程命令拼成的一行：可执行文件的基本名，后跟其参数，用单个空格连接。Windows 上基本名会转为小写并去掉末尾的 `.exe`，所以为 `go` 写的规则也能匹配 `GO.EXE`。以 `!` 开头的规则是负向规则：命中但不跳过。第一条命中的规则决定结果，全部不命中则照常使用远端。`none` 关闭该功能；正则无效时 `gobuildd` 启动即报错退出，并指出出错的规则。

默认值为 `!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`。它跳过普通 `go list`（其条目不会在其他机器命中），但不跳过 `go list -export` 和 `go list -compiled`：这两种会真正编译包，产出其他机器可用的 archive 条目。`go/packages` 会显式传入 `-export=false` 和 `-compiled=false`，所以 gopls 和 staticcheck 的纯元数据加载仍走跳过路径。

限制：

- Linux、Windows、macOS 以外的平台读不到父进程，因此不会跳过任何命令。这些平台上设置 `GOCACHEPROG=` 即可完全关闭缓存程序。
- 读取父进程失败（进程已退出或权限不足）时静默降级为不跳过。开启 tracing 时，session span 会记录一条 `parentproc failed` 事件。
- 默认规则不匹配 `go -C dir list`，因为 `-C` 位于子命令之前。需要时请自行添加规则。
- 正则中不能写字面逗号（用 `\x2c` 代替），也不支持 `{}` 量词；以 `!` 开头的可执行文件名无法表达。
- 默认的排除规则覆盖 `-export`、`-export=true` 以及 `-compiled` 的同样写法，不覆盖 Go bool flag 的 `=1` 和 `=t` 写法。
- 参数本身含空格时，拼接后的行会产生歧义。

命中时，`gocacheprog` session span 上会设置 `gobuildd.skip_command`，值为命中规则的原文。详见 [docs/adr/0009-skip-remote-by-parent-command.md](https://github.com/yanang007/gobuildd/blob/master/docs/adr/0009-skip-remote-by-parent-command.md)。
