English | [简体中文](../../zh-CN/deployment/executor.md)

# Deploy a remote executor

Use a host with a Go toolchain to compile selected packages for runners. Start both processes locally to check the toolchain and available capacity.

```mermaid
flowchart LR
    R[Runner] -->|/exec/execute| E[gobuildd-server]
    E --> T["GOROOT/pkg/tool"]
    E --> S[(GOBUILDD_EXEC_DIR)]
    T -->|Output| R
```

The executor invokes the server toolchain in a separate work directory. The runner still links the binary.

## Start the executor

[Install the server](server.md) and provide a Go toolchain matching the client patch version, a writable scratch directory and a free port 8080.

> [!WARNING]
> Only accept work from trusted runners. Configure authentication, TLS and network restrictions before exposing the service. Give each executor a separate scratch directory.

::: code-group

```sh [Linux / macOS]
export GOBUILDD_ADDR=127.0.0.1:8080
export GOBUILDD_DIR="$HOME/.gobuildd/server-cache"
export GOBUILDD_EXEC=1
export GOBUILDD_EXEC_GOROOTS="$(go env GOROOT)"
export GOBUILDD_EXEC_DIR="$HOME/.gobuildd/executor"
gobuildd-server
```

```powershell [Windows]
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
$env:GOBUILDD_DIR = Join-Path $HOME '.gobuildd/server-cache'
$env:GOBUILDD_EXEC = '1'
$env:GOBUILDD_EXEC_GOROOTS = go env GOROOT
$env:GOBUILDD_EXEC_DIR = Join-Path $HOME '.gobuildd/executor'
gobuildd-server
```

:::

## Check toolchains and capacity

Find `executor toolchain` in the startup log and check the version. Query status in another terminal. This local sample reflects the test host’s capacity.

::: code-group

```sh [Linux / macOS]
curl -fsS http://127.0.0.1:8080/exec/status
```

```powershell [Windows]
(iwr -UseBasicParsing http://127.0.0.1:8080/exec/status).Content
```

:::

```console
{"capacity":{"cpu":24},"inUse":{"cpu":0},"queue":0,"actions":0}
```

[Offload a package](../guides/offload-package.md) and verify `dispatch=1 fallback=0`. For `no_toolchain` check the toolchain path and patch version, then restart.

[Capacity and scheduling](../reference/configuration.md#remote-executor) · [Provide container toolchains](docker.md)
