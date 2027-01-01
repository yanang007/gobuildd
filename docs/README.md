English | [简体中文](README.zh-CN.md)

# GoBuild.d documentation style guide

**Give each page one main question to answer.** Before writing, finish the sentence “After reading this page, the reader can …”. Put that outcome in the title or opening paragraph so readers know what they can achieve before they see a command.

For example, the goal of Get started is to **run a remote cache service locally and connect a Go project**. Building the same project with two empty client caches tests the setup. A second build with `hit_remote > 0` demonstrates reuse.

## Choose a page type

Choose the form that fits the reader's need. Tutorials guide a first experience, how-to guides solve a task, explanations build understanding, and references give precise definitions. See the [Diátaxis map](https://github.com/evildmp/diataxis-documentation-framework/blob/main/source/map.rst) and [guidance on applying it](https://github.com/evildmp/diataxis-documentation-framework/blob/main/source/how-to-use-diataxis.rst).

Organize the site into **Getting Started, Guides, Examples, Reference and Troubleshooting**. Use the following outlines when adding or revising pages. Keep the order, combine adjacent sections on short pages and omit optional items in parentheses when they add no value.

| Page | Reader question | Standard outline |
| --- | --- | --- |
| Repository README | Is this right for my project? | One-sentence introduction → capabilities and results → shortest runnable path → docs and examples → contributing |
| Docs home | Where do I start? | Introduction → paths by starting point → features → common scenarios → reference and troubleshooting links |
| Get started · tutorial | How do I set up my first cache service? | Outcome → prerequisites → start the service → install the client → connect a project → verify → (clean up) → next step |
| Guide module overview · explanation | How does this feature work? | Problem → visual showing the outcome → how it works → uses and limits → tasks → (related examples) |
| Guide task · how-to | How do I use this in my project? | Goal and expected effect → (prerequisites) → minimal configuration and steps → verify → (common adjustments and advanced examples) |
| End-to-end example · tutorial or how-to | What does the complete solution look like? | Goal → visual and reading cue → shortest steps to reproduce → verify → (interpretation, adaptations, cleanup, resources) |
| Deployment and operations example · how-to | How do I deploy and maintain it? | Goal → visual of the deployed system → requirements → deployment steps → service checks → (routine maintenance and configuration) |
| Technical reference | What does this setting mean? | Scope → index by category → consistent fields → value rules and constraints |
| Troubleshooting · how-to | How do I recover? | Observable symptom → checks → causes and remedies → verify recovery → (related docs) |

### Distinguish modules from tasks

- **Name module overviews after the feature**, such as “Remote cache”, “Remote compilation”, “Build observability” or “Build workflow”. Make the module title clickable. Use a diagram and cause and effect to explain what readers observe. Link to tasks from this overview. Keep explanations within the module.
- **Start task titles with a verb**, such as “Connect to a remote cache”, “Offload a package” or “Limit parallel compilation of large packages”. Open with the situation, goal and expected result. Keep information that changes what readers do, expect or check when things go wrong.
- **Keep simple demonstrations with the task.** Show two runners reusing cached outputs in “Connect to a remote cache”. Use Examples for deployments, operations, CI integration, advanced analysis and scenarios spanning features. Several guides can link to the same example at the relevant step.
- **Offer depth as needed.** Explain essential settings beside the step and keep full definitions in Reference. Give one initial check and a link to the relevant troubleshooting section. Keep historical decisions in [ADRs](adr/). Preserve existing paths where possible and update entry points and anchors when moving pages. Avoid empty categories and duplicate pages.

### Reference fields

| Subject | Fields in order |
| --- | --- |
| Environment variable | Name, type, default, effect, applicable process |
| Command line | Syntax, arguments, default behavior, exit codes |
| HTTP API | Method, path, authentication, request, response, error codes |
| Prometheus metric | Name, type, unit, labels, meaning |
| Tracing | Span name, attributes, types, conditions for emission |
| Cache statistics | Field, meaning, scope of the count |

