[English](../en/troubleshooting.md) | 简体中文

# 故障排查

从构建摘要或服务日志里的现象开始，每修复一项就用原来的命令重试。

## 没有远程命中

| 检查结果 | 下一步 |
| --- | --- |
| `hit_local > 0` | 本地命中会跳过远端。[用两个空目录验证](guides/connect-cache.md)。 |
| `upload_fail > 0` | 从 runner 检查 `/healthz`，再核对两端令牌及代理日志。 |
| `upload_ok > 0` · `hit_remote=0` | 核对两端服务地址、Go 版本、目标平台、编译参数与输出路径。 |
| HTTP 413 | 检查服务端允许的单批对象数和字节数，相应降低客户端[上传批次上限](reference/configuration.md#上传批次)。 |

重新用空本地目录构建，预期 `hit_remote > 0`。

## 包仍在本地编译

看到 `dispatch=0 fallback=0` 时先核对包路径和缓存命中情况。`fallback` 大于零时，按括号里的原因排查。

| 回退原因 | 下一步 |
| --- | --- |
| `no_toolchain` | 按服务端日志中的精确版本安装工具链，重启服务。 |
| `rejected_resources` | 对照 `GET /exec/status` 的容量，检查包的资源需求。 |
| `queue_timeout` | 在 Grafana 检查队列长度和资源占用。 |
| `exec_failed` | 检查服务端日志和主机内存限制。 |
| `missing_inputs`、`internal_error` | 检查服务端磁盘空间和临时目录权限。 |
| `network` | 检查执行器地址、网络、超时和代理日志。 |
| `no_trimpath`、`outside_trimpath` | 加上 `-trimpath`，检查生成文件的路径。 |
| `unknown_flag`、`unsupported_flag`、`response_file` | 核对 Go 和客户端版本，查看新版客户端是否支持当前参数。 |

编译错误或分发配置无效会中止构建，请根据报错修复后重试。

使用空缓存重试一次目标包，确认 `dispatch=1 fallback=0`。

## 服务端无法启动

核对日志中的配置文件路径和权限。共享模式要先用 Go 初始化缓存。Docker 部署时，非 root 用户需要缓存目录和执行器临时目录的写入权限。详见[部署说明](deployment/docker.md)。

重启后检查 `curl -fsS http://127.0.0.1:8080/healthz` 返回 `ok`。

## Grafana 看板没有数据

参考 [Compose 指南](examples/docker-compose.md)，检查抓取目标、时间范围和筛选条件。尚无流量的服务端可能还没有对象计数。

在 Grafana Explore 中查询 `up`，`gobuildd` 和 `node` 都应为 1。否则运行 `docker compose logs alloy prometheus` 检查采集错误。
