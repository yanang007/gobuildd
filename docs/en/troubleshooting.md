English | [简体中文](../zh-CN/troubleshooting.md)

# Troubleshooting

Start with the build summary or server logs. Retry the original command after each change.

## No remote hits

| Observation | Next step |
| --- | --- |
| `hit_local > 0` | Local hits skip the server. [Try two empty directories](guides/connect-cache.md). |
| `upload_fail > 0` | From the runner check `/healthz`. Then compare tokens and inspect proxy logs. |
| `upload_ok > 0` · `hit_remote=0` | Compare service URLs, Go versions, targets, flags and output paths. |
| HTTP 413 | Check the server’s maximum object count and bytes per batch, then reduce the client [batch limits](reference/configuration.md#upload-batches). |

Repeat with an empty local directory and look for `hit_remote > 0`.

## A package still builds locally

When `dispatch=0 fallback=0`, verify the import path and check for cache hits. For a nonzero `fallback`, use the reason in parentheses to choose the next step.

| Reason | Next step |
| --- | --- |
| `no_toolchain` | Install the exact compiler version requested in the server log and restart the server. |
| `rejected_resources` | Compare the package demand with the capacity reported by `GET /exec/status`. |
| `queue_timeout` | Check queue length and resource usage in Grafana. |
| `exec_failed` | Check the server logs and host memory limits. |
| `missing_inputs`, `internal_error` | Check server disk space and scratch directory permissions. |
| `network` | Check executor URL, connectivity, timeouts and proxy logs. |
| `no_trimpath`, `outside_trimpath` | Pass `-trimpath` and check the paths of generated files. |
| `unknown_flag`, `unsupported_flag`, `response_file` | Compare the Go and client versions. Check whether a newer client supports the flag. |

Compiler errors and invalid dispatch settings stop the build. Fix the reported problem before retrying.

Retry the selected package with a fresh cache and check for `dispatch=1 fallback=0`.

## Server startup fails

Check the logged configuration path and permissions. In shared mode, initialize the cache with Go. In Docker, give the non-root user write access to both cache and scratch directories. See [deployment](deployment/docker.md).

After restarting, verify that `curl -fsS http://127.0.0.1:8080/healthz` returns `ok`.

## Grafana has no data

Open the [Compose guide](examples/docker-compose.md). Check the scrape targets, time range and filters. A server with no traffic may have no object counters yet.

Query `up` in Grafana Explore. `gobuildd` and `node` should both be 1. Otherwise run `docker compose logs alloy prometheus` to check for ingestion errors.