Keep table cells short. Give complex value rules, compatibility notes and exceptions their own subsections below the relevant table.

## Write reproducible steps

Run demonstrations locally by default and bind the service to `127.0.0.1`. State any environment requirements for real CI or multi-host scenarios. Give readers one complete path. Identify the working directory, tool versions, values to replace and expected result of each key step.

For platform-specific installation or environment commands, use a VitePress `::: code-group` with `sh [Linux / macOS]` and `powershell [Windows]` in that order. The theme synchronizes this pair across the page and remembers the selection. Show common commands and identical output once. State any platform restrictions. See [Get started](en/getting-started.md).

Document current behavior and keep migration history in the changelog. Set one variable per line in the same order on both platforms before running the command. Use `export` on Linux and macOS and `$env:` on Windows. In PowerShell, use `iwr` for requests and reserve `iex` for trusted installer scripts.

Prefer environment variables so readers can keep their build commands and existing flags. Show operations with different purposes separately. The following example assumes a POSIX shell in a Go module, an installed client and a running service. Use a fresh shell and close it to discard these settings.

```sh
export GOCACHEPROG="gobuildd prog"
export GOBUILDD_URL=http://127.0.0.1:8080
export GOFLAGS="$(go env GOFLAGS) -trimpath"
export GOBUILDD_SHARE=0
cache_dir="$(mktemp -d)"
```

> [!NOTE]
> For a separate server, set `GOBUILDD_URL` to an HTTPS endpoint reachable from the runner and supply `GOBUILDD_TOKEN` through a secret manager. Configure access controls and persistent storage on the server.

**First build.** Start with an empty directory. If the server cache is also empty, check that uploads succeed.

```console
$ export GOBUILDD_DIR="$cache_dir/first"
$ go build ./...
gobuildd: get=1 hit_local=0 hit_remote=0 miss=1 put=3 upload_ok=3 upload_fail=0 ...
```

**Second build.** Switch to another empty directory. With `hit_local=0` and `hit_remote>0`, the client retrieved outputs from the server.

```console
$ export GOBUILDD_DIR="$cache_dir/second"
$ go build ./...
gobuildd: get=3 hit_local=0 hit_remote=2 miss=1 put=1 upload_ok=0 upload_fail=0 ...
```

