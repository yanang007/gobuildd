English | [简体中文](../../zh-CN/guides/remote-cache.md)

# Remote cache

A new CI runner often starts with an empty disk cache. A shared service lets it fetch packages built by another runner.

![Three runners sharing one cache service](../../assets/remote-cache.svg)

Each runner keeps its own local cache. Only objects missing locally need a server lookup.

## How it works

```mermaid
flowchart LR
    A[Local lookup] -->|Hit| B[Reuse output]
    A -->|Miss| C[Server lookup]
    C -->|Hit| D[Populate local cache] --> B
    C -->|Miss| E[Compile and store locally]
    E -. Background upload .-> F[Remote cache]
```

Go asks `GOCACHEPROG` about completed build actions. The client looks up an action ID and verifies the downloaded bytes against the output ID. Go can still compile locally when the server is unavailable.

## Which builds can share results

Toolchain, target platform and build flags affect the action ID. Using `-trimpath` reduces differences between checkout paths. The final link can still run even if all packages hit the cache.

`GOBUILDD_SHARE` controls whether regular Go builds on **the same machine** use the same directory. Cross-runner reuse depends on the server URL. The two settings are independent.

## Get started

- [Connect to a remote cache](connect-cache.md)
- [Reuse the local Go cache](share-cache.md)
- [Deploy a cache server](../deployment/server.md) · [Cache behavior and statistics](../reference/cache.md)
