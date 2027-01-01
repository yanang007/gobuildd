English | [简体中文](../../zh-CN/reference/http-api.md)

# HTTP API

Only expose the service to trusted clients. Set a token and terminate TLS at a reverse proxy.

## Endpoints

With `GOBUILDD_TOKEN` set, requests to `/cache/*` and `/exec/*` require `Authorization: Bearer <token>`. Authentication failures return `401`.

| Method and route | Input | Response |
| --- | --- | --- |
| `GET /healthz` | No authentication | `200 ok` |
| `GET /metrics` | `GOBUILDD_METRICS_PULL=1`, no authentication | Prometheus metrics |
| `POST /cache/batch-get` | Up to 1024 action IDs | Hit manifest and contents |
| `PUT /cache/batch-ref` | Object metadata | Per-object result or `need_body` |
| `PUT /cache/batch` | `multipart/mixed` | Per-object write results |
| `POST /exec/missing` | Input digests | Missing inputs |
| `PUT /exec/blob/{digest}` | Input bytes and exact length | Write status |
| `GET /exec/blob/{digest}` | Output digest and query parameters | Output bytes |
| `POST /exec/execute` | Compile action | Status and outputs |
| `GET /exec/status` | No body | `capacity`, `inUse`, `queue`, `actions` |

## Cache batches and errors

`PUT /cache/batch-ref` receives a JSON array of action IDs, output IDs, sizes and kinds for every batch. The server commits the action entry immediately for available content and can refuse skipped kinds. Only `need_body` items go to the multipart upload. A server without this route gets the full batch. Reference hits count as successful uploads with zero content bytes transferred.

`PUT /cache/batch` takes a `multipart/mixed` body, one part per object with its metadata in `Gobuildd-Action-Id`, `Gobuildd-Output-Id`, `Gobuildd-Size` and optionally `Gobuildd-Kind` part headers. It answers `200` with a JSON array holding one result per object, in order: `stored`, `skipped` (kind refused, named in `kind`), `corrupt` (content does not match its size or output ID), `rejected` (malformed IDs) or `error` (a server-side write failure such as a full disk).

`POST /cache/batch-get` takes a JSON array of hex action IDs (at most 1024) and answers `200` with a `multipart/mixed` body: a JSON manifest of the hits, then one part per hit. IDs not in the manifest are misses.

A malformed request as a whole is `400`, one over the batch limits `413`. The server handles parts in order, so objects before the offending part may already be stored. The client counts a `413` as an upload failure but does not trip its breaker on it, since the server is healthy; a `413` means the client's batch limits are larger than the server's.

[Batch protocol](https://github.com/yanang007/gobuildd/blob/master/docs/adr/0005-batched-wire-and-client-upload-queue.md) · [Wire format](https://github.com/yanang007/gobuildd/tree/master/internal/wire)

### Go backend interface

The Go `cache.Backend` API has two batch methods. `Get` looks up actions or outputs, optionally returning metadata only. `Put` stores content with or without an action ID, or binds an action ID to existing content. The HTTP cache protocol is unchanged. `cache/remote` returns `cache.ErrUnsupported` per item for standalone output reads and writes.

## Executor inputs and outputs

Executor endpoints require `GOBUILDD_EXEC=1`. Blob uploads require an exact `Content-Length`, including `0` for empty input. The server checks the length and SHA-256.

The built-in executor looks up inputs by SHA-256 in the server cache first, then in private scratch storage. The server cache is the host GOCACHE when `GOBUILDD_SHARE=1`. The client uploads only missing inputs. Uploaded inputs and raw compiler outputs go to scratch. A standalone executor using the Go API can use a single scratch store for everything.

For eligible pure Go packages, the executor stores the finalized archive in the server cache by output ID before Go supplies an action ID. If either side skips `archive` or the cache write fails, the executor keeps the original bytes in scratch. The client appends each output's `queries` to its download URL. For a referenced archive, the server restores the compiler's original build ID only in the download stream. The client checks the original digest.

Go then finishes its normal cache put. The separate `/cache/batch-ref` request binds Go's action ID to the same finalized bytes by output ID. Even through a different URL, a destination that already holds the archive needs only metadata. Missing files are uploaded normally.

Each compile runs in its own directory with copies of its inputs and an environment that holds only the target settings (`GOOS`, `GOARCH`, `GOAMD64`, `GOARM`, `GOEXPERIMENT` and the like). A dispatch from another OS is a cross compile on the remote executor, so any client OS can use any server OS.

[Remote compilation design](https://github.com/yanang007/gobuildd/blob/master/docs/adr/0010-remote-compile-dispatch.md)