These excerpts came from a small single-package module on Windows with Go 1.25.12 and an initially empty local server. Counts vary by project. A warm server can serve hits on the first build. An `ok` from `/healthz` confirms reachability only. If there are no remote hits, check `upload_fail` on the first run, then see [No remote hits](en/troubleshooting.md#no-remote-hits).

### Alerts

Place GitHub-style alerts such as `> [!NOTE]` near the affected step. Keep required actions in the instructions. Put risk warnings before the command.

| Type | Use for |
| --- | --- |
| `NOTE` | Environment differences and changes for a separate server |
| `TIP` | Optional improvements and shortcuts |
| `IMPORTANT` | Conditions for success, such as matching toolchain patch versions |
| `WARNING` | Security risks or data loss, such as removing a volume |

## Show the outcome

See the [illustration style guide](assets/STYLE.md) for the palette, Gopher design and symbols for build nodes, packages and traces.

**Include at least one visual in every standalone example, including deployment and operations, and every core guide module overview.** Place it after the goal and before the main steps. Add a sentence or two explaining where to look and what to conclude. Use visuals on task pages as needed.

- Choose a real screenshot, SVG, Mermaid flowchart or sequence diagram, timeline or comparison chart to suit the result. A deployment diagram should show which components connect to each other. A trace should draw attention to the relevant stages.
- Distinguish illustrations from measurements. For measurements, identify the environment, workload, cache state and scope. Specify whether a time covers one build stage or the whole pipeline. Avoid promising a fixed speedup.
- Add alt text to images and describe diagrams in words. Redact secrets, internal addresses and other sensitive details. Check light and dark themes. Share assets across languages when practical.

## Include code and output

Maintain complete runnable files in the repository's [examples/](../examples/) directory. Both languages import the same source through VitePress. Place a [link to the full file on GitHub](https://github.com/yanang007/gobuildd/blob/master/examples/build-tracing/single-job/ci/build-and-lint.sh) beside the code. GitHub leaves VitePress imports unexpanded when rendering Markdown. Use standard GitHub Markdown in the root READMEs.

| Size | Default presentation |
| --- | --- |
| 1–30 lines | Show the whole file |
| 31–60 lines | Prefer the whole file with key lines highlighted |
| Over 60 lines | Show the key excerpt and let readers expand the full file in place |
| Multiple files or platforms | Show the layout and core files, collapse supporting files and use tabs for alternatives |

Treat line counts as guidance. Readers should be able to finish the task on the page. Use `sh` or `powershell` for copyable commands and `console` to show a command with its output. Quote only the portions of long logs that support the conclusion, mark omissions with `...` and link to the full data. Offer downloads for large generated files.

### VitePress import examples

`@` points to `docs/`. Choose the appropriate form below. With `<<<`, `{15-16}` highlights two lines in the full file. In a code fence, `@include` with `{15,16}` extracts only those two lines.

````md
<<< @/../examples/remote-cache/run.sh

<<< @/../examples/build-tracing/single-job/ci/build-and-lint.sh{15-16}

```sh
<!-- @include: @/../examples/build-tracing/single-job/ci/build-and-lint.sh{15,16} -->
```

::: details View the complete configuration

<<< @/../examples/docker-compose/compose.yaml

:::
````

Prefer [named regions](https://vitepress.dev/guide/markdown#import-code-snippets) for frequently edited snippets. For example, after adding `# region build` and `# endregion build` to a shell script, append `#build` to the import path. Inspect the rendered result. A missing region can cause the whole file to appear.

## Maintain and review both languages

Update matching relative paths in [en/](en/) and [zh-CN/](zh-CN/) in the same change. Keep the root READMEs and these style guides paired too. Match goals, steps, settings, warnings and results while writing idiomatically in each language. Use relative links with the `.md` extension, GitHub-compatible headings and the correct anchors for each language on published pages.

Add pages to [.vitepress/config.mts](.vitepress/config.mts). Keep shared trace output under [assets/examples/](assets/examples/). [assets/logo.svg](assets/logo.svg) supplies the navigation logo and favicon. `assets/header.svg` embeds its vector paths for GitHub rendering.

### Before merging

- [ ] The title and opening state the goal. The page follows its outline and readers can start without studying an option table.
- [ ] Run the commands in order. Check the working directory, versions, substitutions, risks and cleanup.
- [ ] Readers can recognize success and find an initial check and a specific troubleshooting link on failure.
- [ ] Each example and core module overview illustrates its outcome. Measurements include the conditions of the run.
- [ ] Preview both translations. Check imported snippets, full source links, captions and what readers actually find at each destination.

## Build and publish

Use Node.js 22.13+ and pnpm 11. From the repository root, install dependencies and start the development server. Stop it before building and previewing the site.

```sh
pnpm --dir docs install --frozen-lockfile
pnpm --dir docs dev
pnpm --dir docs build
pnpm --dir docs preview
```

The build checks bilingual paths and platform commands, generated links, image sources and section anchors. It also tests OTLP file parsing. The content checks above require human review. Run `docker compose -f examples/docker-compose/compose.yaml config --quiet` to validate the monitoring example. The default base path `/` matches the custom domain. To simulate a project subdirectory, set `DOCS_BASE=/gobuildd/` for both build and preview.

Both style guides and the English-only ADRs, research and agent instructions stay outside the published site. The [docs workflow](../.github/workflows/docs.yml) builds pull requests and changes to `master` that match its path filters. Select GitHub Actions as the Pages source in repository settings. Builds for deployment read the base path from Pages. Deployment runs after a successful build on `master`, including manual runs.
