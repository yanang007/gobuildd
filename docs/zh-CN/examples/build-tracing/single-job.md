[English](../../../en/examples/build-tracing/single-job.md) | 简体中文

# 追踪构建与静态检查

把 `go build` 和 `staticcheck` 记录到同一条追踪中，分清构建与检查各自占用了多少时间。

## 示例效果

```mermaid
flowchart TB
    A["空缓存 · ci 20.50 s"] --> B["build 15.07 s"]
    A --> C["staticcheck 5.12 s"]
    B --> D["compile × 274"]
    B --> E["link 0.42 s"]
    F["复用缓存 · ci 2.65 s"] --> G["build 1.19 s"]
    F --> H["staticcheck 1.14 s"]
    G --> I["hit_local × 778"]
    G --> J["link 0.43 s"]
```

图中两次运行各有一条追踪。第二次的 **build** 阶段没有执行编译器，链接仍耗时 0.43 秒。数据来自 Windows 上用 Go 1.25.12 和 Staticcheck 0.8.2 构建 GoBuild.d 的[实测记录](../../../assets/examples/build-tracing/span-tree.txt)，两次共用本地缓存。

## 在本机运行

在一个能通过构建和静态检查的 Go 模块根目录打开新终端。准备 Go 1.24+、`gobuildd` 和 `staticcheck`。创建 `ci` 目录，将下方脚本保存为 `ci/build-and-lint.sh`。

<<< @/../examples/build-tracing/single-job/ci/build-and-lint.sh{12,15,20,24}

[脚本源码](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/single-job/ci/build-and-lint.sh)

两轮共用一个新缓存目录，但分别使用不同的任务标识和输出文件。

Windows 下请将 Git for Windows 的 `bin` 目录加入 PowerShell 会话的 `PATH`，以便运行 `sh` 脚本。

::: code-group

```sh [Linux / macOS]
export GOBUILDD_DIR="$(mktemp -d)"
export GOBUILDD_SHARE=0
export GOBUILDD_TRACE_KEY=run-1
export GOBUILDD_TRACE_FILE=first.jsonl
sh ci/build-and-lint.sh
export GOBUILDD_TRACE_KEY=run-2
export GOBUILDD_TRACE_FILE=second.jsonl
sh ci/build-and-lint.sh
```

```powershell [Windows]
$env:GOBUILDD_DIR = Join-Path $env:TEMP ([guid]::NewGuid().ToString())
$env:GOBUILDD_SHARE = '0'
$env:GOBUILDD_TRACE_KEY = 'run-1'
$env:GOBUILDD_TRACE_FILE = 'first.jsonl'
sh ci/build-and-lint.sh
$env:GOBUILDD_TRACE_KEY = 'run-2'
$env:GOBUILDD_TRACE_FILE = 'second.jsonl'
sh ci/build-and-lint.sh
```

:::

## 确认结果

用[追踪查看器](../../guides/capture-trace.md#viewer)分别打开两个文件，检查 `ci` 下的构建与静态检查。终端会为每次导出打印 trace ID。下方节选来自[原始输出](../../../assets/examples/build-tracing/stderr.txt)。

```console
gobuildd: get=779 hit_local=778 hit_remote=0 miss=1 ...
gobuildd: get=390 hit_local=390 hit_remote=0 miss=0 ...
gobuildd trace: exported 2486 spans of trace 99838402f58771432449e8cb76999d27
```

第一行来自构建，第二行来自静态检查。检查失败时 `ci` 会标记为错误。构建失败时跳过检查。

在[属性节选](../../../assets/examples/build-tracing/span-attributes.txt)中，按 `gobuildd.action_id` 关联同一个包的查询、编译和写入。`gobuildd.backend` 区分本地和远程命中。[查询字段定义](../../reference/tracing.md)

## 接入 CI

将 `OTEL_EXPORTER_OTLP_ENDPOINT` 换成所有 runner 可访问的 OTLP/HTTP 收集器地址。GitLab 用户还需替换或删除 `GOBUILDD_TRACE_URL_TEMPLATE`。

将 GitHub Actions 配置保存到 `.github/workflows/trace.yml`，从默认分支手动触发。GitLab CI 用户将配置合并到 `.gitlab-ci.yml`。

::: code-group

<<< @/../examples/build-tracing/single-job/github-actions.yml [GitHub Actions]

<<< @/../examples/build-tracing/single-job/gitlab-ci.yml [GitLab CI]

:::

[GitHub Actions 源码](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/single-job/github-actions.yml) · [GitLab CI 源码](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/single-job/gitlab-ci.yml)

[将构建和检查拆成两个任务](multi-job.md)
