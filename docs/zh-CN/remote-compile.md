# 远程编译

CI 运行器编译某些包时内存不足，可以把这些包交给内存更大的机器。Go 仍然先查构建缓存。未命中时，`gobuildd toolexec` 可以把选中的 `compile` 调用交给一台 `gobuildd-server -executor`。运行器上的 Go 处理返回的归档、build ID 和缓存写入。缓存命中时无需调用编译器。

## 在客户端选择包

先在执行节点安装匹配的 Go 工具链并启动服务，然后在客户端 shell 中设置以下变量。将地址和导入路径换成自己的执行节点和包。

```sh
export GOBUILDD_EXEC_URL=http://builder.intranet:8080
export GOBUILDD_DISPATCH_PACKAGES='^example[.]com/big(_test)?$'
export GOCACHEPROG='gobuildd prog'
go test -trimpath -toolexec='gobuildd toolexec' example.com/big
```

`-trimpath` 和 `-toolexec` 都是必需的。前者从输出中去掉机器特有的路径，后者让 Go 调用包装器。要让多个命令都使用这两个参数，可设置 `GOFLAGS="-trimpath '-toolexec=gobuildd toolexec'"`。`GOCACHEPROG` 启用缓存客户端，并在每条 Go 命令结束时输出统计。运行器内存紧张时可取消设置 `GOCACHEPROG`，继续使用 Go 的磁盘缓存和远程编译，避免缓存客户端在传输时将完整归档载入内存。

| 客户端变量 | 默认值 | 用途 |
| --- | --- | --- |
| `GOBUILDD_EXEC_URL` | `GOBUILDD_URL` | 执行节点的 HTTP(S) 基础地址。缓存和执行节点分开部署或只配置执行节点时，显式设置此项。两个服务共用 `GOBUILDD_TOKEN` 和 `GOBUILDD_NODE_TAG`。 |
| `GOBUILDD_DISPATCH_PACKAGES` | 空 | 用逗号分隔的 RE2 正则表达式匹配 `TOOLEXEC_IMPORTPATH`。首个匹配项生效。前缀 `!` 表示排除，未匹配的包在本地运行。空值或 `none` 不选择任何包。 |
| `GOBUILDD_DISPATCH_TIMEOUT` | `10m` | 准备输入、传输、排队、执行和取回输出共用的时限。可填正的 Go 时长或秒数。 |
| `GOBUILDD_EXEC_DEBUG_RECORD` | 未设置 | 在 `<dir>/<action hash>/` 下记录已准备好的每个操作，包括 `action.json`、所有输入的 `blobs/<sha256>` 以及含输出摘要的 `result.json`。这些输入包含源码和依赖归档，足以在空执行节点上重放。记录失败的详情写入指定目录下的 `warnings.log`。 |

Go 将内部测试包命名为 `example.com/big [example.com/big.test]`。匹配前会去掉 ` [example.com/big.test]` 后缀。外部测试包仍叫 `example.com/big_test`，所以上例使用 `(_test)?`。若也要选择生成的测试主程序，可追加 `,^example[.]com/big[.]test$`。应将排除规则放在更宽泛的规则前面，例如 `!^example[.]com/big/small$,^example[.]com/big/`。

包装器支持 Go 1.25–1.27 的编译器参数格式。如果所有输入都能映射为本地文件，就可以发送 cgo 生成的 Go 源码、嵌入文件、汇编头文件、覆盖率配置和 PGO 配置文件。C 编译器、汇编器和链接器等其他工具仍在本地运行。版本探测（`-V=full`）原样转发，本地和远程编译可共用 Go 缓存键。

## 配置执行节点

