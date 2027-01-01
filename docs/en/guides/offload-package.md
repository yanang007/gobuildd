English | [简体中文](../../zh-CN/guides/offload-package.md)

# Offload a package

Send a selected package to an executor while keeping the project’s usual `go build` command. Install Go 1.24+ and `gobuildd`.

## Start an executor

For a local trial, start the [server binary](../deployment/server.md) in another terminal. Match the client Go version down to the patch number.

::: code-group

```sh [Linux / macOS]
export GOBUILDD_ADDR=127.0.0.1:8080
export GOBUILDD_DIR="$HOME/.gobuildd/server-cache"
export GOBUILDD_EXEC=1
export GOBUILDD_EXEC_GOROOTS="$(go env GOROOT)"
gobuildd-server
```

```powershell [Windows]
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
$env:GOBUILDD_DIR = Join-Path $HOME '.gobuildd/server-cache'
$env:GOBUILDD_EXEC = '1'
$env:GOBUILDD_EXEC_GOROOTS = go env GOROOT
gobuildd-server
```

:::

> [!NOTE]
> For a [separate executor](../deployment/executor.md), skip startup, substitute its HTTPS URL below and supply `GOBUILDD_TOKEN` through your secret store.

## Select a package

In a fresh terminal at the module root, run `go list ./...`. Replace `example.org/offload` with the chosen import path, writing dots as `[.]` in the pattern.

On Windows, use the [compiler wrapper from the PowerShell installer](../reference/cli.md).

::: code-group

```sh [Linux / macOS]
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_EXEC_URL=http://127.0.0.1:8080
export GOBUILDD_DISPATCH_PACKAGES='^example[.]org/offload$'
export GOFLAGS="$(go env GOFLAGS) -trimpath '-toolexec=gobuildd toolexec'"
export GOBUILDD_DIR="$(mktemp -d)"
go build ./...
```

```powershell [Windows]
$env:GOCACHEPROG = "gobuildd prog"
$env:GOBUILDD_EXEC_URL = 'http://127.0.0.1:8080'
$env:GOBUILDD_DISPATCH_PACKAGES = '^example[.]org/offload$'
$wrapper = Join-Path (Split-Path (Get-Command gobuildd.exe).Source) 'gobuildd-mock\compile.exe'
$env:GOFLAGS = "$(go env GOFLAGS) -trimpath '-toolexec=`"$wrapper`"'"
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
go build ./...
```

:::

## Verify dispatch

For a single successful dispatch, expect `dispatch=1 fallback=0`. If `dispatch=0`, check the import path and cache hits. For positive `fallback`, [check the reason](../troubleshooting.md#a-package-still-builds-locally). Use `go build ./...` for subsequent builds.

::: details Test with a standalone module in a fresh shell

<<< @/../examples/remote-compilation/run.sh

[View script](https://github.com/yanang007/gobuildd/blob/master/examples/remote-compilation/run.sh)

:::

[Package rules and timeouts](../reference/configuration.md#dispatch)
