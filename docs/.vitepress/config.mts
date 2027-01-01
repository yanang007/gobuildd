import { cpSync, readFileSync, writeFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { defineConfig } from 'vitepress'
import { withMermaid } from 'vitepress-plugin-mermaid'
import footnote from 'markdown-it-footnote'

const repo = 'https://github.com/yanang007/gobuildd'
const base = process.env.DOCS_BASE || '/'
const logo = 'data:image/svg+xml;base64,' + readFileSync('assets/logo.svg').toString('base64')

function language(zh: boolean) {
  const root = zh ? '/zh-CN/' : '/en/'
  const item = (path: string, en: string, cn: string) => ({
    text: zh ? cn : en, link: root + path
  })
  const start = item('getting-started', 'Get started', '快速开始')
  const examples = item('examples/README', 'Examples', '示例')
  const config = item('reference/configuration', 'Environment variables', '环境变量')
  const home = item('', 'Overview', '项目介绍')
  const cache = item('guides/remote-cache', 'Remote cache', '远程缓存')
  const deploy = item('deployment/server', 'Deploy a cache server', '部署独立缓存服务')
  const trace = item('examples/build-tracing/single-job', 'Build and lint in one trace', '追踪构建与静态检查')
  const monitor = item('examples/docker-compose', 'Compose and Grafana', '搭建 Grafana 监控环境')
  const help = item('troubleshooting', 'Troubleshooting', '故障排查')
  const group = (en: string, cn: string, items: typeof home[]) => ({
    text: zh ? cn : en, items
  })
  const startGroup = group('Getting started', '入门', [home, start])
  const guides = {
    text: zh ? '使用指南' : 'Guides',
    items: [
      { ...cache, items: [
        item('guides/connect-cache', 'Connect to a remote cache', '接入远程缓存'),
        item('guides/share-cache', 'Reuse the local Go cache', '复用本机 Go 缓存')
      ] },
      { ...item('guides/remote-compilation', 'Remote compilation', '远程编译'), items: [
        item('guides/offload-package', 'Offload a package', '将指定包交给远程编译')
      ] },
      { ...item('guides/build-observability', 'Build observability', '编译可观测性'), items: [
        item('guides/capture-trace', 'Capture a build trace', '采集构建追踪'),
        item('guides/analyze-build', 'Analyze build time', '分析构建耗时'),
        item('guides/export-metrics', 'Export Prometheus metrics', '导出 Prometheus 指标')
      ] },
      { ...item('guides/build-workflow', 'Build workflow', '编译流程'), items: [
        item('guides/serial-packages', 'Limit parallel compilation', '限制大包并行编译')
      ] }
    ]
  }
  const cases = { ...examples, items: [
    group('Deployment and operations', '部署与运维', [
      deploy,
      item('deployment/executor', 'Deploy a remote executor', '部署远程编译服务'),
      item('deployment/docker', 'Run with Docker', '使用 Docker 部署'),
      item('deployment/system-service', 'Manage a system service', '管理系统服务'),
      item('deployment/storage', 'Manage cache storage', '管理缓存空间')
    ]),
    group('CI integration', 'CI 集成', [
      trace, item('examples/build-tracing/multi-job', 'Trace a pipeline', '追踪多任务流水线')
    ]),
    group('Monitoring', '监控与分析', [monitor])
  ] }
  const reference = group('Reference', '技术参考', [
    item('reference/cli', 'Command line', '命令行'), config,
    item('reference/cache', 'Cache behavior and statistics', '缓存行为与统计'),
    item('reference/tracing', 'Trace export and spans', '追踪导出与字段'),
    item('reference/metrics', 'Prometheus metrics', 'Prometheus 指标'),
    item('reference/http-api', 'HTTP API', 'HTTP API')
  ])
  return {
    label: zh ? '简体中文' : 'English',
    lang: zh ? 'zh-CN' : 'en-US',
    link: root,
    themeConfig: {
      nav: [
        { ...start, text: startGroup.text }, { ...cache, text: guides.text },
        examples, { ...config, text: reference.text }, help
      ],
      outline: { label: zh ? '本页目录' : 'On this page' },
      editLink: { pattern: repo + '/edit/master/docs/:path', text: zh ? '在 GitHub 上编辑此页' : 'Edit this page' },
      sidebar: [startGroup, guides, cases, { ...reference, collapsed: true }, help]
    }
  }
}

export default withMermaid(defineConfig({
  title: 'GoBuild.d',
  description: 'Self-hosted caching, compilation and observability for Go builds.',
  base,
  head: [['link', { rel: 'icon', href: logo }]],
  srcExclude: ['README.md', 'README.zh-CN.md', 'assets/STYLE*.md', 'adr/**', 'agents/**', 'research/**'],
  locales: { en: language(false), 'zh-CN': language(true) },
  themeConfig: {
    nav: language(false).themeConfig.nav,
    logo,
    socialLinks: [{ icon: 'github', link: repo }],
    search: { provider: 'local' }
  },
  markdown: { config: md => md.use(footnote) },
  buildEnd(site) {
    // Existing example bookmarks now lead to the corresponding guide task.
    const moved = {
      'remote-cache': 'connect-cache',
      'remote-compilation': 'offload-package',
      'serial-compilation': 'serial-packages'
    }
    for (const lang of ['en', 'zh-CN']) {
      for (const [from, to] of Object.entries(moved)) {
        const target = `../guides/${to}.html`
        writeFileSync(resolve(site.outDir, lang, 'examples', from + '.html'),
          `<!doctype html><meta charset="utf-8"><meta http-equiv="refresh" content="0;url=${target}"><a href="${target}">${to}</a>`)
      }
    }
    // Frontmatter image URLs are served as written, without Vite asset hashing.
    for (const image of ['remote-cache.svg', 'remote-compilation.svg', 'build-observability.svg', 'build-workflow.svg']) {
      cpSync(resolve('assets', image), resolve(site.outDir, 'assets', image))
    }
    cpSync('assets/examples', resolve(site.outDir, 'assets/examples'), { recursive: true })
  }
}))
