English | [简体中文](../../zh-CN/guides/share-cache.md)

# Reuse the local Go cache

On a persistent runner, ordinary Go builds and builds using `gobuildd` can share a disk directory. No server is required.

## Build against the same directory

With Go 1.24+ and `gobuildd` installed, open a fresh shell in a Go module. Populate the native Go cache before enabling sharing.

::: code-group

```sh [Linux / macOS]
unset GOBUILDD_DIR
unset GOBUILDD_URL
unset GOCACHEPROG
go env GOCACHE
go build ./...

export GOBUILDD_SHARE=1
export GOCACHEPROG="gobuildd prog"
go build ./...
```

```powershell [Windows]
$env:GOBUILDD_DIR = $null
$env:GOBUILDD_URL = $null
$env:GOCACHEPROG = $null
go env GOCACHE
go build ./...

$env:GOBUILDD_SHARE = '1'
$env:GOCACHEPROG = "gobuildd prog"
go build ./...
```

:::

## Check local hits

Look for a positive `hit_local` on the second build. If there are no hits, compare `go env GOCACHE` and build flags across runs. `GOBUILDD_DIR` overrides automatic directory selection.

Close the shell to restore your previous settings. See [Manage cache storage](../deployment/storage.md) for retention rules.
