[English](../../en/guides/capture-trace.md) | 简体中文

# 采集构建追踪

把一次 Go 构建的缓存查询和工具调用写入本地文件，无需启动追踪后端。

## 记录一次构建

在装有 Go 1.24+ 和 `gobuildd` 的模块目录打开新终端。选择一个新文件名，导出器会向已有文件追加数据。

::: code-group

```sh [Linux / macOS]
export GOBUILDD_TRACE_FILE=build.jsonl
gobuildd trace exec --go -n build -- go build ./...
unset GOBUILDD_TRACE_FILE
```

```powershell [Windows]
$env:GOBUILDD_TRACE_FILE = 'build.jsonl'
gobuildd trace exec --go -n build -- go build ./...
$env:GOBUILDD_TRACE_FILE = $null
```

:::

在终端查找 `exported … spans of trace …`，确认 `build.jsonl` 非空。每行是一个 OTLP JSON 文档。若没有文件，检查当前目录的写入权限和终端警告。

## 在浏览器中查看追踪 {#viewer}

下方[示例数据](../../assets/examples/build-tracing/build.json)来自 Windows 上用 Go 1.25.12 构建的三个包，已移除本机输出路径。`one` 和 `two` 的编译时间有重叠，依赖它们的 `demo` 在两者完成后才开始编译。

打开刚生成的 `build.jsonl`，选择一行查看属性和事件。菱形标记事件时间，见[串行编译实测](serial-packages.md#viewer)。搜索 `gobuildd.action_id` 的值，可以找到同一构建动作的缓存读写和编译记录。查看器在浏览器内处理 OTLP JSON 或 JSONL 文件（最大 32 MiB），不会上传文件。

<TraceViewer :sample="sample" />

## 发送到收集器

将地址换为你的 OTLP/HTTP 收集器，按终端输出的 trace ID 查询结果。

::: code-group

```sh [Linux / macOS]
export OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318
gobuildd trace exec --go -n build -- go build ./...
unset OTEL_EXPORTER_OTLP_ENDPOINT
```

```powershell [Windows]
$env:OTEL_EXPORTER_OTLP_ENDPOINT = 'http://127.0.0.1:4318'
gobuildd trace exec --go -n build -- go build ./...
$env:OTEL_EXPORTER_OTLP_ENDPOINT = $null
```

:::

[分析构建耗时](analyze-build.md) · [追踪构建与静态检查](../examples/build-tracing/single-job.md) · [导出与恢复](../reference/tracing.md)

<script setup>
import sample from '../../assets/examples/build-tracing/build.json?raw'
import TraceViewer from '../../.vitepress/theme/TraceViewer.vue'
</script>
