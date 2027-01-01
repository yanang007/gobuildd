English | [简体中文](../../zh-CN/deployment/storage.md)

# Manage cache storage

Identify the build cache and executor scratch store before reclaiming space.

```mermaid
flowchart TD
    A[GOBUILDD_DIR] -->|SHARE=0| P[Private cache · manual cleanup]
    A -->|SHARE=1| G[Host GOCACHE · Go trimming]
    B[GOBUILDD_EXEC_DIR] --> C[Scratch · size-based eviction]
```

Only the scratch store is limited by `GOBUILDD_EXEC_CAS_BYTES`.

## Identify paths and owners

Compare the server startup log and [directory settings](../reference/configuration.md) with `go env GOCACHE` under the same account to identify shared directories.

> [!WARNING]
> Stop builds and services using a private directory before clearing it. `go clean -cache` empties the entire Go cache.

## Reclaim space by cache mode

- **Shared server** · Schedule a regular Go build under the same account with `GOCACHEPROG` disabled, for example `go build`. Go trims entries unused for five days at most once a day. Server hits refresh modification times at most once an hour, preserving entries still used by CI.
- **Server (private mode):** go's trimming does not apply to a private cache dir. Delete the directory periodically to reclaim space.
- **Client (private mode):** go does not trim a cache it reaches through `GOCACHEPROG`, so the private cache dir grows without bound. Ephemeral runners can ignore this. On long-lived runners, delete the directory periodically (for example weekly, from cron, while no build is running). The next builds refill it from the server.
- **Client (shared mode):** the cache dir is the machine's own GOCACHE, so go's built-in trimming applies whenever go runs there without `GOCACHEPROG`.

## Executor scratch storage

Only the executor's private scratch store has automatic size-based eviction. Give each executor its own `GOBUILDD_EXEC_DIR`. The store uses the GOCACHE directory layout under `cas/` and recovers access order from file modification times on restart.

## Verify recovery

Check free space, restart the service and verify that `/healthz` returns `ok`. Rebuild and check that the cache accepts writes and `upload_fail=0`.
