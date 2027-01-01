English | [简体中文](../../zh-CN/guides/serial-packages.md)

# Limit parallel compilation

Let memory-intensive packages take turns compiling while other packages build in parallel. Install Go 1.24+ and `gobuildd`. No server is required.

## What you will see {#viewer}

This build ran on Ubuntu 24.04 (WSL 2, linux/amd64) with Go 1.25.12 and `go build -p 8`. Each of the eight independent packages has 2,000 generated functions. Only `serial1` through `serial4` share a lock. The rule leaves `free1` through `free4` unrestricted.

<TraceViewer :sample="sample" group-compiles />

- **Inside the group**, each diamond marks a `compile started` event. The pale section includes lock wait and startup work. The order was `serial2 → serial1 → serial4 → serial3`. For example, `serial2` finished at 625.39 ms and `serial1` started at 692.27 ms.
- **Outside the group**, all four `free` compile spans overlapped with `serial2` from 218.59 ms to 619.60 ms. These packages skip the lock and do not emit this start event.

[Download the recorded trace](../../assets/examples/build-tracing/serial.json) with local output paths removed.

## Choose packages and capture a timeline

Open a fresh shell without dispatch rules at your module root. Run `go list ./...` and write one pattern matching the packages that should take turns. The rule below selects just the four `serial` packages in this example.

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

## Check the order

Open `serial.jsonl` in the [viewer above](#viewer) and search for `compile started`. Within each group, every compiler should start after the previous span ends. Select a row to check `gobuildd.serial.wait_ms`. For missing events, check the package pattern and cache hits.

::: details Reproduce the sample

Run `sh examples/serial-compilation/run.sh` from the repository root with `sh` and `awk` available. On Windows, use Git Bash. The script saves `serial.jsonl` in the current directory or accepts a new filename as its argument. The order of lock acquisition can vary between runs.

<<< @/../examples/serial-compilation/run.sh

[View script](https://github.com/yanang007/gobuildd/blob/master/examples/serial-compilation/run.sh)

:::

Close this terminal to clear the grouping and tracing settings. [Check lock timeouts](../reference/configuration.md#lock-scope-and-timeouts)

<script setup>
import sample from '../../assets/examples/build-tracing/serial.json?raw'
import TraceViewer from '../../.vitepress/theme/TraceViewer.vue'
</script>
