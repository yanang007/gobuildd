# GoBuild.d - Go Build Distributed

[English](README.md) | 简体中文

GoBuild.d（`gobuildd`）用于加速 CI 中的 Go 构建。名字里的 `d` 代表 distributed（分布式）：构建工作通过远程构建缓存在多台机器之间共享，选定的包还可以[远程编译分发](#远程编译分发)。

面向内网 CI 的自建 Go 构建缓存。两个二进制，以相同版本一起发布：

- `gobuildd` 是客户端。它的主要命令 `gobuildd prog` 是 [`GOCACHEPROG`](https://pkg.go.dev/cmd/go#hdr-Build_and_test_caching) 客户端。先查本地目录，再查 gobuildd 服务端。go 编译出的对象先写入本地，go 立即拿到结果，上传到服务端在后台进行。它还提供 [`gobuildd toolexec`](#toolexec-包装器) 和 [`gobuildd trace`](#构建追踪)。
- `gobuildd-server` 是 HTTP 缓存服务，以 go 原生 `GOCACHE` 格式读写一个目录。不带命令启动时即运行服务。

两个二进制都用 `help` 列出命令，用 `version` 打印版本。

服务端不需要外网，客户端安装完成后也不需要。

## 前提条件与跨机器命中

- 客户端需要 **Go 1.24 及以上**（`GOCACHEPROG` 从 Go 1.24 起正式可用）。
- **使用相同的 Go 版本。** go 用作缓存 key 的 action ID 包含 Go 版本、GOOS/GOARCH、构建参数和环境变量。只有这些一致时，各 runner 之间以及 runner 与服务端主机之间才能互相命中。
- **使用 `GOFLAGS=-trimpath`。** 不加 `-trimpath` 时，编译缓存的 key 包含包的源码目录，代码检出到不同目录就会 miss。标准库不受影响，依赖模块只有在模块缓存路径相同时才能命中。加上 `-trimpath` 后，key 中不再包含目录路径，同一模块在不同工作目录下的构建可以互相命中。
- **CI 环境使用 `GODEBUG=goindex=0`。**[^goindex] 包索引缓存用于在同一台机器上跳过未变化目录的重复解析，CI 每次重新检出代码，这部分缓存几乎不会命中。关闭后不影响构建结果，编译好的包仍然来自缓存，同时省去每个索引向服务端的一次查询。
- **使用固定的 `-o` 路径。** go 会把 `-o` 输出路径哈希进一个 action ID，所以 `go build -o /tmp/job-1234/app` 和 `go build -o /tmp/job-5678/app` 在这一步会 miss。请使用稳定的路径，例如相对检出目录的 `-o bin/app`。

[^goindex]: `goindex` 是未公开文档的设置：源码以 `godebug.New("#goindex")` 声明（[go1.25.7](https://github.com/golang/go/blob/go1.25.7/src/cmd/go/internal/modindex/read.go#L37)），`#` 前缀表示该设置未公开。Go 维护者在 golang/go#69179 中[表示](https://github.com/golang/go/issues/69179#issuecomment-2361218222)关闭索引不应导致正确性问题。详见 `docs/research/go-cache-entry-kinds.md`。

## 客户端

### 安装

在 Linux 或 macOS 上执行

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | sh
```

在 Windows 上使用 Windows PowerShell 5.1 或 PowerShell 7 执行

```powershell
Invoke-RestMethod https://github.com/yanang007/gobuildd/releases/latest/download/install.ps1 | Invoke-Expression
```

两个脚本都会为当前系统和架构（amd64 或 arm64）选择压缩包，按同一 release 的 `checksums.txt` 校验 SHA-256，再安装 `gobuildd`。安装后会显示版本、文件的绝对路径和可在当前终端执行的 `GOCACHEPROG` 与 `GOFLAGS` 配置命令。脚本不会修改 Go 配置。如果已有 `GOFLAGS`，请先合并所需的参数。

| 变量          | 默认值                                  | 含义                                   |
| ------------- | --------------------------------------- | -------------------------------------- |
| `SERVER`      | 未设置                                  | 设为 `1` 时改为安装 `gobuildd-server`  |
| `VERSION`     | latest                                  | 要安装的版本，例如 `v1.2.3`            |
| `INSTALL_DIR` | Linux/macOS 为 `/usr/local/bin`，Windows 为 `%LOCALAPPDATA%\Programs\gobuildd\bin` | 安装目录（Linux/macOS 需要时使用 `sudo`） |
| `NO_MODIFY_PATH` | 未设置 | Windows 上设为 `1` 可跳过 PATH 更新。 |
| `GITHUB_URL`  | `https://github.com/yanang007/gobuildd` | 下载基础地址，例如内网镜像             |

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh \
  | VERSION=v1.2.3 INSTALL_DIR="$HOME/.local/bin" sh
```

Windows 默认安装无需管理员权限。脚本会把安装目录加入当前用户和当前 PowerShell 会话的 `PATH`，重复安装不会重复添加。指定 `INSTALL_DIR` 或设置 `NO_MODIFY_PATH=1` 时，脚本保留原有 `PATH`。

在 Windows 上按默认方式安装 v0.12.0 或更高版本的客户端时，脚本通常会打印以下命令。

```powershell
$env:GOCACHEPROG="gobuildd prog"
$env:GOFLAGS="-trimpath -toolexec=$env:LOCALAPPDATA\Programs\gobuildd\bin\gobuildd-mock\compile.exe"
```

请以安装脚本实际打印的命令为准。如果通过 `PATH` 找不到 `gobuildd` 或找到的是其他版本，脚本会在 `GOCACHEPROG` 中使用本次安装的完整路径。安装目录为自定义路径或包含空格时，脚本也会相应调整 `GOFLAGS`。

### 使用

```sh
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_URL=http://cache.intranet:8080
export GOBUILDD_TOKEN=...          # 服务端要求 token 时设置
export GOFLAGS=-trimpath
export GODEBUG="${GODEBUG:+$GODEBUG,}goindex=0"   # CI 中建议设置，见上文

go build -o bin/app ./cmd/app     # 构建命令不用改
```

每个 go 命令结束时，`gobuildd prog` 会向 stderr 输出一行统计：

```
gobuildd: get=812 hit_local=3 hit_remote=790 miss=19 put=19 upload_ok=12 upload_fail=0 skip=7 rejected=0 drain=41ms upload_kinds(skipped/uploaded)=index:7/0,archive:0/6,empty:0/6
```

`skip` 统计因类型而只保存在本地、没有上传的对象（见[缓存条目类型](#缓存条目类型)），`rejected` 是其中被服务端拒绝的部分。

`upload_kinds(skipped/uploaded)=` 按类型拆分上传情况，格式为 `<类型>:<skipped>/<uploaded>`，字段名本身写明了顺序。示例中 7 个索引只保存在本地，6 个 archive 和 6 个空对象已上传。

- `skipped`：该类型中没有上传的对象数，原因是 `GOBUILDD_SKIP_KINDS` 包含该类型，或服务端拒绝了它。各类型之和等于 `skip`。
- `uploaded`：该类型中上传成功的对象数。各类型之和等于 `upload_ok`。

上传失败的对象两边都不计入，只计入 `upload_fail`。没有跳过也没有上传的类型不列出；一个都没有时（例如未设置 `GOBUILDD_URL`）该字段为 `-`。

在全新的 runner 上，`hit_remote` 接近 `get` 说明缓存生效。如果各 runner 的 `miss` 都很高，通常是 Go 版本、构建参数、工作路径或 `-o` 路径不一致（见上文）。

### 私有模式（默认）

默认情况下，`gobuildd prog` 使用私有的本地缓存目录 `<用户缓存目录>/gobuildd`，不存在时自动创建。全新机器上无需任何准备。

| 变量                     | 默认值                      | 含义 |
| ------------------------ | --------------------------- | ---- |
| `GOBUILDD_DIR`           | `<用户缓存目录>/gobuildd`   | 本地缓存目录，不存在时自动创建。Linux 上 `<用户缓存目录>` 是 `$XDG_CACHE_HOME` 或 `~/.cache`。 |
| `GOBUILDD_URL`           | 未设置                      | 服务端地址。未设置时只使用本地磁盘。 |
| `GOBUILDD_TOKEN`         | 未设置                      | 共享 token，以 `Authorization: Bearer <token>` 发送。 |
| `GOBUILDD_NODE_TAG`      | 未设置                      | 本节点或仓库的名称，如 `ci-linux/backend`，以 `Gobuildd-Node-Tag` 请求头发送。服务端将其记录为指标的 `node_tag` 标签，并写入错误日志。只允许字母、数字、`.`、`_`、`-` 和 `/`，最长 128 字节。其他值属于配置错误，报错时指明该变量：`gobuildd prog` 启动即退出，`gobuildd trace` 命令以 2 退出，开启追踪或 dispatch 时 `gobuildd toolexec` 不运行工具并以 2 退出。 |
| `GOBUILDD_TIMEOUT`       | `2s`                        | 远端 get 超时：等待服务端响应头的时间。读取响应体另有上限（30s）。 |
| `GOBUILDD_DRAIN_TIMEOUT` | `60s`                       | go 命令结束时，等待未完成上传的时间。 |
| `GOBUILDD_QUIET`         | 未设置                      | 设为 `1` 时不输出统计行。 |
| `GOBUILDD_WRITE_BUFFER_BYTES` | `16777216` | 每个并发 GOCACHEPROG put 的写缓冲上限（16 MiB）。解码器先合并 Base64 解码后的小块数据，再写文件并计算 SHA-256。缓冲区大小不超过解码后的对象大小。大小不超过 1 KiB 的对象直接写入。设为 `0` 关闭写缓冲。 |
| `GOBUILDD_SKIP_KINDS`    | `index`                     | 只保存在本地、不上传的条目类型（见[缓存条目类型](#缓存条目类型)）。 |
| `GOBUILDD_SKIP_COMMANDS` | 见下文                      | 逗号分隔的 RE2 正则，与父进程命令行匹配。命中时绕过远端后端（本地磁盘照常工作）。`!` 前缀为负向规则；第一条命中的规则决定结果。`none` 关闭。默认值 `!^go list .*-(export\|compiled)(=true)?( \|$),^go list( \|$)`：跳过普通 `go list`，但放行 `go list -export` 和 `-compiled`。详见 [ADR 0009](docs/adr/0009-skip-remote-by-parent-command.md)。 |
| `GOBUILDD_UPLOAD_BATCH_ITEMS`  | `256`      | 一次上传请求最多包含的对象数。 |
| `GOBUILDD_UPLOAD_BATCH_BYTES`  | `16777216`  | 一次上传请求最多包含的内容字节数（16 MiB）。 |
| `GOBUILDD_UPLOAD_SMALL_MAX`    | `8388608`  | 不小于此字节数（8 MiB）的对象单独上传，不参与批量。 |
| `GOBUILDD_UPLOAD_BATCH_DELAY`  | `10ms`     | 对象等待所在批次凑满的最长时间，超时后该批次直接发送。 |
| `GOBUILDD_UPLOAD_CONCURRENCY`  | `4`        | 同时进行的上传请求数。 |
| `GOBUILDD_UPLOAD_BUFFER_BYTES` | `67108864` | 等待上传的字节数（64 MiB）超过此值时，go 的 put 会阻塞，直到上传跟上。 |
| `GOBUILDD_UPLOAD_TIMEOUT`      | `30s`      | 每批上传的总超时，包含引用检查和正文上传。 |

### 共享模式

设置 `GOBUILDD_SHARE=1`，把本机自己的 `GOCACHE` 用作本地缓存目录。这样经由 `gobuildd prog` 的构建和本机上普通的 `go` 构建共享同一份缓存，谁都不必重复对方做过的工作。

缓存目录按以下顺序确定：

1. `GOBUILDD_DIR`（如果设置了）。
2. `go env GOCACHE`，它也会遵循 `go env -w` 的设置。
3. 如果 `go` 命令不存在或执行失败，按 go 自己的规则：`$GOCACHE`，否则 `<用户缓存目录>/go-build`。gobuildd 会在日志中说明发生了回退。

该目录必须已经是一个 GOCACHE：目录中没有 go 初始化缓存目录时写入的 `README` 文件时，gobuildd 拒绝启动。初始化一个新目录：

```sh
GOCACHE=/path/to/cache go build std
```

然后设置 `GOBUILDD_DIR=/path/to/cache` 和 `GOBUILDD_SHARE=1`。

`gobuildd prog` 作为 go 的 `GOCACHEPROG` 运行时，新目录不需要这一步：go 在启动 `GOCACHEPROG` 之前就会创建自己的 `GOCACHE` 并写入 `README`（见 `cmd/go/internal/cache/default.go` 中的 `initDefaultCache`）。gobuildd 自己从不写这个 `README`。

共享模式下 `GOCACHE=off` 会报错。

| 变量             | 默认值                 | 含义 |
| ---------------- | ---------------------- | ---- |
| `GOBUILDD_SHARE` | 未设置                 | 设为 `1` 时启用共享模式。 |
| `GOBUILDD_DIR`   | `go env GOCACHE` 的结果 | 覆盖确定出的主机 GOCACHE。 |

其他客户端变量（`GOBUILDD_URL`、`GOBUILDD_TOKEN` 等）在两种模式下都适用。

请先升级服务端。仍使用旧版 4 MiB 批次上限的服务端可能对更大的多对象批次返回 HTTP 413。

对于每个正在处理的 put，prog 保留 Base64 文本（约为对象大小的 4/3），在写入本地文件时逐步解码。上传缓冲区限制的是落盘后排队的文件大小，无法限制这部分内存。

时长可以写成 Go duration（`500ms`、`1m`）或纯秒数（`1.5`）。数量和字节数写成正整数（`4194304`，不能写 `4MiB`）。取值无效或不为正数时，`gobuildd` 启动即报错退出，不会回退到默认值。

### 服务端变慢或宕机时的行为

- **查询：** 远端 get 失败，或在 `GOBUILDD_TIMEOUT` 内没有开始响应，按 miss 处理，由 go 自己编译。连续 3 次远端失败后，本次 go 命令的剩余时间里客户端不再访问服务端。下一个 go 命令会启动新的客户端，重新尝试。
- **校验：** 下载内容按 sha256 output ID 校验，损坏的对象按 miss 处理。
- **上传：** go 编译出的对象先写入本地目录，go 立即继续。上传在后台批量进行，让一次构建的大量小对象只占用少量请求：批次中的对象达到 `GOBUILDD_UPLOAD_BATCH_ITEMS` 个或 `GOBUILDD_UPLOAD_BATCH_BYTES` 字节，或第一个对象入队已过 `GOBUILDD_UPLOAD_BATCH_DELAY` 时发送；不小于 `GOBUILDD_UPLOAD_SMALL_MAX` 字节的对象单独发送。最多同时 `GOBUILDD_UPLOAD_CONCURRENCY`（4）个批次，每批限时 `GOBUILDD_UPLOAD_TIMEOUT`（30s）。等待上传的数据超过 `GOBUILDD_UPLOAD_BUFFER_BYTES` 时，go 的下一个 put 等待腾出空间。上传失败计入 `upload_fail`，不会导致构建失败。
- **被拒绝的类型：** 服务端不接受某个类型时，对该对象返回 `skipped`。客户端将其计入 `skip` 和 `rejected`，不计入 `upload_fail`，也不会因此熔断，并在本次 go 命令的剩余时间里不再上传该类型。
- **go 命令结束：** 客户端最多等待 `GOBUILDD_DRAIN_TIMEOUT`（60s）让未完成的上传结束（统计行中的 `drain=`），超时后丢弃剩余上传。

## 服务端

用 `gobuildd-server --env-file PATH` 或 `GOBUILDD_ENV_FILE` 指定配置文件，命令行优先。两者均未设置时，前台进程先在用户配置目录（Linux 的 `$XDG_CONFIG_HOME` 或 `~/.config`、macOS 的 `~/Library/Application Support`、Windows 的 `%AppData%`）查找 `gobuildd/server.env`，再查找系统配置目录（`/etc`、`/Library/Application Support`、`%ProgramData%`）。日志会输出绝对路径。指定文件缺失或默认位置都没有文件时，在指定位置或用户目录按前台默认值（`:8080`）初始化。创建失败时警告并继续运行。已有文件不可读或格式错误时停止启动。

进程环境变量优先于 dotenv 文件，文件优先于内置默认值。只使用可信文件，文件也能设置 Go 和 OpenTelemetry 变量。包含美元符号的字面量、Windows 路径和正则表达式请用单引号，例如 `GOBUILDD_TOKEN='a$b'`。共享模板中不要写入密钥。修改后重启生效。客户端不读取这个文件。

### Windows 服务

在管理员 PowerShell 中设置 `$env:SERVER = '1'` 和 `$env:INSTALL_DIR = Join-Path $env:ProgramFiles 'gobuildd'` 后运行安装脚本。确保只有管理员能写入安装目录。自定义目录不会自动加入 PATH，请使用完整路径。

```powershell
$server = Join-Path $env:INSTALL_DIR 'gobuildd-server.exe'
& $server service install --start
& $server service status
Get-WinEvent -ProviderName gobuildd-server -MaxEvents 10
```

默认账号为 LocalService。已有服务账号可通过 `--user DOMAIN\name` 指定，如需密码，仅向安装进程传入 `GOBUILDD_SERVICE_PASSWORD`，不要写入 server.env。配置、缓存和临时目录位于 `%ProgramData%\gobuildd`。已有配置请确保只有服务账号和管理员可读。升级时先停止服务，替换可执行文件后重新启动。

### macOS 服务

以登录用户身份执行 `gobuildd-server service install --user-service --start` 注册 LaunchAgent，日志位于 `~/Library/Logs/gobuildd-server.{out,err}.log`。用 `sudo gobuildd-server service install --user builder --start` 注册开机启动的 LaunchDaemon，日志写入 `/var/log`，配置和缓存分别位于 `/Library/Application Support/gobuildd` 和 `/Library/Caches/gobuildd`。指定已有账号，后续命令保持相同作用域。

### 服务管理

先把二进制安装到管理员控制的固定目录。在使用 systemd 的 Linux 上，以下命令二选一。把 `builder` 换成已有账号。

```sh
sudo gobuildd-server service install --user builder --start
gobuildd-server service install --user-service --start
```

系统服务开机启动，用户服务随该用户的 systemd 管理器启动。管理用户服务时每条命令都加 `--user-service`。省略 `--start` 时只注册。系统配置文件为 `/etc/gobuildd/server.env`，私有缓存为 `/var/cache/gobuildd/cache`。用户服务使用用户的配置和缓存目录。用 `journalctl -u gobuildd-server` 查看日志，用户服务再加 `--user`。

安装时记录当前可执行文件和配置文件的绝对路径。可用 `service install --env-file PATH` 或 `GOBUILDD_ENV_FILE` 选择可信配置。新建服务配置默认监听 `127.0.0.1:8080`，使用私有缓存，关闭远程执行。已有配置保留原设置，包括监听所有网卡的地址。开放远程访问前请检查权限并配置认证。服务账号必须能读配置、写缓存。共享已初始化的 GOCACHE 时请以缓存所有者身份运行，删除私有缓存路径设置或将它指向该 GOCACHE。

使用 `gobuildd-server service status`（运行时退出码为 0）、`start`、`stop`、`restart` 或 `uninstall` 管理服务。用 `/healthz` 单独检查 HTTP 是否就绪。升级时先停止，原地替换程序再启动。重复安装保留原路径和账号。Linux 上如果禁用了自动启动，重复安装会重新启用。更改账号或路径前先卸载。卸载保留程序、配置和数据。

### 安装

在 Linux 或 macOS 上，用同一脚本安装独立的 `gobuildd-server` 二进制。

```sh
curl -fsSL https://github.com/yanang007/gobuildd/releases/latest/download/install.sh | SERVER=1 sh
```

或者运行 [Docker 镜像](#用-docker-运行)。

### 私有模式

默认情况下，`gobuildd-server` 使用私有目录，不存在时自动创建，不做其他检查。

```sh
gobuildd-server
# 默认使用 <用户缓存目录>/gobuildd

GOBUILDD_DIR=/var/cache/gobuildd gobuildd-server
```

此模式下，服务的目录与主机的 GOCACHE 相互独立。CI runner 之间仍可通过服务端互相命中，但不会与主机自己的 go 构建共享。

### 共享模式

设置 `GOBUILDD_SHARE=1`，让服务端使用主机自己的 GOCACHE，这样 CI 能命中主机构建过的内容，反之亦然。

该目录必须已经是一个 GOCACHE。需要时先初始化一次：

```sh
GOCACHE=/path/to/cache go build std
```

然后启动服务端：

```sh
GOBUILDD_SHARE=1 GOBUILDD_DIR=/path/to/cache gobuildd-server
# 或者使用主机默认的 GOCACHE：
GOBUILDD_SHARE=1 gobuildd-server
```

请以拥有该 GOCACHE 的用户身份运行服务端，这样服务端写入的文件，主机上的 go 仍然可以读写。

### 用 Docker 运行

镜像为 `ghcr.io/yanang007/gobuildd-server`，基于 `gcr.io/distroless/static-debian12:nonroot`。镜像默认设置 `GOBUILDD_DIR=/cache` 和 `GOBUILDD_SHARE=1`，只需把主机的 GOCACHE 挂载到 `/cache` 即可。

以拥有该 GOCACHE 的主机用户身份运行：

```sh
docker run -d --name gobuildd --restart unless-stopped \
  --user "$(id -u):$(id -g)" \
  -v "$(go env GOCACHE)":/cache \
  -e GOBUILDD_TOKEN=... \
  -p 8080:8080 \
  ghcr.io/yanang007/gobuildd-server:latest
```

不加 `--user` 时，容器以 distroless 的 `nonroot` 用户（uid 65532）运行，通常无法写入挂载进来的 GOCACHE。

挂载的目录必须已经是一个 GOCACHE。如果是新缓存，先在主机上初始化：

```sh
go build std
```

### 服务端环境变量

| 变量                     | 默认值                                    | 含义 |
| ------------------------ | ----------------------------------------- | ---- |
| `GOBUILDD_SHARE`         | 未设置（Docker 镜像中为 `1`）             | 设为 `1` 时启用共享模式（见上文）。 |
| `GOBUILDD_DIR`           | `<用户缓存目录>/gobuildd`，共享模式下为 `go env GOCACHE`（Docker 镜像中为 `/cache`） | 缓存目录。 |
| `GOBUILDD_ADDR`          | `:8080`                                   | 监听地址。 |
| `GOBUILDD_TOKEN`         | 未设置                                    | 设置后，`/cache/*` 需要 `Authorization: Bearer <token>`。未设置时服务端输出警告，并接受匿名读写。 |
| `GOBUILDD_METRICS_PULL`  | 未设置                                    | 设为 `1` 时在 `/metrics` 提供 Prometheus 指标。 |
| `GOBUILDD_PUSHGATEWAY`   | 未设置                                    | Pushgateway 地址。设置后定期推送指标，退出时再推送一次。 |
| `GOBUILDD_PUSH_INTERVAL` | `15s`                                     | 推送间隔。 |
| `GOBUILDD_SKIP_KINDS`    | `index`                                   | 上传时拒绝的条目类型（见[缓存条目类型](#缓存条目类型)）。不影响 get。 |
| `GOBUILDD_UPLOAD_BATCH_ITEMS` | `256`                                | 一次上传请求最多接受的对象数，超过时返回 `413`。变量名和默认值与客户端相同。 |
| `GOBUILDD_UPLOAD_BATCH_BYTES` | `16777216`                            | 一次上传请求最多接受的内容字节数，超过时返回 `413`。只含一个对象的请求可以超过此值。 |
| `GOBUILDD_EXEC` 和 `GOBUILDD_EXEC_*` | 未设置                       | 远程编译分发使用的远程执行器；见[远程执行器](#远程执行器)。 |
| `OTEL_EXPORTER_OTLP_ENDPOINT` 及其他 `OTEL_*` | 未设置            | 通过 OTLP/HTTP 导出请求 span；见[服务端 span](#服务端-span)。 |
| `GOBUILDD_SERVER_TRACE_SKIP` | `cache`                               | 逗号分隔的不产生 span 的请求组：`cache`、`exec`，或 `none` 表示两者都追踪；见[服务端 span](#服务端-span)。 |

服务端不处理 TLS。需要加密传输时，请在前面加反向代理。

### 接口

- `PUT /cache/batch-ref`、`PUT /cache/batch` 和 `POST /cache/batch-get`：缓存接口（设置了 `GOBUILDD_TOKEN` 时需要 token）。每个请求都携带一批对象；格式见 `internal/wire` 和 `docs/adr/0005-batched-wire-and-client-upload-queue.md`。
  - `PUT /cache/batch-ref` 接收每批对象的 action ID、output ID、大小和类型组成的 JSON 数组。已有内容会直接建立 action 索引，服务端也可以拒收跳过的类型。只有 `need_body` 项才会上传正文。服务端没有此接口时，客户端按原流程上传整批。引用命中计为上传成功，传输的内容字节数为零。
  - `PUT /cache/batch` 的请求体是 `multipart/mixed`，每个对象一个 part，元数据放在 part 头 `Gobuildd-Action-Id`、`Gobuildd-Output-Id`、`Gobuildd-Size` 和可选的 `Gobuildd-Kind` 中。返回 `200` 和一个 JSON 数组，按顺序给出每个对象的结果：`stored`、`skipped`（类型被拒绝，类型名在 `kind` 中）、`corrupt`（内容与大小或 output ID 不符）、`rejected`（ID 格式错误）或 `error`（服务端写入失败，如磁盘满）。
  - `POST /cache/batch-get` 的请求体是十六进制 action ID 的 JSON 数组（最多 1024 个），返回 `200` 和 `multipart/mixed` 响应体：先是命中项的 JSON 清单，然后每个命中项一个 part。不在清单里的 ID 即为 miss。
  - 整个请求格式错误时返回 `400`，超过批次上限时返回 `413`。服务端按顺序处理各个 part，出错 part 之前的对象可能已经存储。客户端把 `413` 计为上传失败，但不会因此熔断，因为服务端本身正常；出现 `413` 说明客户端的批次上限大于服务端。
- `/exec/*`：远程执行器，`GOBUILDD_EXEC=1` 时提供（与 `/cache/*` 一样受 token 保护）：`POST /exec/missing`、`PUT` 和 `GET /exec/blob/{digest}`、`POST /exec/execute` 以及 `GET /exec/status`。上传 blob 时必须提供准确的 `Content-Length`，空输入也要写 `0`。服务端校验字节数和 SHA-256。JSON 消息格式见 `executor` 包和 ADR 0010。
- `GET /healthz`：存活检查，不需要 token。
- `GET /metrics`：`GOBUILDD_METRICS_PULL=1` 时提供 Prometheus 指标，不需要 token。

Go 接口 `cache.Backend` 只有两个批量方法。`Get` 按 action ID 或 output ID 查询，可选只返回元数据。`Put` 写入内容时可以带上 action ID，也可以单独将 action ID 关联到已有内容。HTTP 缓存协议不变。对于只按 output ID 读写内容的请求项，`cache/remote` 逐项返回 `cache.ErrUnsupported`。

### 指标

| 指标                                | 标签 |
| ----------------------------------- | ---- |
| `gobuildd_requests_total`           | 批次中每个对象计一次。`op`（`get`、`put`）；`result`：get 为 `hit`、`miss`，put 为各对象的结果 `stored`、`skipped`、`corrupt`、`rejected`、`error`；`kind` 为 put 对象的类型，get 及类型尚未确定时为空 |
| `gobuildd_bytes_total`              | 对象内容字节数；`direction`（get 命中为 `sent`，put 存储成功为 `received`） |
| `gobuildd_request_duration_seconds` | 每个 HTTP 请求计一次；`op` |
| `gobuildd_batch_size`               | 每个 HTTP 请求包含的对象数；`op`。在处理第一个对象之前就被拒绝的请求计为 0。 |
| `gobuildd_exec_actions_total`       | 每个执行的动作计一次。`tool`（`compile`）；`go_version`，如 `go1.25.12`，客户端的值格式错误时为 `invalid`；目标平台 `goos` 和 `goarch`；`result`：`ok` 或失败状态，如 `compile_error`、`no_toolchain`、`rejected_resources`、`queue_timeout`、`exec_failed` |
| `gobuildd_exec_duration_seconds`    | 动作各阶段的耗时；`tool`、`go_version`、`phase`：`queue`（等待资源）、`stage`（复制输入）、`run`（compile） |
| `gobuildd_exec_input_bytes_total`   | 每次读取的输入字节数只在实际来源 `source` 下统计一次，取值为 `gocache`（服务端缓存）或 `cas`（临时存储）。`upload` 单独统计客户端上传的字节数。检查输入是否存在和下载输出均不计入。 |
| `gobuildd_exec_resource_in_use`、`gobuildd_exec_resource_capacity` | 已占用和可用的抽象资源单位，每个 `dimension` 一个序列；没有 `node_tag` |
| `gobuildd_exec_queue_length`        | 等待资源的动作数；没有 `node_tag` |

除远程执行器的 gauge 外，所有指标都带有 `node_tag` 标签：取客户端的 `GOBUILDD_NODE_TAG`，客户端未设置时为空，请求头格式错误时为 `invalid`。每个不同的 tag 都会产生一组独立的时间序列，因此 tag 应取值有限，例如 runner 组或仓库名，不要用每个 job 的 ID。

pull 和 push 都未开启时，不收集任何指标。

## Toolexec 包装器

`gobuildd toolexec` 是一个 [`-toolexec`](https://pkg.go.dev/cmd/go#hdr-Build_flags) 包装器，构建追踪基于它实现。它运行 go 启动的每个工具（compile、link 等），参数、环境变量、输入、输出和退出码都保持不变，并原样转发每个工具的 `-V=full` 版本行，因此用与不用它的构建算出相同的 action ID，共用同一份缓存。gobuildd 不会替你设置 `GOFLAGS`，`gobuildd trace exec --go` 除外（见[构建追踪](#构建追踪)）：

```sh
export GOFLAGS="'-toolexec=gobuildd toolexec'"
# 路径中含空格时：
export GOFLAGS="'-toolexec=\"C:/Program Files/gobuildd/gobuildd.exe\" toolexec'"
```

go 会在空格处把 `GOFLAGS` 拆成多个 flag，除非 flag 被引号括起，所以整个 `-toolexec=...` 在变量值里需要再加一层引号。

`gobuildd toolexec` 收到 `@file` 参数时，会根据调用它的 Go 命令提供的 `GOVERSION` 解码响应文件。手动传入响应文件时，请将 `GOVERSION` 设为写入该文件的 Go 版本。版本缺失或无效时，包装器会在启动工具前以退出码 2 结束。直接传递参数时无需设置版本。

**Windows 包装器。** 从 v0.12.0 起，客户端可通过名为 `compile.exe` 的副本直接运行 `toolexec`。PowerShell 安装脚本会在安装或升级客户端时，将 `gobuildd.exe` 复制到安装目录下的 `gobuildd-mock\compile.exe`，并让 `-toolexec` 直接指向该副本。无需追加 `toolexec` 子命令，请勿将 `gobuildd-mock` 加入 `PATH`。Linux 和 macOS 直接使用 `gobuildd toolexec`。

**Windows 限制。** 设置 `-toolexec` 包装器后，只有当包装器程序名为 `compile`、`link`、`cgo`、`asm` 或 `cover` 时，go 才会用 `@` 响应文件传递过长的工具参数（[golang/go#70046](https://github.com/golang/go/issues/70046)）。因此自行在 `GOFLAGS` 中设置 `gobuildd toolexec` 时，编译命令行超过 Windows 32 KiB 上限的包会以 `The filename or extension is too long` 失败。这需要一个文件很多、路径又很长的包，例如位于超过 100 个字符的模块缓存路径下的大型生成 SDK 包（约 130 个文件）。请让 `GOMODCACHE` 和检出路径保持简短。`gobuildd trace exec --go` 不受此限制：由它自己添加 `-toolexec` 时（在所有操作系统上），它运行 gobuildd 可执行文件的一个名为 `compile`（Windows 上为 `compile.exe`）的别名，位于 `<用户缓存目录>/gobuildd/toolexec/<key>/` 下，`<key>` 随 gobuildd 可执行文件变化，因此 go 会使用响应文件。该别名直接运行 `toolexec`，第一个参数就是工具路径。`GOFLAGS` 中已有的 `-toolexec` 保持不变。无法创建该别名时，它打印一行提示并改为运行 gobuildd 本身。每次工具运行还会多花约 55 ms。见 `docs/research/toolexec-windows.md`。

未开启追踪、远程分发和串行编译时，包装器展开响应文件后直接运行工具，跳过工具调用解析。

### 限制本地编译并发

为降低内存峰值，可以把大包分组，让同一次 Go 命令中同组的包轮流编译。启用包装器后，在构建前设置以下变量。

```sh
export GOBUILDD_SERIAL_PACKAGES='!^example[.]com/a/small$,^example[.]com/(a|b)/,^example[.]com/(c|d)/'
export GOBUILDD_SERIAL_TIMEOUT=10m
```

用逗号分隔 RE2 规则，每条正向规则定义一个互斥组，第一条匹配的规则生效。上例中，`example.com` 下的 `a/foo` 和 `b/bar` 共用一把锁，`c` 和 `d` 下的包共用另一把锁，两组可以并行编译。第一条规则用 `!` 排除了 `example.com/a/small`。包路径与远程分发采用相同的匹配方式，会去掉 ` [p.test]` 后缀。未设置、为空、设为 `none` 或只有空格和逗号时关闭分组。

只有本地执行的 `compile` 受限，包括远程分发回退到本地的编译。每次 Go 命令都在自己的临时工作目录中使用独立的锁。等待中的包装器会占用 Go 的并行名额。开启追踪后，工具 span 的 `gobuildd.serial.wait_ms` 记录累计等待毫秒数，`compile started` 事件标记编译器进程的启动时间。等待超时后继续编译也会记录该事件。

`GOBUILDD_SERIAL_TIMEOUT` 为正时长，默认 `10m`。每次锁换手时，等待者重新计时。不保证先进先出，累计等待时间也没有上限。连续一个超时周期没有进展时，等待者直接无锁编译，因此多个包可能同时开始编译。互斥配置无效、无法识别工作目录或锁操作出错时，也会继续编译。有追踪会话时，警告写入会话的 `warnings.log`。

## 远程编译分发

`gobuildd toolexec` 可以把选定包的 `compile` 发送到一台更大机器上的远程执行器（remote executor），让少数大包不再把小型 CI runner 的内存耗尽。这是卸载，不是分布式编译：只有一个远程执行器 URL，没有调度器。分发出去的编译产物与本地编译逐字节相同，`-V=full` 原样转发，因此分发构建和本地构建共用同一份缓存。设计见 [ADR 0010](docs/adr/0010-remote-compile-dispatch.md)。

远程执行器内置在 `gobuildd-server` 中，只有设置 `GOBUILDD_EXEC=1` 时才开启。

### 客户端

```sh
export GOFLAGS="-trimpath '-toolexec=gobuildd toolexec'"
export GOBUILDD_DISPATCH_PACKAGES='^example\.com/big(_test)?$'
export GOBUILDD_EXEC_URL=http://exec.intranet:8080   # 默认取 GOBUILDD_URL
```

| 变量                         | 默认值           | 含义 |
| ---------------------------- | ---------------- | ---- |
| `GOBUILDD_DISPATCH_PACKAGES` | 空（关闭）       | 逗号分隔的 RE2 规则，与每次编译的导入路径匹配，语法与 `GOBUILDD_SKIP_COMMANDS` 相同：`!` 前缀表示反向规则，第一条匹配的规则生效，`none` 表示关闭。导入路径是去掉 ` [p.test]` 后缀的 `TOOLEXEC_IMPORTPATH`，因此 `^example\.com/big$` 匹配包本身及其内部测试编译，`^example\.com/big(_test)?$` 还匹配外部测试包，`example\.com/big\.test` 是测试主程序。为空、为 `none` 或只有逗号和空格时，toolexec 保持零开销的 exec 路径。开启 dispatch 时，无效的 dispatch 设置（例如错误的规则、`GOBUILDD_DISPATCH_TIMEOUT=bad` 或错误的 `GOBUILDD_NODE_TAG`）属于配置错误，报错时指明该变量：`gobuildd prog` 在启动时失败，`gobuildd toolexec` 不运行工具并以 2 退出，因此构建在第一个工具处停止，而不是全部改为本地编译。 |
| `GOBUILDD_EXEC_URL`          | `GOBUILDD_URL`   | 远程执行器的基础 URL。`GOBUILDD_TOKEN` 和 `GOBUILDD_NODE_TAG` 与缓存一样随请求发送。 |
| `GOBUILDD_DISPATCH_TIMEOUT`  | `10m`            | 一次远程编译的派发总超时。服务端等待资源的上限为该时长的 90%。 |
| `GOBUILDD_DISPATCH_QUEUE_TIMEOUT` | 空（关闭） | 可选的排队时长上限，例如 `500ms` 或 `2s`。服务端等待资源时取该配置与总超时 90% 中的较小值，分配资源后立即停止排队计时。 |
| `GOBUILDD_EXEC_DEBUG_RECORD` | 未设置           | exec 调试输出的目录。每个在远端运行过的动作都会连同全部输入 blob 和结果记录在这里，足以在一台空服务端上重放。记录出错时写入 trace 会话的 `warnings.log`。 |

**前提条件。** 客户端必须用 `-trimpath` 构建：没有它，产物会包含源文件的绝对路径，无法与本地构建一致，因此什么都不会分发。go 必须通过 `gobuildd toolexec`（`-toolexec`）运行工具。远程执行器上需要有一个 `compile -V=full` 与客户端完全相同的 Go 工具链，精确到补丁版本。

### 哪些情况会回退

任何失败都会改为本地编译，并且不会向工具的输出写入任何内容：go 会缓存一次编译的输出，并在每次缓存命中时重放（ADR 0006）。是否允许回退由远程执行器决定。编译错误从不回退：本地编译也会以同样方式失败，因此错误会像本地编译那样由 go 打印出来。无效的 dispatch 设置也不回退：它属于配置错误（见上文 `GOBUILDD_DISPATCH_PACKAGES`）。

| 原因 | 起因 |
| --- | --- |
| `no_toolchain:<version>` | 远程执行器没有与客户端 `-V=full` 相同的工具链。服务端会记录需要安装的版本，每个版本只记一次。 |
| `rejected_resources` | 该包的需求在某个维度上超过了远程执行器的容量。 |
| `queue_timeout` | 等待资源超时，服务端将任务移出队列，客户端回退到本地编译。 |
| `exec_failed` | compile 在远程执行器上被信号杀死（OOM、资源限制），或无法启动。 |
| `missing_inputs` | 再上传一次之后仍缺少输入。 |
| `internal_error` | 准备输入失败、磁盘已满或其他服务端错误。 |
| `network` | 无法连接远程执行器，远程执行器返回 5xx 或无法解析的内容，或超时已到。 |
| `no_trimpath`、`outside_trimpath` | 构建没有 `-trimpath`，或某个源文件不在任何 `-trimpath` 前缀之下。 |
| `unknown_flag:<flag>`、`unsupported_flag:<flag>`、`response_file` | 编译使用了 gobuildd 不认识或无法映射的参数。带新参数的新版 Go 会一直回退，直到 gobuildd 支持这些参数。`gobuildd toolexec` 会在制定编译分发计划前展开 `@` 响应文件，因此只有展开后仍留有 `@` 参数时才会出现 `response_file`，正常情况下不会发生。 |

被追踪的构建中（见[构建追踪](#构建追踪)），每个 compile span 都带有 `gobuildd.dispatch`：`remote`、`local`（未被选中）或 `fallback:<reason>`。`gobuildd prog` 的统计行末尾是该 go 命令的计数，例如：

```
gobuildd: get=812 ... upload_kinds(skipped/uploaded)=archive:0/6 dispatch=12 fallback=3(no_toolchain:go1.25.12)
```

有多个原因时按原因分别计数，次数多的在前：`fallback=5(no_toolchain:go1.25.12=3,exec_failed=2)`。只有设置了 `GOBUILDD_DISPATCH_PACKAGES` 时才会出现这些字段。

### 远程执行器

```sh
GOBUILDD_EXEC=1 \
GOBUILDD_EXEC_RESOURCES=cpu=32,mem=64 \
GOBUILDD_EXEC_DEMAND='^example\.com/big$=>cpu=8,mem=32;^example\.com/=>cpu=2,mem=4' \
gobuildd-server
```

内置执行器先按 SHA-256 在服务端缓存中查找输入，再查私有临时存储。设置 `GOBUILDD_SHARE=1` 时，服务端缓存就是宿主 GOCACHE。客户端只上传缺少的输入。上传的输入和编译器的原始输出都写入临时存储。通过 Go API 独立运行的执行器可以将所有内容存入同一个临时存储。

对于符合条件的纯 Go 包，执行器在 Go 提供 action ID 之前就按 output ID 将最终归档写入服务端缓存。如果任一端跳过 `archive`，或写入缓存失败，执行器会将原始内容保存在临时存储中。客户端把每个输出的 `queries` 参数拼到对应的下载 URL 上。通过引用下载归档时，服务端只在下载流中还原编译器原始的 build ID，客户端校验原始内容的摘要。

随后 Go 正常完成缓存写入。独立的 `/cache/batch-ref` 请求通过 output ID 将 Go 的 action ID 关联到同一份最终归档。只要目标缓存已有相同内容，即便 URL 不同，也只上传元数据。缺失的文件仍正常上传。

每次编译都在自己的目录中运行，使用输入的副本，环境中只有目标平台设置（`GOOS`、`GOARCH`、`GOAMD64`、`GOARM`、`GOEXPERIMENT` 等）。来自其他操作系统的分发在远程执行器上是交叉编译，因此任何客户端操作系统都可以使用任何服务端操作系统。

**资源。** 容量和需求是抽象的、没有单位的数值，维度由运维人员命名，因为一个包的编译需要多少内存只能凭经验得知，无法预先测量。只有当需求在每个维度上都能放进空闲资源时，编译才会开始；否则按先进先出的顺序等待，因此大的编译不会被排在后面的小编译饿死。超过容量的需求会被立即拒绝。客户端断开连接时（例如 job 被取消），编译会被杀死，资源被释放，目录被删除。

**工具链。** 服务端无法访问互联网，也不会下载任何东西。它对找到的每个 `compile` 运行 `-V=full`，并在 `listening on` 那一行之前记录这些工具链。同一版本在多处找到时，取排序最靠前的路径。

| 变量 | 默认值 | 含义 |
| --- | --- | --- |
| `GOBUILDD_EXEC` | 未设置 | 设为 `1` 时在 `/exec/` 下提供远程执行器，使用与缓存相同的 token 和节点标签。 |
| `GOBUILDD_EXEC_DIR` | 缓存目录旁的 `gobuildd-exec` | 临时存储（`cas/`）和动作目录（`actions/`，启动时清空）。 |
| `GOBUILDD_EXEC_CAS_BYTES` | `10737418240`（10 GiB） | 临时存储的容量软上限，按去重后的字节数计算。优先淘汰最近最少使用的 blob。即使刚写入的 blob 本身就超过上限，也会保留。 |
| `GOBUILDD_EXEC_GOROOTS` | 空 | 逗号分隔的 GOROOT glob，用于查找工具链，例如 `/opt/go/*`。 |
| `GOBUILDD_EXEC_DEFAULT_GOROOTS` | `1` | 同时查找默认位置：mise 安装目录、`~/sdk/go*`、`GOMODCACHE` 中的 `GOTOOLCHAIN` 模块（`golang.org/toolchain@v0.0.1-go*`）和 `/usr/local/go`。设为 `0` 关闭。 |
| `GOBUILDD_EXEC_RESOURCES` | `cpu=<CPU 数>` | 容量：`name=n,…`。 |
| `GOBUILDD_EXEC_DEMAND` | 空 | 把导入路径映射到需求的规则，`regex=>name=n,…;regex=>…`。模式使用共享的规则语法，第一条匹配的规则生效；`none` 表示没有规则。模式中的 `,` 或 `;` 写作 `\x2c` 或 `\x3b`。 |
| `GOBUILDD_EXEC_DEFAULT_DEMAND` | 每个维度一个单位 | 没有规则匹配的包的需求。每个需求只能使用容量中已有的维度。 |

`GET /exec/status` 返回容量、正在使用的资源、队列长度和动作目录数。

### 容器中的工具链

镜像中没有 Go。用下面两种方式之一为它提供工具链，并把 `GOBUILDD_EXEC_GOROOTS` 设为它们的 GOROOT。远程执行器只需要每个工具链的 `pkg/tool` 目录。

多阶段镜像，从官方 `golang` 镜像复制：

```dockerfile
FROM golang:1.25.12 AS go1.25.12
FROM golang:1.26.0 AS go1.26.0

FROM ghcr.io/yanang007/gobuildd-server:latest
COPY --from=go1.25.12 /usr/local/go/pkg/tool /opt/go/1.25.12/pkg/tool
COPY --from=go1.26.0 /usr/local/go/pkg/tool /opt/go/1.26.0/pkg/tool
ENV GOBUILDD_EXEC=1 \
    GOBUILDD_EXEC_GOROOTS=/opt/go/*
```

或者一个持久卷存放各个工具链目录，从同样的镜像填充一次：

```sh
docker volume create go-toolchains
for v in 1.25.12 1.26.0; do
  docker run --rm -v go-toolchains:/opt/go golang:$v \
    sh -c "mkdir -p /opt/go/$v/pkg && cp -r /usr/local/go/pkg/tool /opt/go/$v/pkg/"
done
docker run -d --name gobuildd --restart unless-stopped \
  --user "$(id -u):$(id -g)" \
  -v "$(go env GOCACHE)":/cache \
  -v go-toolchains:/opt/go:ro \
  -v /srv/gobuildd-exec:/exec \
  -e GOBUILDD_EXEC=1 -e GOBUILDD_EXEC_GOROOTS='/opt/go/*' -e GOBUILDD_EXEC_DIR=/exec \
  -e GOBUILDD_TOKEN=... \
  -p 8080:8080 \
  ghcr.io/yanang007/gobuildd-server:latest
```

在镜像中，`GOBUILDD_EXEC_DIR` 的默认值会是 `/gobuildd-exec`，服务端无法写入，因此要挂载一个属于 `--user` 的目录，并把 `GOBUILDD_EXEC_DIR` 指向它。运行多阶段镜像时也需要同样的 `-v` 和 `-e GOBUILDD_EXEC_DIR`。

## 构建追踪

`gobuildd trace` 在 CI 脚本中记录 span，并导出到 OpenTelemetry 后端。当前 span 就是标准的 `TRACEPARENT`（及 `TRACESTATE`）环境变量，因此每个 shell 或每个 `&` 后台任务各有自己的当前 span；CI 系统设置的 `TRACEPARENT` 会成为父 span：

```sh
export OTEL_EXPORTER_OTLP_ENDPOINT=http://collector:4318   # 或 GOBUILDD_TRACE_FILE=trace.jsonl
export TRACEPARENT=$(gobuildd trace begin -n build -a repo=gobuildd)
export TRACEPARENT=$(gobuildd trace begin -n test)
go test ./...
export TRACEPARENT=$(gobuildd trace end)                    # 回到 "build"
export TRACEPARENT=$(gobuildd trace end --export)           # 回到 CI 的 span，或为空
```

要得到一次构建的第一份追踪，`gobuildd trace exec --go` 会把一切都设好，由 sh 或 make 运行的构建也一样：

```sh
gobuildd trace exec --go -n build -- go build ./...    # 写入 gobuildd-trace.jsonl
gobuildd trace exec --go -n build -- make all
```

完整的 CI 脚本及真实输出（单任务和多任务）见[示例](docs/zh-CN/examples/README.md)。

| 命令 | 作用 |
| ---- | ---- |
| `trace begin [-n name] [-s service] [-k kind] [-a k=v]... [--key K] [--start T] [--no-record]` | 在当前 span 下开启一个子 span（没有当前 span 时开启新的根 span），并打印它的 traceparent。`-k` 设置 span kind：`internal`（默认）、`server`、`client`、`producer` 或 `consumer`。`--key K` 仅对本次 begin 替代 `GOBUILDD_TRACE_KEY`（span ID、没有父 span 时的 trace ID 以及会话目录都由 K 派生）。`--start T` 设置开始时间，格式为 RFC 3339 或 Unix 秒。`--no-record` 只打印 traceparent，不写入任何内容。 |
| `trace end [-a k=v]... [--exit-code N] [--status ok|error] [-m message] [--export]` | 关闭当前 span，打印其父 span 的 traceparent，在根 span 处为空。`--exit-code N` 设置属性 `process.exit.code`，N 非 0 时状态为错误，与 `trace exec` 相同；`--status` 直接设置状态（覆盖 `--exit-code`），`-m` 设置状态消息。`--export` 同时导出该会话。 |
| `trace set -a k=v...` | 给当前 span 添加属性，该 span 必须处于打开状态（由 `trace begin` 或 `trace exec` 开启）。每次调用在 span 旁写入自己的文件，因此并发调用是安全的；属性在 span 结束或被导出时合并，后面的调用覆盖前面的，`trace end -a` 覆盖两者。不打印任何内容。 |
| `trace export [--all]` | 导出当前会话；加 `--all` 时导出基目录下的所有会话。仍未关闭的 span 在此时以错误状态关闭。 |
| `trace exec [--go] [--preset name[,name]]... [-n name] [-s service] [-k kind] [-a k=v]... -- cmd [args...]` | 在当前 span 的子 span 中运行 `cmd`（`-n` 默认为 `cmd`，`-k` 与 `begin` 相同），并把 `TRACEPARENT` 设为该子 span；结束后关闭 span，带属性 `process.exit.code`，退出码非 0 时状态为错误。该 span 是最外层时导出会话，因此嵌套的 `trace exec` 以及 `begin`/`end` 内部的 `trace exec` 只在最外层导出一次。以 `cmd` 的退出码退出（找不到命令时为 127，命令不可执行时为 126，因其他原因无法启动时为 1，被信号 n 杀死时为 128+n）；中断和终止信号会转发给 `cmd`，span 仍会关闭并导出。 `--preset`（可重复，可用逗号分隔）还会把预设写入 `cmd` 的环境，因此 `cmd` 经由 sh、make 或其他工具启动的每个 go 命令都会继承；`--go` 是 `--preset go` 的简写。`go` 预设在变量不存在时设置 `GOBUILDD_TRACE`、`GOCACHEPROG`、`GOBUILDD_SHARE`（共享模式，设置了 `GOBUILDD_DIR` 时不设）、`GOBUILDD_TRACE_RUSAGE` 和 `GOBUILDD_TRACE_FILE=gobuildd-trace.jsonl`（没有导出器时），并向 `GOFLAGS` 追加 `-toolexec`（经由 gobuildd 的 `compile` 别名，见 [Toolexec 包装器](#toolexec-包装器)），用于缓存、工具和资源用量的 span。若某个工具为它的 go 覆盖了 `GOFLAGS` 或 `GOCACHEPROG`，就会丢失工具或缓存 span。不带预设时不设置其他变量。 |

当每个任务都从同一个 key（例如流水线 ID）派生流水线 span 时，多个任务组成的流水线就成为一个 trace。每个任务保留自己的 `GOBUILDD_TRACE_KEY`（例如任务 ID），因此它的 span 是流水线 span 的子 span，并有各自的 span ID：

```sh
# 第一个任务：开启流水线 span
export TRACEPARENT=$(gobuildd trace begin -n pipeline --key "$PIPELINE_ID" --start "$PIPELINE_CREATED_AT")
# 其他任务：只计算相同的 traceparent
export TRACEPARENT=$(gobuildd trace begin -n pipeline --key "$PIPELINE_ID" --no-record)
# 每个任务：自己的 span
GOBUILDD_TRACE_KEY=$JOB_ID gobuildd trace exec -n build -- go build ./...
# 最后一个任务：关闭并导出流水线 span
GOBUILDD_TRACE_KEY=$PIPELINE_ID gobuildd trace end --export
```

流水线 span 记录在 `--key` 的会话目录中，因此关闭它的任务要把 `GOBUILDD_TRACE_KEY` 设为流水线 key，并且必须与开启它的任务共用该目录（同一台机器，或把 `GOBUILDD_TRACE_BASE_DIR` 放在共享存储上）。

`begin` 和 `exec` 的 span 默认是 `internal`，可用 `-k` 改变；工具 span 和 `GOCACHEPROG` span 始终是 `internal`。

已结束的 span 以 OTLP JSON 文件写入追踪会话目录，在导出前一直保留，所以被杀掉的任务的 span 也能事后导出。导出时 span 按批发送，每批 `GOBUILDD_TRACE_EXPORT_BATCH` 个 span（默认 512），同时发送 `GOBUILDD_TRACE_EXPORT_CONCURRENCY` 批（默认 4），尽量以整个文件组批。一个文件的所有 span 都发送成功后才删除该文件，因此某批失败时只保留该批的文件，下次导出再发送它们。大于一批的文件会被拆分；若只发送了其中一部分，则整个文件保留，重试时已发送的 span 会再次发送（后端按 span ID 去重）。每次导出一个会话后，gobuildd 在 stderr 上为会话中的每个 trace 打印一行 `gobuildd trace: exported N spans of trace <trace_id>`（共享的 `GOBUILDD_TRACE_SESSION_DIR` 可能包含多个 trace）；设置了 `GOBUILDD_TRACE_URL_TEMPLATE`（例如 `https://jaeger.intra/trace/{trace_id}`）时，行尾打印该 URL 而不是 trace ID。

span 属性在 OTLP JSON 中带有类型。`process.exit.code`、`gobuildd.exit_code`、`gobuildd.size`（单位为字节）、`gobuildd.serial.wait_ms` 和 `gobuildd.batch_size` 是整数（`intValue`，按 OTLP JSON 对 64 位整数的写法为十进制字符串）。其余属性，包括来自 `-a` 和 `GOBUILDD_TRACE_ATTRS` 的属性，都是字符串（`stringValue`）。设置 `GOBUILDD_TRACE_RUSAGE` 时，`gobuildd.cpu.user` 和 `gobuildd.cpu.system` 是浮点数（`doubleValue`），`gobuildd.memory.peak` 是整数。

| 变量 | 含义 |
| ---- | ---- |
| `OTEL_SERVICE_NAME` | 新 span 的服务名；`-s` 覆盖它。 |
| `GOBUILDD_TRACE_ATTRS` | 新 span 的属性，格式 `k=v,...`；`-a` 追加或覆盖。 |
| `GOBUILDD_NODE_TAG` | 作为属性 `gobuildd.node_tag` 加到新 span 上。 |
| `GOBUILDD_TRACE_KEY` | 任意字符串，例如任务 ID。最外层 span 的 ID（以及没有传入 `TRACEPARENT` 时的 trace ID）由它派生，因此同一任务重跑时能找到自己的 span；它也决定会话目录名。内层 span 的 ID 是随机的。 |
| `GOBUILDD_TRACE_SESSION_DIR` | 原样使用的会话目录（非空时给出警告）。 |
| `GOBUILDD_TRACE_BASE_DIR` | 会话目录的上级目录（默认 `<tmp>/gobuildd-trace`），每个会话目录以 `GOBUILDD_TRACE_KEY` 的哈希或 trace ID 命名。 |
| `GOBUILDD_TRACE_RUSAGE` | 除空值、`0` 和 `false` 外的任意值会把子进程的资源用量加到 [toolexec span](#toolexec-span) 和 `trace exec` 的 span 上：`gobuildd.cpu.user` 和 `gobuildd.cpu.system`（CPU 秒数，浮点数）以及 `gobuildd.memory.peak`（峰值常驻内存字节数，整数：Linux 和 macOS 上取自 `Maxrss`，Windows 上为峰值工作集；无法获取时省略）。默认关闭。 |
| `GOBUILDD_TRACE_FILE` | 导出到此文件，每次导出追加一个 OTLP JSON 文档。 |
| `OTEL_EXPORTER_OTLP_ENDPOINT`、`OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`、`..._HEADERS`、`..._TIMEOUT`、`..._COMPRESSION` | 以 JSON 导出到 OTLP/HTTP 端点。`OTEL_EXPORTER_OTLP_[TRACES_]COMPRESSION` 取 `gzip` 或 `none`（默认）。不支持 gRPC。 |
| `GOBUILDD_TRACE_EXPORT_BATCH`、`GOBUILDD_TRACE_EXPORT_CONCURRENCY` | 每个导出请求最多的 span 数（默认 512）和同时进行的最多请求数（默认 4）。 |
| `GOBUILDD_TRACE_URL_TEMPLATE` | 导出后打印的 trace URL，其中 `{trace_id}` 被替换。 |

设置有效时，追踪从不阻塞或改变 go 自身的构建，即使所有追踪组件都失效（例如未来的 go 版本让解析失效）也是如此。无效的追踪设置（例如 `GOBUILDD_TRACE_EXPORT_BATCH=0` 或格式错误的 `GOBUILDD_TRACE_ATTRS`）属于配置错误：报错时给出变量及其值，并让读取它的命令停止，toolexec 和 prog 的情况见下文。追踪命令的误用（错误的 flag、未知的子命令）或无效的追踪设置会让追踪命令在执行任何操作之前以 2 退出。遇到运行时错误（`TRACEPARENT` 格式错误、目录不可写、收集器不可达）时，追踪命令在 stderr 打印警告并以 0 退出，`begin` 和 `end` 会原样打印 `TRACEPARENT`。`begin` 若发现同一 `GOBUILDD_TRACE_KEY` 的崩溃运行留下的自身 span 仍处于打开状态，会给出警告并重新开始该 span。参见 `docs/adr/0007-trace-context-in-traceparent-spans-in-a-spool.md`。

### toolexec span

设置 `GOBUILDD_TRACE`（任意非空值）后，[`gobuildd toolexec`](#toolexec-包装器) 会把每次工具运行作为一个 span 写入 trace 会话，作为当前 `TRACEPARENT` 的子 span，并使用上面的追踪变量。用一个 span 包住构建，工具 span 才有父 span 并随之导出：

```sh
export GOBUILDD_TRACE=1 GOFLAGS="'-toolexec=gobuildd toolexec'"
gobuildd trace exec -n build -- go build ./...   # 或 begin / go build / end --export
```

span 名为 `<tool> <package>`，例如 `compile example.com/p`；go 没有给出包（`TOOLEXEC_IMPORTPATH`）时只有 `<tool>`。它带有 `gobuildd.tool`、`gobuildd.package`、`gobuildd.action_id`（compile 和 link 的 `-buildid` 中的 action ID，与 `go` 打印的形式相同）、`gobuildd.output`，工具自行退出时还带有 `gobuildd.exit_code`（即其退出码）；退出码非 0 时 span 状态为 error。工具无法启动或被信号杀死时没有 `gobuildd.exit_code`：状态为 error，描述为启动错误，或该信号，运行另有错误（例如等待失败）时在下一行附上该错误。wrapper 会把相同的文字写入 stderr，关闭 tracing 时也会输出。例如，编译器收到 SIGKILL 时会输出 `signal: killed (compile [example.com/p])`，Go 未提供包路径时则输出 `signal: killed (compile)`。命中缓存的包不会运行 compile，因此没有 compile span。`-V=full` 版本探测不会被记录，没有 `TRACEPARENT` 时也不记录任何内容。分发到远程执行器的 compile 会在每个执行器请求上以 W3C `traceparent`（及 `tracestate`）请求头发送其工具 span；工具 span 被跳过时发送 `TRACEPARENT` 的 span。远程执行器上的 compile 同样经由该 wrapper 运行，因此其 span 是服务端 `POST /exec/execute` span 的子 span，名称和属性与客户端的工具 span 相同，测试变体（例如 `compile example.com/p [example.com/p.test]`）也是如此。

`GOBUILDD_TRACE_SKIP` 接受逗号分隔的跳过键列表，列出的不记录：`tool.compile`、`tool.asm`、`tool.link`、`tool.cgo`、`tool.vet`，其他工具为 `tool.other`，例如 `GOBUILDD_TRACE_SKIP=tool.vet,tool.other`。

运行时的追踪失败绝不会让工具失败，也绝不会写入工具的 stderr：go 会缓存 compile 和 link 的输出，并在每次命中缓存时重放。无效的追踪设置则不同：开启 `GOBUILDD_TRACE` 或 dispatch 时，`gobuildd toolexec` 不运行工具，在 stderr 上打印指明该变量的错误并以 2 退出，因此构建在第一个工具处停止。失败的工具不会被缓存，所以该错误不会被重放。格式错误的 `TRACEPARENT` 仍然只是警告。工具无法启动时，错误会写入 stderr，构建也会失败。

即使没有开启追踪，串行编译和远程分发也能记录警告。首次出现警告时，`toolexec` 依次尝试用 `GOBUILDD_TRACE_SESSION_DIR`、`GOBUILDD_TRACE_KEY` 和有效 `TRACEPARENT` 中的 trace ID 定位会话。它将 WARN 及以上级别的日志追加到会话目录中的 `warnings.log`（上限 64 KiB，之后追加一行 "further warnings dropped"）。无法定位会话或写入失败时，警告会被静默丢弃。使用相同的会话设置运行 `gobuildd trace export` 即可一次性打印并删除日志，即使没有 span 或 span 导出失败也一样。如果 `TRACEPARENT` 格式错误，导出命令仍会打印通过目录或会话键定位到的警告，并保留 span，直到你修正或取消设置该变量。

`prog` 和 `trace` 会将运行时警告写入 stderr。三个命令都使用 Go 的 `log/slog`，每条日志占一行，以命令名为前缀。在自定义包装器中使用 gobuildd 拦截器时，请在运行拦截器链之前设置默认日志处理器，避免诊断信息进入工具的 stdout 和 stderr。例如，使用公开的 [warnlog](warnlog) 包和会话目录 `dir` 调用 `slog.SetDefault(slog.New(warnlog.NewHandler(warnlog.New(dir), "mytool: ")))`。

### GOCACHEPROG span

设置了 `GOBUILDD_TRACE`（任意非空值）且环境中有 `TRACEPARENT` 时，`gobuildd prog` 会记录一个覆盖其整个生命周期的 `gocacheprog` span（`TRACEPARENT` 的子 span），并在其下为每次缓存操作记录一个 span。这些 span 在 close 时、上传排空之后写入追踪会话。缺少任一变量时，prog 不读取任何追踪设置，也不写入任何内容。每个发往缓存服务器的请求都以 W3C `traceparent`（及 `tracestate`）请求头带上所属的 span：远程 get 带其 `cache get` span，上传带其 `cache upload` span；该 span 被跳过时或其他请求带 `gocacheprog` span。未开启追踪时不发送任何追踪请求头。

| Span | 跳过键 | 属性 |
| ---- | ------ | ---- |
| `gocacheprog` | `cache.session` | 无 |
| `cache get` | `cache.get.hit`、`cache.get.miss` | `gobuildd.cache.result`（`hit` 或 `miss`）；命中时还有 `gobuildd.backend`（`local` 或 `remote`）和 `gobuildd.size` |
| `cache put` | `cache.put` | `gobuildd.kind`、`gobuildd.size`、`gobuildd.upload`（`queued`；因 `GOBUILDD_SKIP_KINDS` 或此前被拒而 `skipped`；没有服务端时为 `local_only`） |
| `cache upload` | `cache.upload` | 每个上传批次一个 span：`gobuildd.batch_size`，以及计数 `gobuildd.uploaded`、`gobuildd.skipped`（服务端拒绝该类型，在本次请求中或对象排队期间）和 `gobuildd.failed`（不为 0 时带 error 状态） |

`cache upload` span 对其批次中的每个对象，都有一个指向该对象 `cache put` span 的 span link，因此后端可以显示一个请求携带了哪些 put。排队期间类型被服务端拒绝的对象不会发送，但仍计入该批次，算作 skipped；只含这类对象的批次也有 span，只是没有发出请求。跳过 `cache.put` 时它没有 link。每个上传失败的对象是一个 `upload failed` span event，带有其 `gobuildd.action_id`、`gobuildd.kind`、`gobuildd.size` 和 `exception.message`。

session 没有远端后端时（`GOBUILDD_URL` 未设置，或命中了 `GOBUILDD_SKIP_COMMANDS` 规则），每个 `cache get` 和 `cache put` span 还会带有 `gobuildd.local_only`（bool，值为 `true`）。它是单独的标记：`gobuildd.cache.result` 和 `gobuildd.upload` 的含义不变。

除 `gocacheprog` 和 `cache upload` 外，每个 span 都带有 `gobuildd.action_id`，即 go 用作 compile `-buildid` 第一段的 20 字符形式，因此一次未命中与随后的 compile 拥有相同的值。`GOBUILDD_TRACE_SKIP` 接受逗号分隔的跳过键列表，列出的不记录，例如 `GOBUILDD_TRACE_SKIP=cache.get.hit,cache.upload`；默认全部记录。go 不会缓存 prog 的 stderr，因此运行时的追踪失败只会在那里打印警告：prog 对 go 的应答和统计行都不会改变。无效的追踪设置会让 prog 在启动时报错并指明该变量，与错误的 `GOBUILDD_DISPATCH_PACKAGES` 相同；格式错误的 `TRACEPARENT` 只是警告，此时 prog 不记录任何内容。

### 服务端 span

设置了 OTLP 端点（`OTEL_EXPORTER_OTLP_ENDPOINT` 或 `OTEL_EXPORTER_OTLP_TRACES_ENDPOINT`）时，`gobuildd-server` 为每个发往 `/cache/*` 和 `/exec/*`、且未被 `GOBUILDD_SERVER_TRACE_SKIP` 跳过的请求记录一个 span，并经由 batch 处理器以 OTLP/HTTP（protobuf）导出，因此导出从不拖慢请求。`GOBUILDD_SERVER_TRACE_SKIP` 接受逗号分隔的请求组列表，列出的请求组不产生 span：`cache` 表示所有 `/cache/` 请求，`exec` 表示所有 `/exec/` 请求。默认值为 `cache`，因此默认只追踪执行器请求；`none` 两者都追踪，且不能与其他键组合。空值保持默认值。未知的键，或 `none` 与其他键同时出现时，服务端在启动时报错并指明该变量。`/healthz` 和 `/metrics` 从不被追踪。span 是请求中 W3C `traceparent` 和 `tracestate` 请求头的子 span；客户端开启追踪时会发送这两个请求头（见 [GOCACHEPROG span](#gocacheprog-span) 和 [toolexec span](#toolexec-span)），所以它在构建的 trace 中出现在客户端的工具 span 之下，不再跳过 `cache` 时也出现在其 `cache get` 或 `cache upload` span 之下；没有这两个请求头的请求会开启新的 trace。被跳过的请求仍保留其请求头中的 trace，因此其日志行会给出该 trace。没有端点，或设置了 `OTEL_TRACES_EXPORTER=none` 时，不记录任何内容；`OTEL_TRACES_EXPORTER` 取 `otlp` 以外的其他值，或导出器设置无效时，服务端在启动时停止。收到 SIGINT 或 SIGTERM 时，服务端导出仍在队列中的 span，最多等待 5 秒。

span 的 kind 为 `server`，覆盖整个 HTTP 请求；没有按对象划分的子 span（按对象的结果见[指标](#指标)）。

span 以服务它的路由命名为 `{METHOD} {route}`：

| Span | 跳过键 |
| ---- | ------ |
| `POST /cache/batch-get` | `cache` |
| `PUT /cache/batch` | `cache` |
| `POST /exec/missing` | `exec` |
| `PUT /exec/blob/{digest}` | `exec` |
| `GET /exec/blob/{digest}` | `exec` |
| `POST /exec/execute` | `exec` |
| `GET /exec/status` | `exec` |

没有匹配到路由的请求只以其方法命名，例如 `GET`，且不带 `http.route`。span 由 OpenTelemetry `otelhttp` 中间件产生，带有其标准 HTTP 属性，例如 `http.request.method`，handler 发出响应时还有 `http.response.status_code`；匹配到路由时另加 `http.route`（路由的路径，例如 `/exec/blob/{digest}`），客户端设置了 `GOBUILDD_NODE_TAG` 时另加 `gobuildd.node_tag`。`5xx` 响应或 handler 中止时，span 状态为 error。服务端关于某个请求的日志行以 `(node_tag=... trace_id=...)` 结尾，各字段仅在存在时出现，被跳过的请求也是如此。

开启执行器时，`POST /exec/execute` span 有两个子 span。`admission` span 覆盖等待执行器资源的过程，其 `gobuildd.exec.result` 属性说明等待如何结束：动作被准入时为 `ok`，否则为动作结束时的状态，例如 `rejected_resources` 或 `queue_timeout`，此时 span 状态为 error。远程编译 span 由 `gobuildd toolexec` 所用的拦截器链记录，因此与客户端工具 span 同名，例如 `compile example.com/p`（测试变体保留其 ` [p.test]` 后缀），属性也相同（见 [toolexec span](#toolexec-span)），另加 `gobuildd.cpu.user`、`gobuildd.cpu.system` 和 `gobuildd.memory.peak`。其 `gobuildd.output` 相对于执行器编译所在的动作目录，因此与客户端的路径不同。

resource 的 `service.name` 为 `gobuildd-server`；`OTEL_SERVICE_NAME` 或 `OTEL_RESOURCE_ATTRIBUTES` 中的 `service.name` 会覆盖它。其余标准设置由 OpenTelemetry SDK 自行读取，其中包括 `OTEL_EXPORTER_OTLP_[TRACES_]HEADERS`、`..._TIMEOUT`、`..._COMPRESSION`、`OTEL_BSP_*` 批处理设置以及 `OTEL_TRACES_SAMPLER`。只有服务端链接 SDK；客户端不经由 SDK 记录 span（ADR 0007）。

## 缓存条目类型

gobuildd 根据上传对象的开头字节识别它是什么：

| 类型      | 含义 |
| --------- | ---- |
| `index`   | go 的包索引或模块索引，即源码目录的解析摘要。它的 key 包含绝对路径和文件修改时间，全新 checkout 后或在其他机器上几乎不会命中。 |
| `archive` | 编译好的包。 |
| `testlog` | 已缓存测试结果的输入日志。 |
| `empty`   | 大小为 0 的对象，主要是没有输出的编译 stdout。 |
| `other`   | 其他所有对象，例如测试输出、cgo 或 cover 生成的文件。 |

`GOBUILDD_SKIP_KINDS` 取逗号分隔的类型列表、`none` 或 `all`，在两端含义相同：客户端只在本地保存这些类型，服务端拒绝它们。默认值 `index` 让包索引不进入服务端：上传它们占用带宽，其他机器却用不上。它们在本地照常命中。服务端设为 `all` 时停止接受缓存上传。缓存读取和执行器输入上传不受影响。类型名无效时，`gobuildd` 启动即报错退出。

只有写入缓存时才会分类。`GOCACHEPROG` 的 get 请求只带 action ID。详见 `docs/adr/0004-entry-kinds-recognized-on-put-index-skipped-by-default.md` 和 `docs/research/go-cache-entry-kinds.md`。

### 按父进程命令跳过远端

`GOBUILDD_SKIP_COMMANDS` 解决 index 问题的另一半：get。普通 `go list` 查询的 index 条目其他机器用不上，但 kind 跳过拦不住这些查询，因为 get 只带 action ID。prog 在 session 启动时读取父进程的命令行并与规则匹配。命中时，该 session 的 get 和 put 都绕过远端后端；本地磁盘照常工作，所以同一台机器上反复执行 `go list` 仍然命中本地。

规则是逗号分隔的 RE2 正则，匹配对象是父进程命令拼成的一行：可执行文件的基本名，后跟其参数，用单个空格连接。Windows 上基本名会转为小写并去掉末尾的 `.exe`，所以为 `go` 写的规则也能匹配 `GO.EXE`。以 `!` 开头的规则是负向规则：命中但不跳过。第一条命中的规则决定结果，全部不命中则照常使用远端。`none` 关闭该功能；正则无效时 `gobuildd` 启动即报错退出，并指出出错的规则。

默认值为 `!^go list .*-(export|compiled)(=true)?( |$),^go list( |$)`。它跳过普通 `go list`（其条目不会在其他机器命中），但不跳过 `go list -export` 和 `go list -compiled`：这两种会真正编译包，产出其他机器可用的 archive 条目。`go/packages` 会显式传入 `-export=false` 和 `-compiled=false`，所以 gopls 和 staticcheck 的纯元数据加载仍走跳过路径。

限制：

- Linux、Windows、macOS 以外的平台读不到父进程，因此不会跳过任何命令。这些平台上设置 `GOCACHEPROG=` 即可完全关闭缓存程序。
- 读取父进程失败（进程已退出或权限不足）时静默降级为不跳过。开启 tracing 时，session span 会记录一条 `parentproc failed` 事件。
- 默认规则不匹配 `go -C dir list`，因为 `-C` 位于子命令之前。需要时请自行添加规则。
- 正则中不能写字面逗号（用 `\x2c` 代替），也不支持 `{}` 量词；以 `!` 开头的可执行文件名无法表达。
- 默认的排除规则覆盖 `-export`、`-export=true` 以及 `-compiled` 的同样写法，不覆盖 Go bool flag 的 `=1` 和 `=t` 写法。
- 参数本身含空格时，拼接后的行会产生歧义。

命中时，`gocacheprog` session span 上会设置 `gobuildd.skip_command`，值为命中规则的原文。详见 `docs/adr/0009-skip-remote-by-parent-command.md`。

推送使用替换语义，grouping key 为 `job="gobuildd"`、`instance="<hostname>"`。抓取 Pushgateway 时请设置 `honor_labels: true`，以保留这些标签：

```yaml
scrape_configs:
  - job_name: pushgateway
    honor_labels: true
    static_configs:
      - targets: ["pushgateway.intranet:9091"]
```

pull 和 push 可以同时开启，它们来自同一个 registry，上报相同的计数。此时 Prometheus 会把每条序列存两份：一份来自 `/metrics`（`job` 是你的抓取任务名，`instance` 是 `host:port`），一份来自 Pushgateway（`job="gobuildd"`、`instance="<hostname>"`）。跨两者求和会得到双倍数值。可以在看板和告警中只选一个来源并按 `job` 标签过滤，也可以在抓取时丢弃其中一份，即在不用的那个 job 上用 `metric_relabel_configs` 丢弃 `gobuildd_.*`。

## 清理

只有执行器的私有临时存储会按容量自动淘汰内容。每个执行器应使用独立的 `GOBUILDD_EXEC_DIR`。临时存储在 `cas/` 下采用 GOCACHE 的目录结构，重启时根据文件修改时间恢复访问顺序。

**从旧版平铺存储升级。** 旧版直接存放在 `GOBUILDD_EXEC_DIR/cas/` 下的文件不会自动迁移，也不计入 `GOBUILDD_EXEC_CAS_BYTES`。如需回收空间，请先停止服务端，仅删除该目录下文件名为 64 位十六进制数的旧文件。请保留所有子目录、服务端缓存和宿主 GOCACHE。

- **服务端（共享模式）：** 提供服务的目录就是主机自己的 GOCACHE，因此适用 go 自带的清理。主机上的 go 在不设置 `GOCACHEPROG` 运行时，会删除 5 天未使用的条目，每天最多一次。服务端命中会刷新条目的修改时间（和 go 一样，每小时最多一次），所以 CI 仍在使用的条目不会被清理。如果主机很少运行 go，请定期执行 `go clean -cache`，或在主机上定时执行一次 `go build` 来触发清理。注意 `go clean -cache` 会清空整个缓存。
- **服务端（私有模式）：** go 的清理不作用于私有缓存目录。请定期删除该目录以回收空间。
- **客户端（私有模式）：** go 不会清理通过 `GOCACHEPROG` 访问的缓存，所以私有缓存目录会无限增长。临时 runner 可以忽略这一点。常驻 runner 请定期删除该目录（例如每周通过 cron，在没有构建运行时执行），之后的构建会从服务端重新填充。
- **客户端（共享模式）：** 缓存目录就是本机自己的 GOCACHE，因此只要 go 在本机不设置 `GOCACHEPROG` 运行，就适用 go 自带的清理。

## 发布

推送 `v*` tag 会在 GitHub Actions 中运行 goreleaser。它以 `CGO_ENABLED=0`、`-trimpath` 构建 `gobuildd` 和 `gobuildd-server` 在 linux、darwin、windows 及 amd64、arm64 上的二进制，每个二进制一个压缩包（`gobuildd_<version>_<os>_<arch>` 和 `gobuildd-server_<version>_<os>_<arch>`），连同 `checksums.txt`、`install.sh` 和 `install.ps1` 发布为 GitHub release，并把只含服务端的多架构镜像推送到 `ghcr.io/yanang007/gobuildd-server`。

在本地试运行发布构建：

```sh
goreleaser release --snapshot --clean
```
