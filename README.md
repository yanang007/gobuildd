[![GoBuild.d — Go Build Distributed](docs/assets/header.svg)](https://gobiuldd.clind.tech/)

[Documentation](https://gobiuldd.clind.tech/en/) · [Get Started](https://gobiuldd.clind.tech/en/getting-started.html) · [Guides](https://gobiuldd.clind.tech/en/#guides) · [Examples](https://gobiuldd.clind.tech/en/examples/README.html) · [Reference](https://gobiuldd.clind.tech/en/reference/configuration.html) · [Troubleshooting](https://gobiuldd.clind.tech/en/troubleshooting.html) · [Changelog](CHANGELOG.md)

English | [简体中文](README.zh-CN.md)

[![Release](https://img.shields.io/github/v/release/yanang007/gobuildd)](https://github.com/yanang007/gobuildd/releases) [![CI](https://github.com/yanang007/gobuildd/actions/workflows/ci.yml/badge.svg)](https://github.com/yanang007/gobuildd/actions/workflows/ci.yml) [![Go 1.24+](https://img.shields.io/badge/Go-1.24%2B-00ADD8.svg)](https://go.dev/dl/)

**GoBuild.d** speeds up Go builds in CI. Reuse compiled packages across machines with a self-hosted cache, or send packages that slow down your build to a high-performance build machine.

## Features

| Module | What you can do |
| :---: | --- |
| [<img src="docs/assets/remote-cache.svg" width="104" alt="Three build nodes sharing a cache"><br>Remote cache](https://gobiuldd.clind.tech/en/guides/remote-cache.html) | Share compiled packages across runners. Keep local hits on disk. |
| [<img src="docs/assets/remote-compilation.svg" width="104" alt="A Gopher sends a package to a remote executor and gets the result back"><br>Remote compilation](https://gobiuldd.clind.tech/en/guides/remote-compilation.html) | Offload slow packages to a high-performance build machine and compile the rest locally. |
| [<img src="docs/assets/build-observability.svg" width="104" alt="A Gopher magnifies one span in a build trace"><br>Build observability](https://gobiuldd.clind.tech/en/guides/build-observability.html) | Find slow packages and cache misses with traces and Prometheus metrics. |
| [<img src="docs/assets/build-workflow.svg" width="104" alt="A Gopher conducts sequential and parallel compilation tasks"><br>Build workflow](https://gobiuldd.clind.tech/en/guides/build-workflow.html) | Limit peak memory by compiling selected packages one at a time. |

## Get Started

Set up a remote cache service on your machine and store build outputs from an existing Go project. Already have a server? [Connect your project](https://gobiuldd.clind.tech/en/guides/connect-cache.html).

You need Docker, Go 1.24 or later and a Go module that builds successfully. Open a fresh terminal in the module directory with port 8080 available. On Windows, use PowerShell.

### 1. Start the cache server

```sh
docker run -d --name gobuildd-demo -p 127.0.0.1:8080:8080 -e GOBUILDD_SHARE=0 -e GOBUILDD_DIR=/tmp/gobuildd ghcr.io/yanang007/gobuildd-server:0.15.3
```

**Linux / macOS**

```sh
curl --retry 5 --retry-connrefused -fsS http://127.0.0.1:8080/healthz
```

**Windows PowerShell**

```powershell
(iwr -UseBasicParsing http://127.0.0.1:8080/healthz).Content
```

Continue when you see `ok`. If the container is still starting, retry the health check. The service is reachable only from this host and stores its cache inside the temporary container.

> [!NOTE]
> For multiple machines, configure persistent storage, authentication and TLS. See [Deploy a cache server](https://gobiuldd.clind.tech/en/deployment/server.html).

### 2. Install the client

**Linux / macOS**

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
gobuildd version
```

**Windows PowerShell**

```powershell
iwr -UseBasicParsing https://github.com/yanang007/gobuildd/releases/latest/download/install.ps1 | iex
gobuildd version
```

Check the reported version. If the shell cannot find the command, reopen it or check the [installer options](https://gobiuldd.clind.tech/en/reference/configuration.html#installer).

### 3. Connect your project

Use a fresh local cache so previous builds cannot mask the upload.

**Linux / macOS**

```sh
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_URL=http://127.0.0.1:8080
export GOFLAGS="$(go env GOFLAGS) -trimpath"
export GOBUILDD_DIR="$(mktemp -d)"
go build ./...
```

**Windows PowerShell**

```powershell
$env:GOCACHEPROG = "gobuildd prog"
$env:GOBUILDD_URL = "http://127.0.0.1:8080"
$env:GOFLAGS = "$(go env GOFLAGS) -trimpath"
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
go build ./...
```

### Check the upload

Check the `gobuildd:` summary at the end of the build. This excerpt comes from the first build of a single-package module on Windows with Go 1.25.12 and an empty cache server.

```console
gobuildd: get=1 hit_local=0 hit_remote=0 miss=1 put=3 upload_ok=3 upload_fail=0 ...
```

Here, `upload_ok=3` means three cache objects reached the server, and `upload_fail=0` means no uploads failed. Counts vary by project. A local build can succeed even when the server is offline.

Keep the container running to [verify reuse across runners](https://gobiuldd.clind.tech/en/guides/connect-cache.html). If uploads failed, [check connectivity](https://gobiuldd.clind.tech/en/troubleshooting.html#no-remote-hits).

## Contributing

Build the binaries with Go 1.25+ using `go build ./cmd/...`.

[Documentation style guide](docs/README.md) · [Release packaging](.github/RELEASING.md) · [Open an issue](https://github.com/yanang007/gobuildd/issues)