| 服务端变量 | 默认值 | 用途 |
| --- | --- | --- |
| `GOBUILDD_EXECUTOR` | 关闭 | 设为 `1` 或以 `gobuildd-server -executor` 启动，在缓存 API 之外启用 `/exec/`。配置的 bearer token 同时保护两者。 |
| `GOBUILDD_EXEC_GOROOTS` | 未设置 | 按搜索顺序列出额外的 GOROOT 绝对路径或 glob 模式。Unix 用 `:` 分隔，Windows 用 `;`。 |
| `GOBUILDD_EXEC_DIR` | `<cache dir>/executor` | 一个执行节点专用的可写临时目录。启动时清除遗留的操作目录和未完成的上传。 |
| `GOBUILDD_EXEC_CAS_BYTES` | `4294967296`（4 GiB） | 临时内容寻址存储（CAS）的字节上限，须为正数，包括正在上传的内容和编译输出。空间不足时淘汰最久未使用的 blob。操作暂存目录另外占用磁盘空间。 |
| `GOBUILDD_EXEC_CAPACITY` | `cpu=` 后接 `GOMAXPROCS(0)` | 用 `name=count` 列出各维度的总容量，例如 `cpu=8,mem=16`。数量为无单位的非负整数。 |
| `GOBUILDD_EXEC_DEFAULT_DEMAND` | 每个容量维度各一单位 | 没有正向规则匹配时，每次编译的需求量。显式需求会替换整组数值，未列出的维度占用零单位。 |
| `GOBUILDD_EXEC_DEMAND_RULES` | 未设置 | 有序的 JSON 对象数组，`match` 是包匹配规则列表，`demand` 是资源需求。首个匹配的模式生效，负向匹配使用默认需求。 |

```sh
export GOBUILDD_EXEC_CAPACITY='cpu=8,mem=16'
export GOBUILDD_EXEC_DEFAULT_DEMAND='cpu=1,mem=1'
export GOBUILDD_EXEC_DEMAND_RULES='[{"match":"^example[.]com/big(_test)?$","demand":"cpu=2,mem=9"}]'
gobuildd-server -executor
```

两个这样的大包同时编译需要 18 个内存单位，因此第二个要等第一个完成。队列先进先出，队首操作的每个维度都必须有足够容量。某一维度的需求超过总容量时会立即拒绝。各维度的数值用于控制准入，可根据实测的包编译开销设置。请求取消后，服务端会释放资源、停止编译器并删除此次操作的目录。

执行节点按 SHA-256 查找输入，先查缓存目录（执行操作只读），再查临时 CAS。缺少的 blob 由客户端直接上传。每个编译器使用白名单内的环境变量和独立工作目录。Linux 使用 Landlock ABI 3 及以上，macOS 使用 `/usr/bin/sandbox-exec`，Windows 使用限制写入的令牌和目录 ACL，仅允许编译器写入自己的输出目录。操作系统或容器无法实施写入限制时，会回退到本地编译（`exec_failed`）。

## 安装工具链

安装适用于**执行节点宿主机**操作系统和架构的完整 Go 发行包，补丁版本与客户端相同。例如将适用于宿主机的 Go 1.25.12 解压到 `/opt/toolchains/go1.25.12`，设置 `GOBUILDD_EXEC_GOROOTS='/opt/toolchains/*'`。每个版本放在单独的目录，然后启动或重启服务。离线执行节点只使用已安装的编译器。

执行节点在启动时按以下顺序搜索并记录已注册的编译器。同一个 glob 的结果按字典序搜索。多个编译器的 `go tool compile -V=full` 输出相同时，取第一个。与客户端匹配时要求完整字符串一致，包括补丁版本和实验特性后缀。执行节点使用自己的原生编译器，传入客户端的目标设置（`GOOS`、`GOARCH`、架构参数以及 `GOEXPERIMENT`），因此 Windows 运行器也可以使用 Linux 执行节点。

1. `GOBUILDD_EXEC_GOROOTS`。
2. mise 数据目录（`MISE_DATA_DIR`，默认取平台数据目录下的 `mise`）中的 `installs/go/*` 和 `installs/go/*/go`。
3. `~/sdk/go*`。
4. `$GOMODCACHE/golang.org/toolchain@v*-go*.<host-os>-<host-arch>`（模块缓存默认取 GOPATH 第一项下的 `pkg/mod`）。
5. Unix 上的 `/usr/local/go`，最后是服务端二进制构建时使用的 GOROOT（绝对路径时）。

### Linux 容器示例

