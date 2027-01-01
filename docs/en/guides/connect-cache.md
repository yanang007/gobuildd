English | [简体中文](../../zh-CN/guides/connect-cache.md)

# Connect to a remote cache

Let your existing project or CI job reuse compiled packages from a server. Use Go 1.24+, `gobuildd` and a reachable service. For a first run, [start a local server](../getting-started.md).

## Configure the build environment

Open a fresh terminal in your Go module. Append `-trimpath` through the environment and keep your usual build command.

::: code-group

```sh [Linux / macOS]
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_URL=http://127.0.0.1:8080
export GOFLAGS="$(go env GOFLAGS) -trimpath"
```

```powershell [Windows]
$env:GOCACHEPROG = "gobuildd prog"
$env:GOBUILDD_URL = "http://127.0.0.1:8080"
$env:GOFLAGS = "$(go env GOFLAGS) -trimpath"
```

:::

> [!NOTE]
> Set the same HTTPS server URL in each CI job. Supply `GOBUILDD_TOKEN` through the CI secret store. See the [server example](../deployment/server.md).

## Verify two builds

Use two temporary directories to simulate fresh runners. For everyday builds just run `go build ./...`.

::: code-group

```sh [Linux / macOS]
export GOBUILDD_SHARE=0
cache_dir="$(mktemp -d)"
```

```powershell [Windows]
$env:GOBUILDD_SHARE = '0'
$cacheDir = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
```

:::

**First build** · An empty server receives three objects with no upload failures.

::: code-group

```sh [Linux / macOS]
export GOBUILDD_DIR="$cache_dir/first"
go build ./...
```

```powershell [Windows]
$env:GOBUILDD_DIR = Join-Path $cacheDir 'first'
go build ./...
```

:::

```console
gobuildd: get=1 hit_local=0 hit_remote=0 miss=1 put=3 upload_ok=3 upload_fail=0 ...
```

**Second build** · Switch to the other empty directory.

::: code-group

```sh [Linux / macOS]
export GOBUILDD_DIR="$cache_dir/second"
go build ./...
```

```powershell [Windows]
$env:GOBUILDD_DIR = Join-Path $cacheDir 'second'
go build ./...
```

:::

```console
gobuildd: get=3 hit_local=0 hit_remote=2 miss=1 put=1 upload_ok=0 upload_fail=0 ...
```

**`hit_remote=2`** means two objects came from the server. These excerpts are from a single-package module on Windows with Go 1.25.12. Counts vary. A warm server may serve hits on the first run.

If there are no remote hits, check `upload_fail` on the first run, then [compare the builds](../troubleshooting.md#no-remote-hits).

::: details Try a self-contained module without an existing project

<<< @/../examples/remote-cache/run.sh

[View script](https://github.com/yanang007/gobuildd/blob/master/examples/remote-cache/run.sh)

:::

[Reuse the local Go cache](share-cache.md) · [Look up summary fields](../reference/cache.md)
