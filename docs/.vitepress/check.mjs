import { existsSync, readFileSync, readdirSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { strict as assert } from 'node:assert'

const output = resolve('.vitepress/dist')
const base = process.env.DOCS_BASE || '/'
const pages = dir => readdirSync(dir, { recursive: true }).filter(p => p.endsWith('.md')).sort()
const en = pages('en')
assert.deepEqual(pages('zh-CN'), en, 'English and Chinese page paths must match')
const read = file => readFileSync(file, 'utf8')
const origin = 'https://docs.invalid'
const files = readdirSync(output, { recursive: true }).filter(p => p.endsWith('.html'))
const errors = []

// VitePress can silently include the entire file when a named region is missing.
function checkImports(file, markdown) {
  const imports = []
  const importsRE = /(?:^<<<\s+|<!--\s*@include:\s*)([^\s#{]+)(?:#([\w-]+))?(\{[\d,-]+\})?/gm
  for (const [, path, region, lines] of markdown.matchAll(importsRE)) {
    const source = path.startsWith('@/') ? resolve(path.slice(2)) : resolve(dirname(file), path)
    imports.push(relative('.', source) + (region ? '#' + region : '') + (lines || ''))
    if (!existsSync(source)) {
      errors.push(`${file} -> missing source ${path}`)
    } else if (region) {
      const markers = read(source).split(/\r?\n/).map(line =>
        line.trim().replace(/^(?:\/\/|#pragma|#|<!--|\/\*) *#?/, '').replace(/ *(?:-->|\*\/)$/, '')
      )
      const start = markers.indexOf('region ' + region)
      if (start < 0 || !markers.includes('endregion ' + region, start + 1)) {
        errors.push(`${file} -> missing region ${path}#${region}`)
      }
    }
  }
  return imports.sort()
}

const overviews = ['remote-cache', 'remote-compilation', 'build-observability', 'build-workflow']
for (const page of en) {
  const path = page.replaceAll('\\', '/')
  const example = /^(deployment|examples)\//.test(path) && path !== 'examples/README.md'
  const overview = overviews.some(name => path === `guides/${name}.md`)
  const content = ['en', 'zh-CN'].map(lang => {
    const file = join(lang, page)
    const markdown = read(file)
    if (example || overview) {
      const intro = markdown.split(/^(?:<<<|```(?!mermaid))/m)[0]
      if (!/^(?:!\[[^\]]+\]\(|<img\b|```mermaid\b)/m.test(intro)) {
        errors.push(`${file} needs a visual before the first command`)
      }
    }
    const platforms = []
    for (const [, group] of markdown.matchAll(/^::: code-group\r?\n([\s\S]*?)^:::\s*$/gm)) {
      const fences = group.match(/^```\w+ \[.+\]$/gm) || []
      if (fences.some(label => /\[(Windows|Linux|macOS)/.test(label))) {
        assert.deepEqual(fences, ['```sh [Linux / macOS]', '```powershell [Windows]'],
          `Invalid synchronized platform tabs in ${file}`)
        platforms.push(group.replaceAll('\r', '').trim())
      }
    }
    return { imports: checkImports(file, markdown), platforms }
  })
  assert.deepEqual(content[0], content[1], `Imports or platform commands differ in ${page}`)
}

for (const file of files) {
  const url = new URL(base + file.replaceAll('\\', '/'), origin)
  const html = read(join(output, file))
  for (const [, attr] of html.matchAll(/<(?:a|img)\b[^>]*?\s(?:href|src)="([^"]+)"/g)) {
    const link = new URL(attr, url)
    if (link.origin !== origin) continue
    const path = decodeURIComponent(link.pathname)
    let dest = join(output, path.slice(base.length))
    if (path.endsWith('/')) dest = join(dest, 'index.html')
    else if (!existsSync(dest)) dest += '.html'
    const id = decodeURIComponent(link.hash.slice(1))
    if (!path.startsWith(base) || !existsSync(dest) || (id && !read(dest).includes(`id="${id}"`))) {
      errors.push(`${file} -> ${attr}`)
    }
  }
}
const docsSite = 'https://gobuildd.clind.tech/'
for (const path of ['../README.md', '../README.zh-CN.md', '../CHANGELOG.md']) {
  const markdown = read(path)
  const targets = [
    ...markdown.matchAll(/\]\(([^)\s]+)\)/g),
    ...markdown.matchAll(/<img\b[^>]*\bsrc="([^"]+)"/g)
  ]
  for (const [, target] of targets) {
    // Resolve published README links against this build, even under a preview base path.
    if (target.startsWith(docsSite)) {
      const url = new URL(target)
      const html = join(output, decodeURIComponent(url.pathname), url.pathname.endsWith('/') ? 'index.html' : '')
      const id = decodeURIComponent(url.hash.slice(1))
      if (!existsSync(html) || (id && !read(html).includes(`id="${id}"`))) errors.push(`${path} -> ${target}`)
      continue
    }
    if (/^(https?:|#)/.test(target)) continue
    const [file, id] = target.split('#')
    if (!existsSync(join('..', file))) errors.push(`${path} -> ${target}`)
    else if (id && file.startsWith('docs/')) {
      const html = join(output, relative('.', join('..', file)).replace(/\.md$/, '.html'))
      if (!existsSync(html) || !read(html).includes(`id="${id}"`)) errors.push(`${path} -> ${target}`)
    }
  }
}
assert.equal(errors.length, 0, errors.join('\n'))
console.log(`Checked ${en.length} page pairs and links in ${files.length} HTML files.`)
