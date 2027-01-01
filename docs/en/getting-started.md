English | [简体中文](../zh-CN/getting-started.md)

# Get started

Set up a remote cache service on your machine and store build outputs from an existing Go project. Already have a server? [Connect your project](guides/connect-cache.md).

You need Docker, Go 1.24 or later and a Go module that builds successfully. Open a fresh terminal in the module directory with port 8080 available. On Windows, use PowerShell.

## 1. Start the cache server

```sh
docker run -d --name gobuildd-demo -p 127.0.0.1:8080:8080 -e GOBUILDD_SHARE=0 -e GOBUILDD_DIR=/tmp/gobuildd ghcr.io/yanang007/gobuildd-server:0.15.3
```

::: code-group

```sh [Linux / macOS]
curl --retry 5 --retry-connrefused -fsS http://127.0.0.1:8080/healthz
```

```powershell [Windows]
(iwr -UseBasicParsing http://127.0.0.1:8080/healthz).Content
```

:::

Continue when you see `ok`. If the container is still starting, retry the health check. The service is reachable only from this host and stores its cache inside the temporary container.

> [!NOTE]
> For multiple machines, configure persistent storage, authentication and TLS. See [Deploy a cache server](deployment/server.md).

## 2. Install the client

::: code-group

```sh [Linux / macOS]
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
gobuildd version
```

```powershell [Windows]
iwr -UseBasicParsing https://github.com/yanang007/gobuildd/releases/latest/download/install.ps1 | iex
gobuildd version
```

:::

Check the reported version. If the shell cannot find the command, reopen it or check the [installer options](reference/configuration.md#installer).

## 3. Connect your project

Use a fresh local cache so previous builds cannot mask the upload.

::: code-group

```sh [Linux / macOS]
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_URL=http://127.0.0.1:8080
export GOFLAGS="$(go env GOFLAGS) -trimpath"
export GOBUILDD_DIR="$(mktemp -d)"
go build ./...
```

```powershell [Windows]
$env:GOCACHEPROG = "gobuildd prog"
$env:GOBUILDD_URL = "http://127.0.0.1:8080"
$env:GOFLAGS = "$(go env GOFLAGS) -trimpath"
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
go build ./...
```

:::

## Check the upload

Check the `gobuildd:` summary at the end of the build. This excerpt comes from the first build of a single-package module on Windows with Go 1.25.12 and an empty cache server.

```console
gobuildd: get=1 hit_local=0 hit_remote=0 miss=1 put=3 upload_ok=3 upload_fail=0 ...
```

Here, `upload_ok=3` means three cache objects reached the server, and `upload_fail=0` means no uploads failed. Counts vary by project. A local build can succeed even when the server is offline.

Keep the container running to [verify reuse across runners](guides/connect-cache.md). If uploads failed, [check connectivity](troubleshooting.md#no-remote-hits).
