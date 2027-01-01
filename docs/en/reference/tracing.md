English | [简体中文](../../zh-CN/reference/tracing.md)

# Trace export and spans

Look up attributes and filters by span source. [Capture a trace](../guides/capture-trace.md) · [CLI](cli.md#trace-commands) · [Environment variables](configuration.md#tracing)

## Trace context

| Field | Scope |
| --- | --- |
| `TRACEPARENT`, `TRACESTATE` | Parent context inherited by child processes. |
| `GOBUILDD_TRACE_KEY` | Job session, outer span identity and trace ID when there is no parent. |
| `trace begin --key` | Override the key for this invocation only. |

A span’s `begin` and `end` must share a session directory. Across jobs, share the directory and restore the original key at close. The [multi-job example](../examples/build-tracing/multi-job.md) performs both operations in the final job.

## Export and recovery

| Behavior | Rule |
| --- | --- |
| Span kind | `begin` and `exec` default to `internal`. Override with `-k`. Tool and cache spans always use `internal`. |
| Batching | Defaults to 512 spans per request and four concurrent requests. |
| Retries | Session files are deleted only after complete delivery. Deduplicate by span ID when retrying partially sent files. |
| Result | One stderr line per trace reports the span count and trace ID or a link from `GOBUILDD_TRACE_URL_TEMPLATE`. |
| Configuration errors | Invalid flags or settings cause trace commands to exit with `2`. |
| Runtime errors | An unreachable collector or unwritable session directory produces a warning. `begin` and `end` return the incoming parent unchanged. |

After a crash, pending files remain in the session directory. Reuse its settings with `gobuildd trace export` to retry. With the same key, `begin` warns and restarts its previously open span.

### Attribute types

| OTLP type | Example attributes |
| --- | --- |
| `intValue` | `process.exit.code`, `gobuildd.exit_code`, `gobuildd.size`, `gobuildd.serial.wait_ms`, `gobuildd.batch_size`, `gobuildd.memory.peak` |
| `doubleValue` | `gobuildd.cpu.user`, `gobuildd.cpu.system` |
| `boolValue` | `gobuildd.local_only` |
| `stringValue` | `gobuildd.action_id`, `gobuildd.package` and custom values from `-a` or `GOBUILDD_TRACE_ATTRS` |

OTLP JSON encodes 64-bit integers as decimal strings. CPU times are in seconds. Memory and object sizes are in bytes.

## toolexec spans

With `GOBUILDD_TRACE` and a parent context, tool invocations other than `-V=full` probes produce one `<tool> <package>` span. Without a package the name is the tool alone. A cached package has no compile span.

| Attribute | Type | When present |
| --- | --- | --- |
| `gobuildd.tool`, `gobuildd.package` | string | Tool name and the import path supplied by Go. |
| `gobuildd.action_id` | string | From the compiler or linker `-buildid`. |
| `gobuildd.output` | string | Output path. |
| `gobuildd.exit_code` | int | Recorded on exit. Startup failures and signals mark the span as failed without an exit code. |
| `gobuildd.serial.wait_ms` | int | Milliseconds waiting for a compile lock. |

A [serialized compile](../guides/serial-packages.md#viewer) span includes time waiting for the lock. The `compile started` event records a successful compiler process start. It is absent if the process fails to start.

`GOBUILDD_TRACE_SKIP` takes a comma list of skip keys not to record: `tool.compile`, `tool.asm`, `tool.link`, `tool.cgo`, `tool.vet`, and `tool.other` for any other tool, e.g. `GOBUILDD_TRACE_SKIP=tool.vet,tool.other`.

A tracing failure at run time never fails the tool and never reaches its stderr: go caches a compile's or link's output and replays it on every cache hit. An invalid tracing setting is different: with `GOBUILDD_TRACE` or dispatch on, `gobuildd toolexec` runs no tool, prints an error naming the variable on stderr and exits 2, so the build stops at its first tool. A failed tool is not cached, so the error is not replayed. A malformed `TRACEPARENT` is still only a warning. A failure to start the tool is reported on stderr and fails the build.

Serial compilation and dispatch can log warnings even with tracing off. On the first warning, `toolexec` looks for `GOBUILDD_TRACE_SESSION_DIR`, then `GOBUILDD_TRACE_KEY`, then the trace ID of a valid `TRACEPARENT`. It appends WARN and higher records to the session's `warnings.log` (64 KiB, then a "further warnings dropped" line). If no session can be identified or writing fails, it silently drops the warning. Run `gobuildd trace export` with the same session settings to print and remove the log once, even if there are no spans or span export fails. If `TRACEPARENT` is malformed, export still prints warnings located by directory or key and leaves spans untouched until you fix or unset it.

`prog` and `trace` send runtime warnings to stderr. All three commands use Go's `log/slog` with a command prefix and one line per record. If you use gobuildd interceptors in your own wrapper, install a default handler that keeps diagnostics off tool stdout and stderr before running the chain. For example, use `slog.SetDefault(slog.New(warnlog.NewHandler(warnlog.New(dir), "mytool: ")))` with the public [warnlog](https://github.com/yanang007/gobuildd/tree/master/warnlog) package and your session directory.

## GOCACHEPROG spans

With `GOBUILDD_TRACE` set (any non-empty value) and a `TRACEPARENT` in the environment, `gobuildd prog` records a `gocacheprog` span for its lifetime, a child of `TRACEPARENT`, and under it one span per cache operation. It writes them to the trace session on close, after the upload drain. Without either variable, prog reads no trace settings and writes nothing. Each request to the cache server carries the span it belongs to as the W3C `traceparent` (and `tracestate`) header: a remote get its `cache get` span, an upload its `cache upload` span, and the `gocacheprog` span when that span is skipped or for any other request. Without tracing no trace header is sent.

| Span | Skip key | Attributes |
| ---- | -------- | ---------- |
| `gocacheprog` | `cache.session` | none |
| `cache get` | `cache.get.hit`, `cache.get.miss` | `gobuildd.cache.result` (`hit` or `miss`); on a hit also `gobuildd.backend` (`local` or `remote`) and `gobuildd.size` |
| `cache put` | `cache.put` | `gobuildd.kind`, `gobuildd.size`, `gobuildd.upload` (`queued`, `skipped` by `GOBUILDD_SKIP_KINDS` or an earlier refusal, or `local_only` without a server) |
| `cache upload` | `cache.upload` | One span per upload batch: `gobuildd.batch_size` and the counts `gobuildd.uploaded`, `gobuildd.skipped` (the server refused the kind, in this request or while the object was queued) and `gobuildd.failed` (status error when not 0) |

A `cache upload` span has a span link to the `cache put` span of each object in its batch, so a backend can show which puts a request carried. Objects whose kind the server refused while they were queued are not sent but still count in the batch, as skipped; a batch of only such objects has its span too, without a request. With `cache.put` skipped it has no links. Each failed object is an `upload failed` span event with its `gobuildd.action_id`, `gobuildd.kind`, `gobuildd.size` and `exception.message`.

When the session has no remote backend, because `GOBUILDD_URL` is unset or a `GOBUILDD_SKIP_COMMANDS` rule matched, every `cache get` and `cache put` span also carries `gobuildd.local_only` (a bool, `true`). It is a separate marker: `gobuildd.cache.result` and `gobuildd.upload` keep their meaning.

Every span but `gocacheprog` and `cache upload` carries `gobuildd.action_id`, the 20-character form go uses as the first part of a compile's `-buildid`, so a miss and the compile that follows it share it. `GOBUILDD_TRACE_SKIP` takes a comma-separated list of skip keys not to record, e.g. `GOBUILDD_TRACE_SKIP=cache.get.hit,cache.upload`; by default all are recorded. go does not cache prog's stderr, so a tracing failure at run time is a warning there: prog's answers to go and its stats line do not change. An invalid tracing setting stops prog at startup with an error naming the variable, as a bad `GOBUILDD_DISPATCH_PACKAGES` does; a malformed `TRACEPARENT` is a warning, and prog then records nothing.

## Server spans

The server exports batches via OTLP/HTTP (protobuf), recording one `server` span per request. See [metrics](metrics.md) for per-object results.

- Set `OTEL_EXPORTER_OTLP_ENDPOINT` or `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`. A missing endpoint or `OTEL_TRACES_EXPORTER=none` disables export. The supported exporter is `otlp`.
- `GOBUILDD_SERVER_TRACE_SKIP` defaults to `cache`. It also accepts `exec` or a comma-separated list. `none` alone traces both groups. Unknown keys or combining `none` with other keys prevent startup.
- The client propagates W3C `traceparent` and `tracestate`. Server requests appear under tool or cache spans. Requests without a parent start a trace.
- `/healthz` and `/metrics` are always skipped. On `SIGINT` or `SIGTERM` the server allows up to five seconds to flush.

A span is named `{METHOD} {route}` after the route that served it:

| Span | Skip key |
| ---- | -------- |
| `POST /cache/batch-get` | `cache` |
| `PUT /cache/batch-ref` | `cache` |
| `PUT /cache/batch` | `cache` |
| `POST /exec/missing` | `exec` |
| `PUT /exec/blob/{digest}` | `exec` |
| `GET /exec/blob/{digest}` | `exec` |
| `POST /exec/execute` | `exec` |
| `GET /exec/status` | `exec` |

A request no route matches is named by its method alone, such as `GET`, and has no `http.route`. Spans come from the OpenTelemetry `otelhttp` middleware and carry its standard HTTP attributes, such as `http.request.method` and, when the handler sent a response, `http.response.status_code`; a matched route also adds `http.route` (the path of the route, such as `/exec/blob/{digest}`), and a client `GOBUILDD_NODE_TAG` adds `gobuildd.node_tag`. A `5xx` response or an aborted handler gives the span status error. The server's log lines about a request end with `(node_tag=... trace_id=...)`, each field when present, skipped requests included.

With the executor on, a `POST /exec/execute` span has two children. The `admission` span covers the wait for executor resources, and its `gobuildd.exec.result` attribute says how the wait ended: `ok` when the action was admitted, otherwise the status the action ended with, such as `rejected_resources` or `queue_timeout`, and the span then has status error. The remote compile span is recorded by the interceptor chain `gobuildd toolexec` uses, so it has the client tool span's name, such as `compile example.com/p` (a test variant keeps its ` [p.test]` suffix), and its attributes (see [toolexec spans](tracing.md#toolexec-spans)), plus `gobuildd.cpu.user`, `gobuildd.cpu.system` and `gobuildd.memory.peak`. Its `gobuildd.output` is relative to the action directory the executor compiles in, so it differs from the client's path.

The resource's `service.name` is `gobuildd-server`; `OTEL_SERVICE_NAME`, or a `service.name` in `OTEL_RESOURCE_ATTRIBUTES`, overrides it. The remaining standard settings are read by the OpenTelemetry SDK itself, among them `OTEL_EXPORTER_OTLP_[TRACES_]HEADERS`, `..._TIMEOUT`, `..._COMPRESSION`, the `OTEL_BSP_*` batch settings and `OTEL_TRACES_SAMPLER`. Only the server links the SDK; the client records its spans without it (ADR 0007).

## Remote compilation

On a `compile` span, `gobuildd.dispatch` records `remote`, `local` or `fallback:<reason>`. See [fallback reasons](../troubleshooting.md#a-package-still-builds-locally).
