[English](README.md) | 简体中文

# GoBuild.d 文档编写规范

**每页只回答一个主要问题。** 动笔前，先补全“读完这一页，读者能……”。把答案写进标题或首段，让读者在看到第一条命令前就知道能获得什么。

例如，快速开始的目标是**在本机搭建远程缓存服务，并接入一个 Go 项目**。用两个空缓存目录构建同一项目是验证方法，第二次构建的 `hit_remote > 0` 是复用成功的证据。

## 选择页面类型

按读者的需要选择写法。教程带读者完成第一次实践，操作指南解决具体任务，解释帮助读者理解机制，参考提供准确的定义。分类依据见 [Diátaxis 原文](https://github.com/evildmp/diataxis-documentation-framework/blob/main/source/map.rst)和[应用建议](https://github.com/evildmp/diataxis-documentation-framework/blob/main/source/how-to-use-diataxis.rst)。

站点按**入门、使用指南、示例、技术参考、故障排查**五个栏目组织。下表是新建或修订页面时的目标结构。按顺序组织内容，短页可以合并相邻小节，括号内为可选内容。

| 页面 | 读者的问题 | 标准顺序 |
| --- | --- | --- |
| 仓库 README | 适合我的项目吗？ | 一句话介绍 → 核心能力与效果 → 最短体验路径 → 文档与示例 → 参与贡献 |
| 文档首页 | 从哪里开始？ | 简介 → 按起点分流 → 功能入口 → 常用场景 → 查询与排障入口 |
| 快速开始 · 教程 | 如何搭起第一个缓存服务？ | 最终成果 → 准备工作 → 启动服务 → 安装客户端 → 接入项目 → 验证 →（清理）→ 下一步 |
| 指南模块首页 · 解释 | 这项能力如何工作？ | 适用问题 → 效果图 → 工作原理 → 适用场景与限制 → 子任务入口 →（相关示例） |
| 指南子页 · 操作 | 如何在自己的项目中使用？ | 目标与预期效果 →（前提）→ 最小配置与操作 → 确认生效 →（常用调整与进阶示例） |
| 综合案例 · 教程或操作 | 完整方案是什么效果？ | 目标 → 效果图与读图提示 → 最小复现步骤 → 确认结果 →（结果解读、环境调整、清理、相关资源） |
| 部署运维案例 · 操作 | 如何部署和维护？ | 部署目标 → 部署效果图 → 环境要求 → 部署步骤 → 服务验证 →（日常维护与配置） |
| 技术参考 · 参考 | 这个参数如何定义？ | 适用范围 → 分类索引 → 统一字段定义 → 取值规则与约束 |
| 故障排查 · 操作 | 如何恢复正常？ | 可观察的症状 → 检查方法 → 原因与修复 → 确认恢复 →（相关文档） |

### 模块与任务的边界

- **模块首页用模块名**，如“远程缓存”“远程编译”“编译可观测性”“编译流程”。模块标题可点击。用图和因果关系解释用户能观察到的行为，再链接具体任务。工作原理在模块内展开。
- **子页用动词加对象**，如“接入远程缓存”“将指定包交给远程编译”“限制大包并行编译”。首段说明适用场景、目标和预期结果。正文保留会影响操作、判断或恢复的信息。
- **基础演示随任务写**。例如在“接入远程缓存”中演示两个 runner 复用缓存。跨功能方案、部署运维、CI 集成和进阶分析放入“示例”。多个指南可以在相关步骤引用同一案例。
- **按需深入**。步骤旁只解释必需配置，完整定义放进技术参考。失败时提供一项首检和对应排障小节的链接。历史设计决策留在 [ADR](adr/)。新增页面时沿用已有路径，迁移时更新入口和锚点，避免空目录和重复页面。

### 技术参考的字段

| 对象 | 依次列出 |
| --- | --- |
| 环境变量 | 名称、类型、默认值、作用、适用进程 |
| 命令行 | 语法、参数、默认行为、退出码 |
| HTTP API | 方法、路径、认证、请求、响应、错误码 |
| Prometheus 指标 | 名称、类型、单位、标签、含义 |
| 追踪 | Span 名称、属性、类型、产生条件 |
| 缓存统计 | 字段、含义、统计范围 |

表格单元格保持简短。复杂的取值规则、兼容性和例外放在相应表格下的独立小节。

## 编写可复现的操作

默认在本机演示，服务绑定到 `127.0.0.1`。真实 CI 或跨机器场景要交代必要环境。给出一条能走完的路径，标明执行目录、工具版本、要替换的值和每个关键步骤的预期结果。

安装和环境变量命令有平台差异时，使用 VitePress 的 `::: code-group`，按顺序标注 `sh [Linux / macOS]` 和 `powershell [Windows]`。这两个标签会在整页联动，浏览器会记住选择。通用命令和相同的输出只写一次。仅适用于某个平台的步骤注明前提。见[快速开始](zh-CN/getting-started.md)。

以当前版本的行为为准，历史迁移说明留在变更记录。两套命令按相同顺序逐行设置变量，再执行命令。Linux 和 macOS 用 `export`，Windows 用 `$env:`。PowerShell 用 `iwr` 获取响应，仅对可信安装脚本使用 `iex`。

优先通过环境变量接入，保留用户的构建命令和已有参数。分开展示含义不同的两次操作。下面是在已安装客户端、服务就绪的 Go 模块目录中使用 POSIX 终端的写法。请在新终端中运行，关闭会话即可撤销这些环境变量。

```sh
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_URL=http://127.0.0.1:8080
export GOFLAGS="$(go env GOFLAGS) -trimpath"
export GOBUILDD_SHARE=0
cache_dir="$(mktemp -d)"
```

> [!NOTE]
> 使用独立服务器时，将 `GOBUILDD_URL` 换成构建节点可达的 HTTPS 地址，通过密钥管理注入 `GOBUILDD_TOKEN`。服务端需配置访问控制和持久化存储。

**第一次构建**使用空目录。服务端也是空缓存时，关注上传是否成功。

```console
$ export GOBUILDD_DIR="$cache_dir/first"
$ go build ./...
gobuildd: get=1 hit_local=0 hit_remote=0 miss=1 put=3 upload_ok=3 upload_fail=0 ...
```

**第二次构建**切换到另一个空目录。`hit_local=0` 且 `hit_remote>0` 表示从远端取回了产物。

```console
$ export GOBUILDD_DIR="$cache_dir/second"
$ go build ./...
gobuildd: get=3 hit_local=0 hit_remote=2 miss=1 put=1 upload_ok=0 upload_fail=0 ...
```

这是 Windows、Go 1.25.12、本机空服务和一个小型单包模块的实测节选。对象数因项目而异。已有数据的服务端在第一轮也可能命中。`/healthz` 返回 `ok` 只能确认服务可达。若未命中，先检查第一次的 `upload_fail`，再看[没有远程命中](zh-CN/troubleshooting.md#没有远程命中)。

### 提示块

在受影响的步骤附近使用 GitHub 风格的 `> [!NOTE]` 等提示块。必要操作写入正文。风险提示放在命令之前。

| 类型 | 适用内容 |
| --- | --- |
| `NOTE` | 环境差异、独立部署时的修改 |
| `TIP` | 可选优化、使用技巧 |
| `IMPORTANT` | 决定操作是否成功的条件，如工具链补丁版本一致 |
| `WARNING` | 访问安全、删除数据卷等风险 |

## 展示效果

插图的配色、Gopher 造型，以及构建机、包裹和追踪等元素的画法见[插图风格指南](assets/STYLE.zh-CN.md)。

**每篇独立案例（含部署与运维）和每个核心功能模块首页至少提供一张效果图。** 放在目标之后、主要操作之前。图下用一两句话指出要看哪里、能得出什么结论。子任务指南按需配图。

- 按展示目的选择真实截图、SVG、Mermaid 流程图或时序图、时间线或对比图。服务拓扑应标明部署完成后谁访问谁。追踪图应突出关键阶段。
- 区分示意与实测。实测注明环境、工作负载、缓存状态和测量范围，区分单个构建阶段与整条流水线。避免承诺固定加速倍数。
- 图片提供替代文本，图表提供文字说明。遮盖密钥、内网地址等敏感信息，检查深浅色主题下的可读性。两种语言尽量共用素材。

## 引用代码与输出

完整可运行文件维护在仓库的 [examples/](../examples/) 中。中英文页面通过 VitePress 读取同一份源码，代码旁提供 [GitHub 完整文件链接](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/single-job/ci/build-and-lint.sh)。GitHub 直接浏览 Markdown 时不会展开 VitePress 引用。根 README 使用标准 GitHub Markdown。

| 规模 | 默认展示方式 |
| --- | --- |
| 1–30 行 | 完整展示 |
| 31–60 行 | 优先完整展示，高亮关键行 |
| 超过 60 行 | 正文展示关键片段，同页可展开全文 |
| 多文件或多平台 | 展示目录和核心文件，辅助文件可展开，互斥实现用标签页切换 |

行数是建议。读者应能留在当前页面完成操作。用 `sh` 或 `powershell` 提供可复制的命令，用 `console` 并排呈现命令与输出。长日志只摘取支持结论的部分，用 `...` 标明省略，链接完整数据。大型生成文件提供下载入口。

### VitePress 引用示例

`@` 指向 `docs/`。以下写法按需选用。`<<<` 后的 `{15-16}` 高亮整份文件中的两行，代码围栏内的 `@include` 配合 `{15,16}` 才会只截取这两行。

````md
<<< @/../examples/remote-cache/run.sh

<<< @/../examples/build-tracing/single-job/ci/build-and-lint.sh{15-16}

```sh
<!-- @include: @/../examples/build-tracing/single-job/ci/build-and-lint.sh{15,16} -->
```

::: details 查看完整配置

<<< @/../examples/docker-compose/compose.yaml

:::
````

频繁变化的片段优先采用[命名区域](https://vitepress.dev/guide/markdown#import-code-snippets)。例如在 Shell 源文件中加入 `# region build` 和 `# endregion build` 后，在引用路径末尾加 `#build`。检查渲染结果，区域名失效时可能展示整份文件。

## 双语维护与评审

在同一次变更中更新 [en/](en/) 与 [zh-CN/](zh-CN/) 下相同相对路径的页面。根目录 README 和本规范也分别成对维护。两种语言保持目标、步骤、参数、警告与结果一致，使用自然的本地表达。发布页使用带 `.md` 扩展名的相对链接、兼容 GitHub 的标题和各语言对应的锚点。

在 [.vitepress/config.mts](.vitepress/config.mts) 登记新页面。共享追踪输出放在 [assets/examples/](assets/examples/)。导航图标和 favicon 使用 [assets/logo.svg](assets/logo.svg)，`assets/header.svg` 内嵌其矢量路径以便 GitHub 渲染。

### 合并前检查

- [ ] 标题和首段说清目标，内容符合页面类型，读者无需先读参数表。
- [ ] 按文档顺序实际运行命令，核对工作目录、版本、替换项、风险和清理步骤。
- [ ] 读者能识别成功信号，失败时有首检和具体排障入口。
- [ ] 案例和核心模块首页有能说明效果的图，实测数据交代条件。
- [ ] 预览两种语言，核对引用片段、完整源码链接、图注和跳转后实际内容。

## 构建与发布

使用 Node.js 22.13+ 和 pnpm 11。在仓库根目录安装依赖，启动开发服务器。停止开发服务器后构建并预览。

```sh
pnpm --dir docs install --frozen-lockfile
pnpm --dir docs dev
pnpm --dir docs build
pnpm --dir docs preview
```

构建检查双语页面路径、系统标签与命令、生成的链接、图片来源和章节锚点，并测试 OTLP 文件解析。上面的内容评审仍需人工完成。监控示例可用 `docker compose -f examples/docker-compose/compose.yaml config --quiet` 校验。默认路径 `/` 与自定义域名一致。本地模拟项目子目录时，构建和预览均设置 `DOCS_BASE=/gobuildd/`。

本规范的两个版本以及英文 ADR、研究笔记和 Agent 说明均不发布到站点。[文档工作流](../.github/workflows/docs.yml)对匹配路径的拉取请求和 `master` 变更执行构建。在仓库 Pages 设置中选择 GitHub Actions。发布构建从 Pages 读取站点路径。`master` 构建成功后部署，包括手动触发的构建。
