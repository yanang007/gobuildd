English | [简体中文](../../zh-CN/reference/cli.md)

# Command line

Run `gobuildd help` or `gobuildd-server help` to list commands. Both accept `version`. The client runs [`prog`](../guides/remote-cache.md) under Go. The [server](../deployment/server.md) starts in the foreground without a subcommand. See [service management](../deployment/system-service.md) for unattended operation.

## Toolexec wrapper

`gobuildd toolexec` is a [`-toolexec`](https://pkg.go.dev/cmd/go#hdr-Build_flags) wrapper that build tracing builds on. It runs every tool go starts (compile, link, ...) with the same arguments, environment, input, output and exit code, and forwards each tool's `-V=full` version line unchanged, so builds with and without it compute the same action IDs and share one cache. gobuildd never sets `GOFLAGS` for you, except with `gobuildd trace exec --go` (see [Build tracing](../guides/build-observability.md)):

::: code-group

```sh [Linux / macOS]
export GOFLAGS="$(go env GOFLAGS) '-toolexec=gobuildd toolexec'"
```

```powershell [Windows]
$wrapper = Join-Path (Split-Path (Get-Command gobuildd.exe).Source) 'gobuildd-mock\compile.exe'
$env:GOFLAGS = "$(go env GOFLAGS) '-toolexec=`"$wrapper`"'"
```

:::

go splits `GOFLAGS` into flags at spaces unless a flag is quoted, so the whole `-toolexec=...` flag needs its own quotes inside the variable.

When `gobuildd toolexec` receives an `@file` argument, it uses `GOVERSION` from the calling Go command to decode the file. If you invoke the wrapper manually with a response file, set `GOVERSION` to the version of Go that wrote it. A missing or invalid version causes exit code 2 before the tool runs. Inline arguments require no version.

**Windows wrapper.** The PowerShell installer copies `gobuildd.exe` to `gobuildd-mock\compile.exe` under the install directory. Use the printed `-toolexec` flag pointing directly at this copy. Leave off the `toolexec` subcommand and keep `gobuildd-mock` off `PATH`. Linux and macOS use `gobuildd toolexec` directly.

### Windows command length

 With a `-toolexec` wrapper, go passes long tool arguments in `@` response files only when the wrapper program is named `compile`, `link`, `cgo`, `asm` or `cover` ([golang/go#70046](https://github.com/golang/go/issues/70046)). With `gobuildd toolexec` set in `GOFLAGS` yourself, a package whose compile command line exceeds Windows' 32 KiB limit then fails with `The filename or extension is too long`. That needs a package with many files under a long path, such as a large generated SDK package (about 130 files) in a module cache path of over 100 characters. Keep `GOMODCACHE` and the checkout path short. `gobuildd trace exec --go` avoids this: when it adds `-toolexec` itself, on every OS, it runs an alias of the gobuildd binary named `compile` (`compile.exe` on Windows) in `<user cache dir>/gobuildd/toolexec/<key>/`, where `<key>` changes with the gobuildd binary, so go uses response files. The alias runs `toolexec` directly, with the tool path as its first argument. A `-toolexec` already in `GOFLAGS` is left as it is. When the alias cannot be created, it prints a one-line note and runs gobuildd itself. Each tool run also costs about 55 ms more. See [docs/research/toolexec-windows.md](https://github.com/yanang007/gobuildd/blob/master/docs/research/toolexec-windows.md).

With tracing, remote dispatch and serial compilation off, the wrapper expands response files and runs the tool without parsing its invocation.

## Trace commands

Use `gobuildd trace exec` for one command. To track a parent across steps, pair `begin` with `end`.

| Subcommand | Output or effect |
| --- | --- |
| [`exec`](#trace-exec) | Run a child and return its exit code. |
| [`begin`](#trace-begin) | Print the new span’s `traceparent`. |
| [`end`](#trace-end) | Close the span and print the parent context. |
| [`set`](#trace-set) | Add attributes without printing output. |
| [`export`](#trace-export) | Export recorded spans. |

### trace exec

```text
gobuildd trace exec [--go] [--preset name[,name]]... [-n name] [-s service] [-k kind] [-a k=v]... -- cmd [args...]
```

- `-n` defaults to the command name. `-k` accepts the same kinds as `begin`. The child inherits `TRACEPARENT`. The outermost command exports the session on exit.
- `--preset` accepts repeated or comma-separated values. `--go` is shorthand for `--preset go`. Presets apply to the child and the Go commands it starts.
- The Go preset supplies missing `GOBUILDD_TRACE`, `GOCACHEPROG`, `GOBUILDD_TRACE_RUSAGE`. Without `GOBUILDD_DIR` it also sets `GOBUILDD_SHARE`. Without an exporter it uses `GOBUILDD_TRACE_FILE=gobuildd-trace.jsonl`.
- The preset adds the `GOFLAGS` option `-toolexec` when missing. Tools that override `GOFLAGS` or `GOCACHEPROG` may lose the corresponding spans.

On exit the span records `process.exit.code`. Nonzero values mark the span as failed. Interrupt and termination signals are forwarded to the child.

| Exit code | Meaning |
| --- | --- |
| `127` | Command not found |
| `126` | Command not executable |
| `1` | Other startup failure |
| `128+n` | Child killed by signal n |
| Otherwise | Child exit code |

### trace begin

```text
gobuildd trace begin [-n name] [-s service] [-k kind] [-a k=v]... [--key K] [--start T] [--no-record]
```

Opens a child of the current span (a new root without one) and prints its traceparent. `-k` sets the span kind: `internal` (default), `server`, `client`, `producer` or `consumer`. `--key K` replaces `GOBUILDD_TRACE_KEY` for this begin only (span ID, trace ID without a parent, and session directory come from K). `--start T` sets the start time, RFC 3339 or Unix seconds. `--no-record` only prints the traceparent and writes nothing.

### trace end

```text
gobuildd trace end [-a k=v]... [--exit-code N] [--status ok|error] [-m message] [--export]
```

Closes the current span and prints its parent's traceparent, empty at the root. `--exit-code N` sets attribute `process.exit.code` and, when N is not 0, status error, as `trace exec` does; `--status` sets the status directly (overriding `--exit-code`) and `-m` its message. `--export` also exports the session.

### trace set

```text
gobuildd trace set -a k=v...
```

Adds attributes to the current span, which must be open (begun by `trace begin` or `trace exec`). Each call writes its own file next to the span, so concurrent calls are safe; the attributes are merged when the span ends or is exported, later calls overriding earlier ones and `trace end -a` overriding both. Prints nothing.

### trace export

```text
gobuildd trace export [--all]
```

Exports the current session, or with `--all` every session under the base dir. Spans still open are closed now with status error.
