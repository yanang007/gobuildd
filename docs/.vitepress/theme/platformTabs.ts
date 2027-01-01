import { onContentUpdated } from 'vitepress'
import { onMounted, onUnmounted } from 'vue'

const platforms = ['Linux / macOS', 'Windows']
const storageKey = 'gobuildd-docs-platform'

// Keep VitePress's native code groups, including highlighting and copy buttons.
function platformInputs(group: Element) {
  const inputs = Array.from(group.querySelectorAll<HTMLInputElement>(':scope > .tabs > input'))
  const labels = inputs.map(input => input.nextElementSibling?.textContent?.trim())
  return labels.length === 2 && platforms.every(name => labels.includes(name)) ? inputs : []
}

export function usePlatformTabs() {
  let selected = platforms[0]

  function sync() {
    for (const group of document.querySelectorAll('.vp-code-group')) {
      const inputs = platformInputs(group)
      const blocks = group.querySelector(':scope > .blocks')?.children
      if (!blocks || blocks.length !== inputs.length) continue
      inputs.forEach((input, index) => {
        input.checked = input.nextElementSibling?.textContent?.trim() === selected
        blocks[index].classList.toggle('active', input.checked)
      })
    }
  }

  function change(event: Event) {
    const input = event.target
    if (!(input instanceof HTMLInputElement) || !input.checked) return
    const group = input.closest('.vp-code-group')
    if (!group || !platformInputs(group).includes(input)) return
    selected = input.nextElementSibling!.textContent!.trim()
    try { localStorage.setItem(storageKey, selected) } catch { /* Storage disabled */ }
    // Earlier snippets may grow when switching shells. Keep the clicked tab in view.
    const before = group.getBoundingClientRect().top
    sync()
    window.scrollBy({ top: group.getBoundingClientRect().top - before, behavior: 'instant' })
  }

  onContentUpdated(sync)
  onMounted(() => {
    try {
      const saved = localStorage.getItem(storageKey)
      if (saved && platforms.includes(saved)) selected = saved
    } catch { /* Storage disabled */ }
    sync()
    document.addEventListener('change', change)
  })
  onUnmounted(() => document.removeEventListener('change', change))
}
