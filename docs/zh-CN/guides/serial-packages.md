[English](../../en/guides/serial-packages.md) | 简体中文

# 限制大包并行编译

如果几个大包同时编译会耗尽内存，可以把它们放进同一组，让它们依次编译。其他包仍可并行。需要 Go 1.24+ 和 `gobuildd`，无需服务端。

## 示例效果 {#viewer}

在 Ubuntu 24.04（WSL 2，linux/amd64）上，用 Go 1.25.12 和 `go build -p 8` 构建 8 个独立的包。每个包都有 2,000 个生成的函数。只有 `serial1` 到 `serial4` 共用编译锁，`free1` 到 `free4` 不受这条规则限制。

<TraceViewer :sample="sample" group-compiles />

- **组内依次启动**。菱形标记 `compile started`，浅色段包含等锁和启动准备。本次顺序为 `serial2 → serial1 → serial4 → serial3`。例如 `serial2` 在 625.39 ms 结束，`serial1` 在 692.27 ms 启动。
- **组外并行编译**。从 218.59 ms 到 619.60 ms，四个 `free` 包都在与 `serial2` 一起编译。组外包无需等待这把锁，也不会记录这条启动事件。

[下载实测追踪](../../assets/examples/build-tracing/serial.json)（已移除本机输出路径）

## 选择包并采集时间线

在 Go 模块根目录打开未配置远程分发的新终端。运行 `go list ./...`，用一条正则匹配要串行编译的包。下面的规则只匹配示例中的四个 `serial` 包。

::: code-group

```sh [Linux / macOS]
export GOBUILDD_SERIAL_PACKAGES='^example[.]org/demo/serial[1-4]$'
export GOBUILDD_TRACE_FILE=serial.jsonl
export GOBUILDD_DIR="$(mktemp -d)"
gobuildd trace exec --go -- go build ./...
```

```powershell [Windows]
$env:GOBUILDD_SERIAL_PACKAGES = '^example[.]org/demo/serial[1-4]$'
$env:GOBUILDD_TRACE_FILE = 'serial.jsonl'
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
gobuildd trace exec --go -- go build ./...
```

:::

## 检查执行顺序

在[上方查看器](#viewer)中打开 `serial.jsonl`，搜索 `compile started`。同组内，后一个包的启动事件应出现在前一个包的 span 结束之后。点击一行可查看等锁毫秒数 `gobuildd.serial.wait_ms`。如果缺少预期的事件，检查包名是否匹配或编译是否命中缓存。

::: details 复现实测示例

在仓库根目录用 `sh examples/serial-compilation/run.sh` 运行。脚本需要 `sh` 和 `awk`，Windows 可使用 Git Bash。默认将追踪保存到当前目录的 `serial.jsonl`，也可以传入一个新文件名。每次运行的获锁顺序可能不同。

<<< @/../examples/serial-compilation/run.sh

[查看脚本](https://github.com/yanang007/gobuildd/blob/master/examples/serial-compilation/run.sh)

:::

关闭这个终端即可取消分组并清除追踪设置。[查看锁超时规则](../reference/configuration.md#锁的作用域与超时)

<script setup>
import sample from '../../assets/examples/build-tracing/serial.json?raw'
import TraceViewer from '../../.vitepress/theme/TraceViewer.vue'
</script>