下面两种方法都使用 `gobuildd-server:local`，其中服务以非 root 用户运行，并有可写的私有缓存。在仓库根目录运行以下命令，为 Linux amd64 执行节点构建二进制（arm64 节点改用 `GOARCH=arm64`）。将生成的二进制移入空的 Docker 构建上下文，在该目录中执行后续 Docker 命令。

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o gobuildd-server ./cmd/gobuildd-server
```

将以下内容保存为 `Dockerfile.base`。

```dockerfile
FROM alpine:3.22
RUN mkdir /cache && chown 65532:65532 /cache
COPY gobuildd-server /usr/local/bin/gobuildd-server
USER 65532:65532
ENV GOBUILDD_DIR=/cache
ENTRYPOINT ["/usr/local/bin/gobuildd-server"]
```

```sh
docker build -f Dockerfile.base -t gobuildd-server:local .
```

**持久卷。** 将每个 Go 发行版复制一次，放入卷中一个新的目录，再将填充好的卷只读挂载到执行节点容器。

```sh
docker volume create gobuildd-toolchains
docker run --rm -v gobuildd-toolchains:/opt/toolchains golang:1.25.12 cp -a /usr/local/go /opt/toolchains/go1.25.12
docker run -d --name gobuildd-volume-example -p 127.0.0.1::8080 -v gobuildd-toolchains:/opt/toolchains:ro -e 'GOBUILDD_EXEC_GOROOTS=/opt/toolchains/*' gobuildd-server:local -executor
```

**多阶段镜像。** 将以下内容保存为 `Dockerfile.executor`。每增加一个发行版，就添加一个 `golang` 构建阶段，并为该版本设置单独的目标目录。

```dockerfile
FROM golang:1.25.12 AS go125
FROM gobuildd-server:local
COPY --from=go125 /usr/local/go /opt/toolchains/go1.25.12
ENV GOBUILDD_EXEC_GOROOTS=/opt/toolchains/*
```

```sh
docker build -f Dockerfile.executor -t gobuildd-executor:local .
docker run -d --name gobuildd-image-example -p 127.0.0.1::8080 gobuildd-executor:local -executor
```

用 `docker logs gobuildd-volume-example` 或 `docker logs gobuildd-image-example` 查看注册的版本。两个示例都将容器的 8080 端口映射到宿主机回环地址上自动分配的端口。用 `docker port gobuildd-volume-example 8080/tcp` 或 `docker port gobuildd-image-example 8080/tcp` 查看地址，在 Docker 宿主机上把 `GOBUILDD_EXEC_URL` 设为 `http://` 加上该地址。

## 阅读调度结果

要追踪选中包的编译，使用上述客户端设置运行 `gobuildd trace exec --go -- go test -trimpath example.com/big`，在追踪中查找该包的 compile span。缓存命中、版本探测或 `GOBUILDD_TRACE_SKIP=tool.compile` 排除该类 span 时，都不会产生这个 span。

工具 span 上的 `gobuildd.dispatch=local` 表示包装器未选择该调用，直接在本地运行。`remote` 表示远程执行的结果已返回给 Go，也包括编译器报错。`fallback:<reason>` 表示调度遇到问题后，包装器在本地运行了原始调用。span 只记录原因类别。由于 Go 可从缓存重放编译器的标准错误，回退诊断单独记录。

| 原因 | 含义 |
| --- | --- |
| `no_trimpath`、`unknown_flag`、`response_file` | 缺少可用的 `-trimpath` 映射、编译器参数不受支持，或遇到 `@` 响应文件，无法改写路径。 |
| `unsupported_invocation` | 包装器无法复现这次调用，例如 Go 版本不受支持、输入无法映射，或使用了 `GOSSAFUNC`、`GODEBUG=asyncpreemptoff=1` 等编译器调试设置。 |
| `invalid_config` | 检查包选择正则表达式、执行节点地址、节点标签和调度超时。 |
| `no_toolchain` | 执行节点日志中有需要安装的确切编译器版本。 |
| `rejected_resources`、`queue_timeout` | 某一维度的需求超过总容量，或排队时已到截止时间。 |
| `missing_inputs` | 暂存时执行节点缺少输入。客户端上传所需 blob 并重试一次，仍缺失时回退。 |
| `exec_failed`、`internal_error` | 编译器无法运行、被终止（例如 OOM）或写入限制无法实施。`internal_error` 包括磁盘已满等暂存和存储错误。 |
| `network_error`、`timeout`、`invalid_response` | HTTP 或传输错误、客户端超时，或响应及输出无法使用，导致远程执行未能完成。 |

编译器正常退出但返回非零状态时（包括编译器内部错误），结果为 `compile_error`。Go 只收到一次编译器的退出码和诊断信息。每个不超过 1 MiB 的诊断输出流都随响应返回。更大的输出流通过经过摘要校验的 blob 传输。客户端和服务端均需支持此扩展才能完整保留大型诊断；新版服务端遇到不支持扩展的客户端时会允许本地重试。设置 `GOCACHEPROG='gobuildd prog'` 且包选择变量非空时，通常的统计行会带以下形式的后缀（设置 `GOBUILDD_QUIET=1` 时静默）。

```text
dispatch=1 fallback=0
dispatch=12 fallback=3(no_toolchain:go1.25.12)
dispatch=1 fallback=10(exec_failed,internal_error,invalid_response,missing_inputs,network_error,no_toolchain:go1.25.12*2,queue_timeout,rejected_resources,unknown_flag)
```

`dispatch` 是采用远程结果的次数，包含 `compile_error`。`fallback` 是回退到本地的次数。直接在本地运行和缓存命中都不计入。第二行的三次回退原因相同。存在多个原因时按键排序，重复的原因用 `*N` 标出次数。统计中 `no_toolchain:` 后接通过校验的 Go 版本（没有有效版本时只显示原因名）。对应的 span 仍显示 `fallback:no_toolchain`。

## 执行节点指标

启用拉取（`GOBUILDD_METRICS_PULL=1` 开放 `/metrics`）或配置 `GOBUILDD_PUSHGATEWAY` 后，会同时收集以下指标和缓存指标。每个时间序列都有 `node_tag`。请求的标签取自 `GOBUILDD_NODE_TAG`，未提供时为空，请求头格式错误时为 `invalid`。

| 指标 | 标签 | 含义 |
| --- | --- | --- |
| `gobuildd_exec_actions_total` | `tool`、`go_version`、`goos`、`goarch`、`result`、`node_tag` | Execute 响应数，包括重试。`result` 的值为 `ok`、`compile_error`、`missing_inputs`、`no_toolchain`、`rejected_resources`、`queue_timeout`、`exec_failed` 或 `internal_error`。 |
| `gobuildd_exec_duration_seconds` | `tool`、`go_version`、`phase`、`node_tag` | 各个已进入阶段的耗时直方图，以秒计。`phase` 为 `queue`、`stage` 或 `run`，包含失败的尝试。 |
| `gobuildd_exec_resource_capacity` | `dimension`、`node_tag` | 每个资源维度的共享总容量，始终使用 `node_tag=""`。 |
| `gobuildd_exec_resource_in_use` | `dimension`、`node_tag` | 各节点已获准运行的操作在每个维度上占用的单位数。 |
| `gobuildd_exec_queue_length` | `node_tag` | 各节点等待准入的操作数。 |
| `gobuildd_exec_input_bytes_total` | `source`、`node_tag` | 成功从 `gocache` 或 `cas` 暂存的字节数，或通过 `upload` 接收的字节数。已上传的 blob 此后每次从临时存储暂存时仍会计入 `cas`。 |

`go_version` 只取正式或预发布版本号（最多 32 字节）。例如 `compile version go1.25.12 X:boringcrypto` 记为 `go1.25.12`。格式有误、自定义或过长的版本号均记为 `invalid`。`tool` 为 `compile` 或 `invalid`。`goos` 和 `goarch` 指目标平台，操作的环境未通过校验时两者都记为 `invalid`。

用量及队列指标只保留有活动或排队操作的节点标签。执行节点空闲时，以空标签报告各维度的零用量和零队列长度。例如 `worker-1` 的任务结束后，抓取结果中可能包含以下行。

```text
gobuildd_exec_actions_total{go_version="go1.25.12",goarch="amd64",goos="linux",node_tag="worker-1",result="ok",tool="compile"} 2
gobuildd_exec_resource_capacity{dimension="cpu",node_tag=""} 2
gobuildd_exec_resource_in_use{dimension="cpu",node_tag=""} 0
gobuildd_exec_queue_length{node_tag=""} 0
```
