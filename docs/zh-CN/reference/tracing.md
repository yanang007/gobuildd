[English](../../en/reference/tracing.md) | 简体中文

# 追踪导出与字段

按 span 来源查找属性与过滤条件。[采集追踪](../guides/capture-trace.md) · [命令行](cli.md#追踪命令) · [环境变量](configuration.md#追踪)

## 追踪上下文

| 字段 | 作用域 |
| --- | --- |
| `TRACEPARENT`, `TRACESTATE` | 每个进程的父上下文，子进程继承。 |
| `GOBUILDD_TRACE_KEY` | 任务的会话、外层 span 标识和无父上下文时的 trace ID。 |
| `trace begin --key` | 仅覆盖这一次 begin 的会话标识。 |

同一 span 的 `begin` 和 `end` 必须使用同一会话目录。若在不同任务执行，需共享目录并在结束时使用原来的 key。[多任务示例](../examples/build-tracing/multi-job.md)在收尾任务中完成这两步。

## 导出与恢复

| 行为 | 规则 |
| --- | --- |
| Span 类型 | `begin` 和 `exec` 默认 `internal`，可用 `-k`。工具与缓存 span 固定为 `internal`。 |
| 批次 | 每批默认 512 个 span，最多同时发送 4 批。 |
| 重试 | 会话文件全部发送成功后才删除。重试部分已发送的大文件时可能重复导出，按 span ID 去重。 |
| 结果 | 每条追踪在 stderr 输出一行，包含 span 数量、trace ID 或 `GOBUILDD_TRACE_URL_TEMPLATE` 生成的地址。 |
| 配置错误 | 参数或配置无效时追踪命令退出码为 `2`。 |
| 运行时错误 | 收集器不可达、会话目录不可写等会产生警告。`begin` 和 `end` 原样输出父上下文。 |

崩溃后，未导出的文件仍留在会话目录中。用相同会话设置运行 `gobuildd trace export` 可重试。使用同一个 key 重新 `begin` 时，仍打开的同名 span 会被重启并产生警告。

### 属性类型

| OTLP 类型 | 属性示例 |
| --- | --- |
| `intValue` | `process.exit.code`, `gobuildd.exit_code`, `gobuildd.size`, `gobuildd.serial.wait_ms`, `gobuildd.batch_size`, `gobuildd.memory.peak` |
| `doubleValue` | `gobuildd.cpu.user`, `gobuildd.cpu.system` |
| `boolValue` | `gobuildd.local_only` |
| `stringValue` | `gobuildd.action_id`, `gobuildd.package`，以及通过 `-a` 或 `GOBUILDD_TRACE_ATTRS` 添加的值 |

OTLP JSON 以十进制字符串表示 64 位整数。CPU 时间单位为秒，内存和对象大小单位为字节。

## toolexec span

启用 `GOBUILDD_TRACE` 且存在父上下文时，除 `-V=full` 探测外，每次工具调用都产生一个 `<tool> <package>` span。缺少包名时只用工具名。命中缓存的包没有编译 span。

| 属性 | 类型 | 产生条件 |
| --- | --- | --- |
| `gobuildd.tool`, `gobuildd.package` | string | 工具名及 Go 提供的导入路径。 |
| `gobuildd.action_id` | string | 编译与链接的 `-buildid`。 |
| `gobuildd.output` | string | 工具输出路径。 |
| `gobuildd.exit_code` | int | 工具自行退出时记录。启动失败或信号终止时省略，span 标为错误。 |
| `gobuildd.serial.wait_ms` | int | 等待编译锁的毫秒数。 |

[串行编译](../guides/serial-packages.md#viewer)的 span 包含等锁时间。编译器进程成功启动后会记录 `compile started` 事件，进程启动失败时没有该事件。

`GOBUILDD_TRACE_SKIP` 接受逗号分隔的跳过键列表，列出的不记录：`tool.compile`、`tool.asm`、`tool.link`、`tool.cgo`、`tool.vet`，其他工具为 `tool.other`，例如 `GOBUILDD_TRACE_SKIP=tool.vet,tool.other`。

运行时的追踪失败绝不会让工具失败，也绝不会写入工具的 stderr：go 会缓存 compile 和 link 的输出，并在每次命中缓存时重放。无效的追踪设置则不同：开启 `GOBUILDD_TRACE` 或 dispatch 时，`gobuildd toolexec` 不运行工具，在 stderr 上打印指明该变量的错误并以 2 退出，因此构建在第一个工具处停止。失败的工具不会被缓存，所以该错误不会被重放。格式错误的 `TRACEPARENT` 仍然只是警告。工具无法启动时，错误会写入 stderr，构建也会失败。

即使没有开启追踪，串行编译和远程分发也能记录警告。首次出现警告时，`toolexec` 依次尝试用 `GOBUILDD_TRACE_SESSION_DIR`、`GOBUILDD_TRACE_KEY` 和有效 `TRACEPARENT` 中的 trace ID 定位会话。它将 WARN 及以上级别的日志追加到会话目录中的 `warnings.log`（上限 64 KiB，之后追加一行 "further warnings dropped"）。无法定位会话或写入失败时，警告会被静默丢弃。使用相同的会话设置运行 `gobuildd trace export` 即可一次性打印并删除日志，即使没有 span 或 span 导出失败也一样。如果 `TRACEPARENT` 格式错误，导出命令仍会打印通过目录或会话键定位到的警告，并保留 span，直到你修正或取消设置该变量。

`prog` 和 `trace` 会将运行时警告写入 stderr。三个命令都使用 Go 的 `log/slog`，每条日志占一行，以命令名为前缀。在自定义包装器中使用 gobuildd 拦截器时，请在运行拦截器链之前设置默认日志处理器，避免诊断信息进入工具的 stdout 和 stderr。例如，使用公开的 [warnlog](https://github.com/yanang007/gobuildd/tree/master/warnlog) 包和会话目录 `dir` 调用 `slog.SetDefault(slog.New(warnlog.NewHandler(warnlog.New(dir), "mytool: ")))`。

## GOCACHEPROG span

设置了 `GOBUILDD_TRACE`（任意非空值）且环境中有 `TRACEPARENT` 时，`gobuildd prog` 会记录一个覆盖其整个生命周期的 `gocacheprog` span（`TRACEPARENT` 的子 span），并在其下为每次缓存操作记录一个 span。这些 span 在 close 时、上传排空之后写入追踪会话。缺少任一变量时，prog 不读取任何追踪设置，也不写入任何内容。每个发往缓存服务器的请求都以 W3C `traceparent`（及 `tracestate`）请求头带上所属的 span：远程 get 带其 `cache get` span，上传带其 `cache upload` span；该 span 被跳过时或其他请求带 `gocacheprog` span。未开启追踪时不发送任何追踪请求头。

| Span | 跳过键 | 属性 |
| ---- | ------ | ---- |
| `gocacheprog` | `cache.session` | 无 |
| `cache get` | `cache.get.hit`、`cache.get.miss` | `gobuildd.cache.result`（`hit` 或 `miss`）；命中时还有 `gobuildd.backend`（`local` 或 `remote`）和 `gobuildd.size` |
| `cache put` | `cache.put` | `gobuildd.kind`、`gobuildd.size`、`gobuildd.upload`（`queued`；因 `GOBUILDD_SKIP_KINDS` 或此前被拒而 `skipped`；没有服务端时为 `local_only`） |
| `cache upload` | `cache.upload` | 每个上传批次一个 span：`gobuildd.batch_size`，以及计数 `gobuildd.uploaded`、`gobuildd.skipped`（服务端拒绝该类型，在本次请求中或对象排队期间）和 `gobuildd.failed`（不为 0 时带 error 状态） |

`cache upload` span 对其批次中的每个对象，都有一个指向该对象 `cache put` span 的 span link，因此后端可以显示一个请求携带了哪些 put。排队期间类型被服务端拒绝的对象不会发送，但仍计入该批次，算作 skipped；只含这类对象的批次也有 span，只是没有发出请求。跳过 `cache.put` 时它没有 link。每个上传失败的对象是一个 `upload failed` span event，带有其 `gobuildd.action_id`、`gobuildd.kind`、`gobuildd.size` 和 `exception.message`。

session 没有远端后端时（`GOBUILDD_URL` 未设置，或命中了 `GOBUILDD_SKIP_COMMANDS` 规则），每个 `cache get` 和 `cache put` span 还会带有 `gobuildd.local_only`（bool，值为 `true`）。它是单独的标记：`gobuildd.cache.result` 和 `gobuildd.upload` 的含义不变。

除 `gocacheprog` 和 `cache upload` 外，每个 span 都带有 `gobuildd.action_id`，即 go 用作 compile `-buildid` 第一段的 20 字符形式，因此一次未命中与随后的 compile 拥有相同的值。`GOBUILDD_TRACE_SKIP` 接受逗号分隔的跳过键列表，列出的不记录，例如 `GOBUILDD_TRACE_SKIP=cache.get.hit,cache.upload`；默认全部记录。go 不会缓存 prog 的 stderr，因此运行时的追踪失败只会在那里打印警告：prog 对 go 的应答和统计行都不会改变。无效的追踪设置会让 prog 在启动时报错并指明该变量，与错误的 `GOBUILDD_DISPATCH_PACKAGES` 相同；格式错误的 `TRACEPARENT` 只是警告，此时 prog 不记录任何内容。

## 服务端 span

服务端通过 OTLP/HTTP（protobuf）批量导出，每个请求记录一个 `server` span。逐对象结果见[指标](metrics.md)。

- 设置 `OTEL_EXPORTER_OTLP_ENDPOINT` 或 `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`。未设置端点或 `OTEL_TRACES_EXPORTER=none` 时关闭导出。导出器只支持 `otlp`。
- `GOBUILDD_SERVER_TRACE_SKIP` 默认跳过 `cache`，也可设置 `exec` 或逗号分隔的组合。`none` 单独使用时记录两组请求。未知值或混用 `none` 会阻止启动。
- 客户端传递 W3C `traceparent` 和 `tracestate`，服务端请求会出现在对应工具或缓存 span 下。无父上下文时开启新追踪。
- `/healthz` 和 `/metrics` 始终跳过。收到 `SIGINT` 或 `SIGTERM` 时最多等待 5 秒完成导出。

span 以服务它的路由命名为 `{METHOD} {route}`：

| Span | 跳过键 |
| ---- | ------ |
| `POST /cache/batch-get` | `cache` |
| `PUT /cache/batch-ref` | `cache` |
| `PUT /cache/batch` | `cache` |
| `POST /exec/missing` | `exec` |
| `PUT /exec/blob/{digest}` | `exec` |
| `GET /exec/blob/{digest}` | `exec` |
| `POST /exec/execute` | `exec` |
| `GET /exec/status` | `exec` |

没有匹配到路由的请求只以其方法命名，例如 `GET`，且不带 `http.route`。span 由 OpenTelemetry `otelhttp` 中间件产生，带有其标准 HTTP 属性，例如 `http.request.method`，handler 发出响应时还有 `http.response.status_code`；匹配到路由时另加 `http.route`（路由的路径，例如 `/exec/blob/{digest}`），客户端设置了 `GOBUILDD_NODE_TAG` 时另加 `gobuildd.node_tag`。`5xx` 响应或 handler 中止时，span 状态为 error。服务端关于某个请求的日志行以 `(node_tag=... trace_id=...)` 结尾，各字段仅在存在时出现，被跳过的请求也是如此。

开启执行器时，`POST /exec/execute` span 有两个子 span。`admission` span 覆盖等待执行器资源的过程，其 `gobuildd.exec.result` 属性说明等待如何结束：动作被准入时为 `ok`，否则为动作结束时的状态，例如 `rejected_resources` 或 `queue_timeout`，此时 span 状态为 error。远程编译 span 由 `gobuildd toolexec` 所用的拦截器链记录，因此与客户端工具 span 同名，例如 `compile example.com/p`（测试变体保留其 ` [p.test]` 后缀），属性也相同（见 [toolexec span](tracing.md#toolexec-span)），另加 `gobuildd.cpu.user`、`gobuildd.cpu.system` 和 `gobuildd.memory.peak`。其 `gobuildd.output` 相对于执行器编译所在的动作目录，因此与客户端的路径不同。

resource 的 `service.name` 为 `gobuildd-server`；`OTEL_SERVICE_NAME` 或 `OTEL_RESOURCE_ATTRIBUTES` 中的 `service.name` 会覆盖它。其余标准设置由 OpenTelemetry SDK 自行读取，其中包括 `OTEL_EXPORTER_OTLP_[TRACES_]HEADERS`、`..._TIMEOUT`、`..._COMPRESSION`、`OTEL_BSP_*` 批处理设置以及 `OTEL_TRACES_SAMPLER`。只有服务端链接 SDK；客户端不经由 SDK 记录 span（ADR 0007）。

## 远程编译

在 `compile` span 中，`gobuildd.dispatch` 的取值为 `remote`、`local` 或 `fallback:<reason>`。详见[回退原因](../troubleshooting.md#包仍在本地编译)。
