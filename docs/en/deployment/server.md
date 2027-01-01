English | [简体中文](../../zh-CN/deployment/server.md)

# Deploy a cache server

Run `gobuildd-server` on Linux, macOS or Windows with persistent storage for build outputs. A cache-only server needs no Go installation.

```mermaid
flowchart LR
    A[Local client] --> S["127.0.0.1:8080"]
    R[Other runners] -. HTTPS .-> P[Optional reverse proxy] --> S
    S --> D[(Private cache directory)]
```

Start on loopback. For remote runners, keep the proxy on the server host and expose only the proxy.

## Install

Use a writable persistent directory and a free port 8080. Install the server in the service account’s shell or [deploy with Docker](docker.md).

::: code-group

```sh [Linux / macOS]
export SERVER=1
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
unset SERVER
```

```powershell [Windows]
$env:SERVER = '1'
iwr -UseBasicParsing https://github.com/yanang007/gobuildd/releases/latest/download/install.ps1 | iex
$env:SERVER = $null
```

:::

## Private setup

Use a directory separate from the host Go cache. The server creates it on first startup.

::: code-group

```sh [Linux / macOS]
export GOBUILDD_ADDR=127.0.0.1:8080
export GOBUILDD_DIR="$HOME/.gobuildd/server-cache"
export GOBUILDD_SHARE=0
gobuildd-server
```

```powershell [Windows]
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
$env:GOBUILDD_DIR = Join-Path $HOME '.gobuildd/server-cache'
$env:GOBUILDD_SHARE = '0'
gobuildd-server
```

:::

## Verify the service

Check the address from another terminal.

::: code-group

```sh [Linux / macOS]
curl -fsS http://127.0.0.1:8080/healthz
```

```powershell [Windows]
(iwr -UseBasicParsing http://127.0.0.1:8080/healthz).Content
```

:::

```console
ok
```

Next, [verify cache writes and reuse](../guides/connect-cache.md). If startup fails, check the logged configuration path and directory permissions.

> [!IMPORTANT]
> Before connecting other runners, provision both sides with the same `GOBUILDD_TOKEN` through a secret manager and restart the server. Terminate TLS at a reverse proxy forwarding to `127.0.0.1:8080`. Restrict access to trusted runners and use the proxy’s HTTPS base URL on the client.

## Shared setup

To reuse the host GOCACHE, stop the foreground server. Initialize the directory and restart as the cache owner.

::: code-group

```sh [Linux / macOS]
unset GOCACHEPROG
go build std
export GOBUILDD_SHARE=1
export GOBUILDD_DIR="$(go env GOCACHE)"
export GOBUILDD_ADDR=127.0.0.1:8080
gobuildd-server
```

```powershell [Windows]
$env:GOCACHEPROG = $null
go build std
$env:GOBUILDD_SHARE = '1'
$env:GOBUILDD_DIR = go env GOCACHE
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
gobuildd-server
```

:::

## Configuration files

[File paths and precedence](../reference/configuration.md#server-configuration-files) · [Install a system service](system-service.md)

## Cleanup

[Manage cache and executor storage](storage.md)
