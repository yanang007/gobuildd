[English](../../en/reference/http-api.md) | 简体中文

# HTTP API

只允许可信客户端访问。设置 token，并在反向代理处终止 TLS。

## 接口

设置 `GOBUILDD_TOKEN` 后，请求 `/cache/*` 和 `/exec/*` 需带 `Authorization: Bearer <token>`，认证失败返回 `401`。

| 方法与路径 | 输入 | 响应 |
| --- | --- | --- |
| `GET /healthz` | 无需认证 | `200 ok` |
| `GET /metrics` | `GOBUILDD_METRICS_PULL=1`，无需认证 | Prometheus 指标 |
| `POST /cache/batch-get` | 最多 1024 个 action ID | 命中清单和对象内容 |
| `PUT /cache/batch-ref` | 对象元数据 | 逐对象返回结果或 `need_body` |
| `PUT /cache/batch` | `multipart/mixed` | 逐对象写入结果 |
| `POST /exec/missing` | 输入摘要 | 缺失的输入 |
| `PUT /exec/blob/{digest}` | 输入内容及精确长度 | 写入状态 |
| `GET /exec/blob/{digest}` | 输出摘要与查询参数 | 输出内容 |
| `POST /exec/execute` | 编译动作 | 执行状态与输出 |
| `GET /exec/status` | 无请求体 | `capacity`, `inUse`, `queue`, `actions` |

## 缓存批次与错误

`PUT /cache/batch-ref` 接收每批对象的 action ID、output ID、大小和类型组成的 JSON 数组。已有内容会直接建立 action 索引，服务端也可以拒收跳过的类型。只有 `need_body` 项才会上传正文。服务端没有此接口时，客户端按原流程上传整批。引用命中计为上传成功，传输的内容字节数为零。

`PUT /cache/batch` 的请求体是 `multipart/mixed`，每个对象一个 part，元数据放在 part 头 `Gobuildd-Action-Id`、`Gobuildd-Output-Id`、`Gobuildd-Size` 和可选的 `Gobuildd-Kind` 中。返回 `200` 和一个 JSON 数组，按顺序给出每个对象的结果：`stored`、`skipped`（类型被拒绝，类型名在 `kind` 中）、`corrupt`（内容与大小或 output ID 不符）、`rejected`（ID 格式错误）或 `error`（服务端写入失败，如磁盘满）。

`POST /cache/batch-get` 的请求体是十六进制 action ID 的 JSON 数组（最多 1024 个），返回 `200` 和 `multipart/mixed` 响应体：先是命中项的 JSON 清单，然后每个命中项一个 part。不在清单里的 ID 即为 miss。

整个请求格式错误时返回 `400`，超过批次上限时返回 `413`。服务端按顺序处理各个 part，出错 part 之前的对象可能已经存储。客户端把 `413` 计为上传失败，但不会因此熔断，因为服务端本身正常；出现 `413` 说明客户端的批次上限大于服务端。

[批次协议](https://github.com/yanang007/gobuildd/blob/master/docs/adr/0005-batched-wire-and-client-upload-queue.md) · [传输格式](https://github.com/yanang007/gobuildd/tree/master/internal/wire)

### Go 后端接口


Go 接口 `cache.Backend` 只有两个批量方法。`Get` 按 action ID 或 output ID 查询，可选只返回元数据。`Put` 写入内容时可以带上 action ID，也可以单独将 action ID 关联到已有内容。HTTP 缓存协议不变。对于只按 output ID 读写内容的请求项，`cache/remote` 逐项返回 `cache.ErrUnsupported`。

## 执行器的输入与输出

执行接口要求 `GOBUILDD_EXEC=1`。上传 blob 时必须提供准确的 `Content-Length`，空输入也要写 `0`。服务端校验长度和 SHA-256。

内置执行器先按 SHA-256 在服务端缓存中查找输入，再查私有临时存储。设置 `GOBUILDD_SHARE=1` 时，服务端缓存就是宿主 GOCACHE。客户端只上传缺少的输入。上传的输入和编译器的原始输出都写入临时存储。通过 Go API 独立运行的执行器可以将所有内容存入同一个临时存储。

对于符合条件的纯 Go 包，执行器在 Go 提供 action ID 之前就按 output ID 将最终归档写入服务端缓存。如果任一端跳过 `archive`，或写入缓存失败，执行器会将原始内容保存在临时存储中。客户端把每个输出的 `queries` 参数拼到对应的下载 URL 上。通过引用下载归档时，服务端只在下载流中还原编译器原始的 build ID，客户端校验原始内容的摘要。

随后 Go 正常完成缓存写入。独立的 `/cache/batch-ref` 请求通过 output ID 将 Go 的 action ID 关联到同一份最终归档。只要目标缓存已有相同内容，即便 URL 不同，也只上传元数据。缺失的文件仍正常上传。

每次编译都在自己的目录中运行，使用输入的副本，环境中只有目标平台设置（`GOOS`、`GOARCH`、`GOAMD64`、`GOARM`、`GOEXPERIMENT` 等）。来自其他操作系统的分发在远程执行器上是交叉编译，因此任何客户端操作系统都可以使用任何服务端操作系统。

[远程编译设计](https://github.com/yanang007/gobuildd/blob/master/docs/adr/0010-remote-compile-dispatch.md)
