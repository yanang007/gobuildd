English | [简体中文](../../zh-CN/guides/capture-trace.md)

# Capture a build trace

Save the cache lookups and tool calls of a Go build to a local file without running a trace backend.

## Record a build

Open a fresh shell in a Go module with Go 1.24+ and `gobuildd` installed. Choose a new filename because exports append to existing files.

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

Look for `exported … spans of trace …` and a nonempty `build.jsonl`. Each line is an OTLP JSON document. If the file is missing, check directory permissions and terminal warnings.

## Inspect the trace in your browser {#viewer}

The [sample](../../assets/examples/build-tracing/build.json) comes from a three-package build on Windows with Go 1.25.12. Local output paths have been removed. The compiles for `one` and `two` overlap. Their dependent package `demo` starts compiling after both finish.

Open your `build.jsonl` and select a row to inspect attributes and events. Diamonds mark events as in the [serial compilation example](serial-packages.md#viewer). Search for a `gobuildd.action_id` value to find the cache reads, compiler call and writes for one action. The viewer reads OTLP JSON or JSONL files up to 32 MiB in your browser. Files stay on your machine.

<TraceViewer :sample="sample" />

## Send to a collector

Substitute your OTLP/HTTP collector and search for the trace ID printed in the terminal.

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

[Analyze build time](analyze-build.md) · [Trace a build and lint job](../examples/build-tracing/single-job.md) · [Export and recovery](../reference/tracing.md)

<script setup>
import sample from '../../assets/examples/build-tracing/build.json?raw'
import TraceViewer from '../../.vitepress/theme/TraceViewer.vue'
</script>
