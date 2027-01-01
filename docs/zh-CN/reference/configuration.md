[English](../../en/reference/configuration.md) | 简体中文

# 环境变量

变量在对应进程的环境中生效。只有服务端会读取配置文件。

[客户端](#客户端) · [上传批次](#上传批次) · [服务端](#服务端环境变量) · [编译分发](#编译分发) · [执行器](#远程执行器) · [并发](#本地并发控制) · [追踪](#追踪) · [安装](#安装选项)

时长接受 Go duration（`500ms`、`1m`）或秒数（`1.5`）。数量和字节数使用十进制整数，如 `4194304`。除明确允许的零值外，非法值或非正数会导致启动失败。

## 客户端

| 变量 | 类型 | 默认值 | 作用 |
| --- | --- | --- | --- |
| `GOBUILDD_DIR` | Path | `<用户缓存目录>/gobuildd` | 本地缓存目录，不存在时自动创建。Linux 上 `<用户缓存目录>` 是 `$XDG_CACHE_HOME` 或 `~/.cache`。 |
| `GOBUILDD_URL` | URL | 未设置 | 服务端地址。未设置时只使用本地磁盘。 |
| `GOBUILDD_TOKEN` | String | 未设置 | 共享 token，以 `Authorization: Bearer <token>` 发送。 |
| `GOBUILDD_NODE_TAG` | String | 未设置 | 用于日志和指标的节点标签，最多 128 字节。 |
| `GOBUILDD_TIMEOUT` | Duration | `2s` | 远端 get 超时：等待服务端响应头的时间。读取响应体另有上限（30s）。 |
| `GOBUILDD_DRAIN_TIMEOUT` | Duration | `60s` | go 命令结束时，等待未完成上传的时间。 |
| `GOBUILDD_QUIET` | Flag | 未设置 | 设为 `1` 时不输出统计行。 |
| `GOBUILDD_WRITE_BUFFER_BYTES` | Bytes | `16777216` | 每个并发 GOCACHEPROG put 的写缓冲上限（16 MiB）。解码器先合并 Base64 解码后的小块数据，再写文件并计算 SHA-256。缓冲区大小不超过解码后的对象大小。大小不超过 1 KiB 的对象直接写入。设为 `0` 关闭写缓冲。 |
| `GOBUILDD_SKIP_KINDS` | Rules | `index` | 只保存在本地、不上传的条目类型（见[缓存条目类型](cache.md#缓存条目类型)）。 |
| `GOBUILDD_SKIP_COMMANDS` | Rules | [默认规则](cache.md#按父进程命令跳过远端) | 按父进程命令绕过远端，本地缓存仍生效。 |

### 节点标签约束

本节点或仓库的名称，如 `ci-linux/backend`，以 `Gobuildd-Node-Tag` 请求头发送。服务端将其记录为指标的 `node_tag` 标签，并写入错误日志。只允许字母、数字、`.`、`_`、`-` 和 `/`，最长 128 字节。其他值属于配置错误，报错时指明该变量：`gobuildd prog` 启动即退出，`gobuildd trace` 命令以 2 退出，开启追踪或 dispatch 时 `gobuildd toolexec` 不运行工具并以 2 退出。

## 上传批次

| 变量 | 类型 | 默认值 | 作用 |
| --- | --- | --- | --- |
| `GOBUILDD_UPLOAD_BATCH_ITEMS` | Integer | `256` | 一次上传请求最多包含的对象数。 |
| `GOBUILDD_UPLOAD_BATCH_BYTES` | Bytes | `16777216` | 一次上传请求最多包含的内容字节数（16 MiB）。 |
| `GOBUILDD_UPLOAD_SMALL_MAX` | Bytes | `8388608` | 不小于此字节数（8 MiB）的对象单独上传，不参与批量。 |
| `GOBUILDD_UPLOAD_BATCH_DELAY` | Duration | `10ms` | 对象等待所在批次凑满的最长时间，超时后该批次直接发送。 |
| `GOBUILDD_UPLOAD_CONCURRENCY` | Integer | `4` | 同时进行的上传请求数。 |
| `GOBUILDD_UPLOAD_BUFFER_BYTES` | Bytes | `67108864` | 等待上传的字节数（64 MiB）超过此值时，go 的 put 会阻塞，直到上传跟上。 |
| `GOBUILDD_UPLOAD_TIMEOUT` | Duration | `30s` | 每批上传的总超时，包含引用检查和正文上传。 |

对于每个正在处理的 put，prog 保留 Base64 文本（约为对象大小的 4/3），在写入本地文件时逐步解码。上传缓冲区限制的是落盘后排队的文件大小，无法限制这部分内存。

## 共享模式

| 变量 | 类型 | 默认值 | 作用 |
| --- | --- | --- | --- |
| `GOBUILDD_SHARE` | Flag | 未设置 | 设为 `1` 时启用共享模式。 |
| `GOBUILDD_DIR` | Path | `go env GOCACHE` 的结果 | 覆盖确定出的主机 GOCACHE。 |

其他客户端变量（`GOBUILDD_URL`、`GOBUILDD_TOKEN` 等）在两种模式下都适用。

## 服务端配置文件

用 `gobuildd-server --env-file PATH` 或 `GOBUILDD_ENV_FILE` 指定配置文件，命令行优先。两者均未设置时，前台进程先在用户配置目录（Linux 的 `$XDG_CONFIG_HOME` 或 `~/.config`、macOS 的 `~/Library/Application Support`、Windows 的 `%AppData%`）查找 `gobuildd/server.env`，再查找系统配置目录（`/etc`、`/Library/Application Support`、`%ProgramData%`）。日志会输出绝对路径。指定文件缺失或默认位置都没有文件时，在指定位置或用户目录按前台默认值（`:8080`）初始化。创建失败时警告并继续运行。已有文件不可读或格式错误时停止启动。

进程环境变量优先于 dotenv 文件，文件优先于内置默认值。只使用可信文件，文件也能设置 Go 和 OpenTelemetry 变量。包含美元符号的字面量、Windows 路径和正则表达式请用单引号，例如 `GOBUILDD_TOKEN='a$b'`。共享模板中不要写入密钥。修改后重启生效。客户端不读取这个文件。

## 服务端环境变量

| 变量 | 类型 | 默认值 | 作用 |
| --- | --- | --- | --- |
| `GOBUILDD_SHARE` | Flag | 未设置（Docker 镜像中为 `1`） | 设为 `1` 时启用共享模式（见上文）。 |
| `GOBUILDD_DIR` | Path | `<用户缓存目录>/gobuildd`，共享模式下为 `go env GOCACHE`（Docker 镜像中为 `/cache`） | 缓存目录。 |
| `GOBUILDD_ADDR` | String | `:8080` | 监听地址。 |
| `GOBUILDD_TOKEN` | String | 未设置 | 设置后，`/cache/*` 和 `/exec/*` 需要 `Authorization: Bearer <token>`。未设置时服务端输出警告，并接受匿名读写。 |
| `GOBUILDD_METRICS_PULL` | Flag | 未设置 | 设为 `1` 时在 `/metrics` 提供 Prometheus 指标。 |
| `GOBUILDD_PUSHGATEWAY` | URL | 未设置 | Pushgateway 地址。设置后定期推送指标，退出时再推送一次。 |
| `GOBUILDD_PUSH_INTERVAL` | Duration | `15s` | 推送间隔。 |
| `GOBUILDD_SKIP_KINDS` | Rules | `index` | 上传时拒绝的条目类型（见[缓存条目类型](cache.md#缓存条目类型)）。不影响 get。 |
| `GOBUILDD_UPLOAD_BATCH_ITEMS` | Integer | `256` | 一次上传请求最多接受的对象数，超过时返回 `413`。变量名和默认值与客户端相同。 |
| `GOBUILDD_UPLOAD_BATCH_BYTES` | Bytes | `16777216` | 一次上传请求最多接受的内容字节数，超过时返回 `413`。只含一个对象的请求可以超过此值。 |
| `GOBUILDD_EXEC` 和 `GOBUILDD_EXEC_*` | — | 未设置 | 远程编译分发使用的远程执行器；见[远程执行器](configuration.md#远程执行器)。 |
| `OTEL_EXPORTER_OTLP_ENDPOINT` 及其他 `OTEL_*` | String | 未设置 | 通过 OTLP/HTTP 导出请求 span；见[服务端 span](tracing.md#服务端-span)。 |
| `GOBUILDD_SERVER_TRACE_SKIP` | String | `cache` | 逗号分隔的不产生 span 的请求组：`cache`、`exec`，或 `none` 表示两者都追踪；见[服务端 span](tracing.md#服务端-span)。 |

服务端不处理 TLS。需要加密传输时，请在前面加反向代理。

## 编译分发

| 变量 | 类型 | 默认值 | 作用 |
| --- | --- | --- | --- |
| `GOBUILDD_DISPATCH_PACKAGES` | Rules | 空（关闭） | 按导入路径选择远程编译的包，首条匹配规则生效。 |
| `GOBUILDD_EXEC_URL` | URL | `GOBUILDD_URL` | 远程执行器的基础 URL。`GOBUILDD_TOKEN` 和 `GOBUILDD_NODE_TAG` 与缓存一样随请求发送。 |
| `GOBUILDD_DISPATCH_TIMEOUT` | Duration | `10m` | 一次远程编译的派发总超时。服务端等待资源的上限为该时长的 90%。 |
| `GOBUILDD_DISPATCH_QUEUE_TIMEOUT` | Duration | 空（关闭） | 可选的排队时长上限，例如 `500ms` 或 `2s`。服务端等待资源时取该配置与总超时 90% 中的较小值，分配资源后立即停止排队计时。 |
| `GOBUILDD_EXEC_DEBUG_RECORD` | Path | 未设置 | exec 调试输出的目录。每个在远端运行过的动作都会连同全部输入 blob 和结果记录在这里，足以在一台空服务端上重放。记录出错时写入 trace 会话的 `warnings.log`。 |

### 包名规则与错误

逗号分隔的 RE2 规则，与每次编译的导入路径匹配，语法与 `GOBUILDD_SKIP_COMMANDS` 相同：`!` 前缀表示反向规则，第一条匹配的规则生效，`none` 表示关闭。导入路径是去掉 ` [p.test]` 后缀的 `TOOLEXEC_IMPORTPATH`，因此 `^example\.com/big$` 匹配包本身及其内部测试编译，`^example\.com/big(_test)?$` 还匹配外部测试包，`example\.com/big\.test` 是测试主程序。为空、为 `none` 或只有逗号和空格时，toolexec 保持零开销的 exec 路径。开启 dispatch 时，无效的 dispatch 设置（例如错误的规则、`GOBUILDD_DISPATCH_TIMEOUT=bad` 或错误的 `GOBUILDD_NODE_TAG`）属于配置错误，报错时指明该变量：`gobuildd prog` 在启动时失败，`gobuildd toolexec` 不运行工具并以 2 退出，因此构建在第一个工具处停止，而不是全部改为本地编译。

## 远程执行器

| 变量 | 类型 | 默认值 | 作用 |
| --- | --- | --- | --- |
| `GOBUILDD_EXEC` | Flag | 未设置 | 设为 `1` 时在 `/exec/` 下提供远程执行器，使用与缓存相同的 token 和节点标签。 |
| `GOBUILDD_EXEC_DIR` | Path | 缓存目录旁的 `gobuildd-exec` | 临时存储（`cas/`）和动作目录（`actions/`，启动时清空）。 |
| `GOBUILDD_EXEC_CAS_BYTES` | Bytes | `10737418240`（10 GiB） | 临时存储的容量软上限，按去重后的字节数计算。优先淘汰最近最少使用的 blob。即使刚写入的 blob 本身就超过上限，也会保留。 |
| `GOBUILDD_EXEC_GOROOTS` | Glob | 空 | 逗号分隔的 GOROOT glob，用于查找工具链，例如 `/opt/go/*`。 |
| `GOBUILDD_EXEC_DEFAULT_GOROOTS` | Flag | `1` | 同时查找默认位置：mise 安装目录、`~/sdk/go*`、`GOMODCACHE` 中的 `GOTOOLCHAIN` 模块（`golang.org/toolchain@v0.0.1-go*`）和 `/usr/local/go`。设为 `0` 关闭。 |
| `GOBUILDD_EXEC_RESOURCES` | Rules | `cpu=<CPU 数>` | 容量：`name=n,…`。 |
| `GOBUILDD_EXEC_DEMAND` | Rules | 空 | 把导入路径映射到需求的规则，`regex=>name=n,…;regex=>…`。模式使用共享的规则语法，第一条匹配的规则生效；`none` 表示没有规则。模式中的 `,` 或 `;` 写作 `\x2c` 或 `\x3b`。 |
| `GOBUILDD_EXEC_DEFAULT_DEMAND` | Rules | 每个维度一个单位 | 没有规则匹配的包的需求。每个需求只能使用容量中已有的维度。 |

::: code-group

```sh [Linux / macOS]
export GOBUILDD_ADDR=127.0.0.1:8080
export GOBUILDD_EXEC=1
export GOBUILDD_EXEC_RESOURCES=cpu=32,mem=64
export GOBUILDD_EXEC_DEMAND='^example\.com/big$=>cpu=8,mem=32;^example\.com/=>cpu=2,mem=4'
gobuildd-server
```

```powershell [Windows]
$env:GOBUILDD_ADDR = '127.0.0.1:8080'
$env:GOBUILDD_EXEC = '1'
$env:GOBUILDD_EXEC_RESOURCES = 'cpu=32,mem=64'
$env:GOBUILDD_EXEC_DEMAND = '^example\.com/big$=>cpu=8,mem=32;^example\.com/=>cpu=2,mem=4'
gobuildd-server
```

:::

**资源。** 容量和需求是抽象的、没有单位的数值，维度由运维人员命名，因为一个包的编译需要多少内存只能凭经验得知，无法预先测量。只有当需求在每个维度上都能放进空闲资源时，编译才会开始；否则按先进先出的顺序等待，因此大的编译不会被排在后面的小编译饿死。超过容量的需求会被立即拒绝。客户端断开连接时（例如 job 被取消），编译会被杀死，资源被释放，目录被删除。

**工具链。** 服务端无法访问互联网，也不会下载任何东西。它对找到的每个 `compile` 运行 `-V=full`，并在 `listening on` 那一行之前记录这些工具链。同一版本在多处找到时，取排序最靠前的路径。

`GET /exec/status` 返回容量、正在使用的资源、队列长度和动作目录数。

## 本地并发控制

| 变量 | 类型 | 默认值 | 作用 |
| --- | --- | --- | --- |
| `GOBUILDD_SERIAL_PACKAGES` | Rules | 未设置 | 用 RE2 规则对本地编译分组。 |
| `GOBUILDD_SERIAL_TIMEOUT` | Duration | `10m` | 锁无进展时的最长等待时间。 |

::: code-group

```sh [Linux / macOS]
export GOBUILDD_SERIAL_PACKAGES='!^example[.]com/a/small$,^example[.]com/(a|b)/,^example[.]com/(c|d)/'
export GOBUILDD_SERIAL_TIMEOUT=10m
```

```powershell [Windows]
$env:GOBUILDD_SERIAL_PACKAGES = '!^example[.]com/a/small$,^example[.]com/(a|b)/,^example[.]com/(c|d)/'
$env:GOBUILDD_SERIAL_TIMEOUT = '10m'
```

:::

用逗号分隔 RE2 规则，每条正向规则定义一个互斥组，第一条匹配的规则生效。上例中，`example.com` 下的 `a/foo` 和 `b/bar` 共用一把锁，`c` 和 `d` 下的包共用另一把锁，两组可以并行编译。第一条规则用 `!` 排除了 `example.com/a/small`。包路径与远程分发采用相同的匹配方式，会去掉 ` [p.test]` 后缀。未设置、为空、设为 `none` 或只有空格和逗号时关闭分组。

## 锁的作用域与超时

只有本地执行的 `compile` 受限，包括远程分发回退到本地的编译。每次 Go 命令都在自己的临时工作目录中使用独立的锁。等待中的包装器会占用 Go 的并行名额。开启追踪后，工具 span 的 `gobuildd.serial.wait_ms` 记录累计等待毫秒数，`compile started` 事件标记编译器进程的启动时间。等待超时后继续编译也会记录该事件。

`GOBUILDD_SERIAL_TIMEOUT` 为正时长，默认 `10m`。每次锁换手时，等待者重新计时。不保证先进先出，累计等待时间也没有上限。连续一个超时周期没有进展时，等待者直接无锁编译，因此多个包可能同时开始编译。互斥配置无效、无法识别工作目录或锁操作出错时，也会继续编译。有追踪会话时，警告写入会话的 `warnings.log`。

## 追踪

| 变量 | 类型 | 默认值 | 作用 |
| --- | --- | --- | --- |
| `GOBUILDD_TRACE` | String | 未设置 | 非空时在父追踪上下文中记录工具与缓存操作。 |
| `OTEL_SERVICE_NAME` | String | 未设置 | 新 span 的服务名；`-s` 覆盖它。 |
| `GOBUILDD_TRACE_ATTRS` | String | 未设置 | 新 span 的属性，格式 `k=v,...`；`-a` 追加或覆盖。 |
| `GOBUILDD_NODE_TAG` | String | 未设置 | 作为属性 `gobuildd.node_tag` 加到新 span 上。 |
| `GOBUILDD_TRACE_KEY` | String | 未设置 | 任意字符串，例如任务 ID。最外层 span 的 ID（以及没有传入 `TRACEPARENT` 时的 trace ID）由它派生，因此同一任务重跑时能找到自己的 span；它也决定会话目录名。内层 span 的 ID 是随机的。 |
| `GOBUILDD_TRACE_SESSION_DIR` | Path | 未设置 | 原样使用的会话目录（非空时给出警告）。 |
| `GOBUILDD_TRACE_BASE_DIR` | Path | `<tmp>/gobuildd-trace` | 会话目录的上级目录（默认 `<tmp>/gobuildd-trace`），每个会话目录以 `GOBUILDD_TRACE_KEY` 的哈希或 trace ID 命名。 |
| `GOBUILDD_TRACE_RUSAGE` | Flag | 未设置 | 除空值、`0` 和 `false` 外的任意值会把子进程的资源用量加到 [toolexec span](tracing.md#toolexec-span) 和 `trace exec` 的 span 上：`gobuildd.cpu.user` 和 `gobuildd.cpu.system`（CPU 秒数，浮点数）以及 `gobuildd.memory.peak`（峰值常驻内存字节数，整数：Linux 和 macOS 上取自 `Maxrss`，Windows 上为峰值工作集；无法获取时省略）。默认关闭。 |
| `GOBUILDD_TRACE_FILE` | Path | 未设置 | 导出到此文件，每次导出追加一个 OTLP JSON 文档。 |
| `OTEL_EXPORTER_OTLP_ENDPOINT`、`OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`、`..._HEADERS`、`..._TIMEOUT`、`..._COMPRESSION` | String | 未设置 | 以 JSON 导出到 OTLP/HTTP 端点。`OTEL_EXPORTER_OTLP_[TRACES_]COMPRESSION` 取 `gzip` 或 `none`（默认）。不支持 gRPC。 |
| `GOBUILDD_TRACE_EXPORT_BATCH`、`GOBUILDD_TRACE_EXPORT_CONCURRENCY` | Integer | `512`, `4` | 每个导出请求最多的 span 数（默认 512）和同时进行的最多请求数（默认 4）。 |
| `GOBUILDD_TRACE_URL_TEMPLATE` | String | 未设置 | 导出后打印的 trace URL，其中 `{trace_id}` 被替换。 |

`GOBUILDD_TRACE_SKIP` 和 `GOBUILDD_SERVER_TRACE_SKIP` 的用法见[追踪过滤](tracing.md)。

## 安装选项

| 变量 | 类型 | 默认值 | 作用 |
| --- | --- | --- | --- |
| `SERVER` | Flag | 未设置 | 设为 `1` 时改为安装 `gobuildd-server` |
| `VERSION` | String | latest | 要安装的版本，例如 `v0.15.3` |
| `INSTALL_DIR` | Path | Linux/macOS 为 `/usr/local/bin`，Windows 为 `%LOCALAPPDATA%\Programs\gobuildd\bin` | 安装目录（Linux/macOS 需要时使用 `sudo`） |
| `NO_MODIFY_PATH` | Flag | 未设置 | Windows 上设为 `1` 可跳过 PATH 更新。 |
| `GITHUB_URL` | URL | `https://github.com/yanang007/gobuildd` | 下载基础地址，例如内网镜像 |

::: code-group

```sh [Linux / macOS]
export VERSION=v0.15.3
export INSTALL_DIR="$HOME/.local/bin"
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
unset VERSION INSTALL_DIR
```

```powershell [Windows]
$env:VERSION = 'v0.15.3'
$env:INSTALL_DIR = Join-Path $HOME '.local/bin'
iwr -UseBasicParsing https://github.com/yanang007/gobuildd/releases/latest/download/install.ps1 | iex
$env:VERSION = $null
$env:INSTALL_DIR = $null
```

:::
