[English](../../en/guides/analyze-build.md) | 简体中文

# 分析构建耗时

第二次构建仍然很慢？用追踪对比两次构建，看看哪些包重新编译了，哪些步骤仍在耗时。

## 追踪两次构建

在 Go 模块目录打开一个未配置导出器的新终端。用同一个临时缓存构建两次，分别保存追踪文件。

::: code-group

```sh [Linux / macOS]
export GOBUILDD_SHARE=0
export GOBUILDD_DIR="$(mktemp -d)"
export GOBUILDD_TRACE_FILE=first.jsonl
gobuildd trace exec --go -n build -- go build ./...
export GOBUILDD_TRACE_FILE=second.jsonl
gobuildd trace exec --go -n build -- go build ./...
unset GOBUILDD_TRACE_FILE
```

```powershell [Windows]
$env:GOBUILDD_SHARE = '0'
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
$env:GOBUILDD_TRACE_FILE = 'first.jsonl'
gobuildd trace exec --go -n build -- go build ./...
$env:GOBUILDD_TRACE_FILE = 'second.jsonl'
gobuildd trace exec --go -n build -- go build ./...
$env:GOBUILDD_TRACE_FILE = $null
```

:::

确认 `first.jsonl` 和 `second.jsonl` 都有内容。先对比终端中两次构建的 `hit_local` 和 `miss`。

也可以在[追踪查看器](capture-trace.md#viewer)中分别打开两个文件，搜索 `compile` 或 `link`，对比各次调用的耗时。

## 找出最慢的编译和链接步骤

如果安装了 Python 3，可在同一目录运行下方脚本。它逐个读取 OTLP 记录，按毫秒列出每轮耗时最长的五次工具调用。

将下方脚本保存为 `slowest.py`。

<<< @/../examples/build-tracing/slowest.py

[查看源码](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/slowest.py)

::: code-group

```sh [Linux / macOS]
python3 slowest.py first.jsonl second.jsonl
```

```powershell [Windows]
python slowest.py first.jsonl second.jsonl
```

:::

第二轮只显示文件名时，本轮没有记录到编译或链接调用。并行调用的耗时有重叠，不能直接相加。

## 缓存省下了哪些工作？

[单任务示例](../examples/build-tracing/single-job.md)在 Windows 上用 Go 1.25.12 构建了两次 GoBuild.d。下面只看构建步骤，两次使用同一个本地缓存。

| 构建 | 耗时 | 编译器调用 | 本地命中 |
| --- | ---: | ---: | ---: |
| 空缓存 | 15.07 秒 | 274 次 | 0 次 |
| 复用缓存 | 1.19 秒 | 0 次 | 778 次 |

第二次没有重新编译包，但链接仍用了 0.43 秒。遇到类似情况，可以先查链接耗时。

[实测追踪树](../../assets/examples/build-tracing/span-tree.txt) · [原始构建统计](../../assets/examples/build-tracing/stderr.txt)

## 按现象定位问题

- **同一批包反复编译**：对比各 runner 的[缓存设置](connect-cache.md)。
- **个别大包耗时长**：找到对应的 `compile` span，查看峰值内存 `gobuildd.memory.peak`，再决定是否[远程编译](offload-package.md)。
- **多台 runner 同时变慢**：打开 [Grafana 看板](../examples/docker-compose.md)，对照执行器队列和主机负载。

[追踪 CI 流水线](../examples/build-tracing/multi-job.md) · [导出设置和追踪字段](../reference/tracing.md)
