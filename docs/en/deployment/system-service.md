English | [简体中文](../../zh-CN/deployment/system-service.md)

# Manage GoBuild.d as a system service

Start the cache service at boot or when a user signs in.

```mermaid
flowchart LR
    A[Boot or login] --> M["systemd / Windows / launchd"]
    M --> S[gobuildd-server]
    S --> F[server.env]
    S --> H["127.0.0.1:8080/healthz"]
```

The manager reports process status. The health check confirms HTTP readiness.

[Install the server](server.md) and stop any foreground instance using port 8080. Choose your platform below. Machine services require administrator privileges. On Linux and macOS, replace `builder` with an existing account. The `--start` flag starts the service immediately after registration.

## Linux · systemd

::: code-group

```sh [System service]
sudo gobuildd-server service install --user builder --start
sudo gobuildd-server service status
```

```sh [User service]
gobuildd-server service install --user-service --start
gobuildd-server service status --user-service
```

:::

The system service runs at boot under the specified account. A user unit starts with the current user’s systemd manager. Include `--user-service` in subsequent commands for that unit.

- **Logs** · Run `journalctl -u gobuildd-server` for a system unit or `journalctl --user -u gobuildd-server` for a user unit.
- **Configuration** · The defaults are `/etc/gobuildd/server.env` for a system unit and `~/.config/gobuildd/server.env` for a user unit.
- **Cache** · The defaults are `/var/cache/gobuildd/cache` for a system unit and `~/.cache/gobuildd` for a user unit. User paths respect `XDG_CONFIG_HOME` and `XDG_CACHE_HOME`.

## Windows · SCM

```powershell
gobuildd-server service install --start
gobuildd-server service status
```

Run the commands in an elevated PowerShell session. Windows supports machine services only. The service starts at boot as `LocalService` by default. Ensure the account can read and execute `gobuildd-server.exe` and only administrators can replace it. If the permissions in your profile directory prevent this, use `INSTALL_DIR` to choose a protected location such as a subdirectory of `Program Files`.

- **Logs** · Look for `gobuildd-server` in the Application log in Event Viewer or run `Get-WinEvent -ProviderName gobuildd-server -MaxEvents 10`.
- **Configuration** · The default is `%ProgramData%\gobuildd\server.env`.
- **Cache** · The default is `%ProgramData%\gobuildd\cache`.

> [!NOTE]
> To use an existing service account, add `--user DOMAIN\name` to the install command. If a password is required, supply `GOBUILDD_SERVICE_PASSWORD` only to the installer process. Never store it in `server.env`.

## macOS · launchd

::: code-group

```sh [System service]
sudo gobuildd-server service install --user builder --start
sudo gobuildd-server service status
```

```sh [User service]
gobuildd-server service install --user-service --start
gobuildd-server service status --user-service
```

:::

A LaunchDaemon starts at boot under the specified account. A LaunchAgent starts at login. Manage it as the logged-in user and include `--user-service` in subsequent commands.

- **Logs** · Look for `gobuildd-server.out.log` and `gobuildd-server.err.log` in `/var/log` for a LaunchDaemon or `~/Library/Logs` for a LaunchAgent.
- **Configuration** · The defaults are `/Library/Application Support/gobuildd/server.env` for a LaunchDaemon and `~/Library/Application Support/gobuildd/server.env` for a LaunchAgent.
- **Cache** · The defaults are `/Library/Caches/gobuildd/cache` for a LaunchDaemon and `~/Library/Caches/gobuildd` for a LaunchAgent.

## Verification and maintenance

`service status` exits with code 0 when the service is running. Check HTTP readiness separately and expect `ok`.

::: code-group

```sh [Linux / macOS]
curl -fsS http://127.0.0.1:8080/healthz
```

```powershell [Windows]
(iwr -UseBasicParsing http://127.0.0.1:8080/healthz).Content
```

:::

Installation records the absolute executable and configuration paths. Select a trusted configuration with `--env-file PATH` or `GOBUILDD_ENV_FILE`. New configurations listen on `127.0.0.1:8080`, use a private cache and disable remote execution. Existing settings and permissions are preserved. Check the listener and ensure the account can read the configuration and write the cache. [Set up authentication and TLS](server.md) before accepting remote clients.

After editing the configuration, replace `status` with `restart` in your platform’s status command. Use `start`, `stop` or `uninstall` the same way. Uninstall before changing paths or accounts. This retains the executable, configuration and data.
