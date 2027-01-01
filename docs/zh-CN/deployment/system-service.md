[English](../../en/deployment/system-service.md) | 简体中文

# 使用系统服务管理 GoBuild.d

让操作系统在开机或用户登录时启动缓存服务。

```mermaid
flowchart LR
    A[开机或登录] --> M["systemd / Windows / launchd"]
    M --> S[gobuildd-server]
    S --> F[server.env]
    S --> H["127.0.0.1:8080/healthz"]
```

服务管理器负责进程状态，健康检查确认 HTTP 端点可用。

先[安装服务端](server.md)，停止占用 8080 端口的前台实例。选择下方对应系统的命令。系统服务需要管理员权限，Linux 和 macOS 请将 `builder` 换成已有账号。加上 `--start` 会在注册后立即启动服务。

## Linux · systemd

::: code-group

```sh [系统服务]
sudo gobuildd-server service install --user builder --start
sudo gobuildd-server service status
```

```sh [用户服务]
gobuildd-server service install --user-service --start
gobuildd-server service status --user-service
```

:::

系统服务开机启动，以指定账号运行。用户服务随当前用户的 systemd 管理器启动，后续管理命令也要加 `--user-service`。

- **日志** · 系统服务用 `journalctl -u gobuildd-server`，用户服务用 `journalctl --user -u gobuildd-server`。
- **配置** · 系统服务默认用 `/etc/gobuildd/server.env`，用户服务默认用 `~/.config/gobuildd/server.env`。
- **缓存** · 系统服务默认用 `/var/cache/gobuildd/cache`，用户服务默认用 `~/.cache/gobuildd`。用户目录遵循 `XDG_CONFIG_HOME` 和 `XDG_CACHE_HOME`。

## Windows · SCM

```powershell
gobuildd-server service install --start
gobuildd-server service status
```

在管理员 PowerShell 中执行。Windows 只支持系统服务，默认以 `LocalService` 账号开机启动。确保该账号能读取并执行 `gobuildd-server.exe`，且只有管理员能替换程序。若当前安装在个人目录且权限不合适，可用 `INSTALL_DIR` 选择受保护的固定目录，例如 `Program Files` 下的子目录。

- **日志** · 在事件查看器的“应用程序”日志中查找 `gobuildd-server`，或运行 `Get-WinEvent -ProviderName gobuildd-server -MaxEvents 10`。
- **配置** · 默认用 `%ProgramData%\gobuildd\server.env`。
- **缓存** · 默认用 `%ProgramData%\gobuildd\cache`。

> [!NOTE]
> 使用已有服务账号时，安装命令加 `--user DOMAIN\name`。如需密码，仅向安装进程提供 `GOBUILDD_SERVICE_PASSWORD`，切勿写入 `server.env`。

## macOS · launchd

::: code-group

```sh [系统服务]
sudo gobuildd-server service install --user builder --start
sudo gobuildd-server service status
```

```sh [用户服务]
gobuildd-server service install --user-service --start
gobuildd-server service status --user-service
```

:::

系统服务注册为 LaunchDaemon，开机后以指定账号运行。用户服务注册为 LaunchAgent，登录时启动。请以登录用户身份管理 LaunchAgent，后续命令也要加 `--user-service`。

- **日志** · 系统服务写入 `/var/log`，用户服务写入 `~/Library/Logs`。文件名为 `gobuildd-server.out.log` 和 `gobuildd-server.err.log`。
- **配置** · 系统服务默认用 `/Library/Application Support/gobuildd/server.env`，用户服务默认用 `~/Library/Application Support/gobuildd/server.env`。
- **缓存** · 系统服务默认用 `/Library/Caches/gobuildd/cache`，用户服务默认用 `~/Library/Caches/gobuildd`。

## 验证与维护

`service status` 在服务运行时返回退出码 0。再检查 HTTP 端点，预期返回 `ok`。

::: code-group

```sh [Linux / macOS]
curl -fsS http://127.0.0.1:8080/healthz
```

```powershell [Windows]
(iwr -UseBasicParsing http://127.0.0.1:8080/healthz).Content
```

:::

安装时会记录程序和配置文件的绝对路径。可用 `--env-file PATH` 或 `GOBUILDD_ENV_FILE` 指定可信配置。新配置只监听 `127.0.0.1:8080`，使用私有缓存，关闭远程执行。安装会保留已有配置及权限，请核对监听地址，确保服务账号能读配置、写缓存。跨主机访问前请[配置认证和 TLS](server.md)。

修改配置后，在对应的状态命令中将 `status` 换成 `restart`。同样可用 `start`、`stop` 或 `uninstall`。更改路径或账号前先卸载服务。卸载会保留程序、配置和数据。
