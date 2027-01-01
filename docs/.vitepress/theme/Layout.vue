<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch, watchEffect } from 'vue'
import { useData, withBase } from 'vitepress'
import DefaultTheme, { VPLink } from 'vitepress/theme'

interface HomeModule {
  title: string
  details: string
  link: string
  illustration: { src: string, alt: string }
}

const { frontmatter } = useData()
const modules = computed<HomeModule[]>(() => frontmatter.value.modules ?? [])
const active = ref(0)
const hovered = ref(false)
const focused = ref(false)
const paused = ref(false)
const hidden = ref(true)
const playbackLabel = computed(() => paused.value ? 'Play slideshow' : 'Pause slideshow')
const intervalMs = 5000
let motion: MediaQueryList

function updateVisibility() {
  hidden.value = document.hidden
}

function updateMotion(event: MediaQueryListEvent) {
  if (event.matches) paused.value = true
}

onMounted(() => {
  motion = window.matchMedia('(prefers-reduced-motion: reduce)')
  paused.value = motion.matches
  updateVisibility()
  motion.addEventListener('change', updateMotion)
  document.addEventListener('visibilitychange', updateVisibility)
})

onUnmounted(() => {
  motion.removeEventListener('change', updateMotion)
  document.removeEventListener('visibilitychange', updateVisibility)
})

watch(modules, () => {
  hovered.value = focused.value = false
  active.value = 0
})

watchEffect(onCleanup => {
  const count = modules.value.length
  if (count < 2 || hidden.value || paused.value || hovered.value || focused.value) return
  const next = (active.value + 1) % count
  const timer = window.setTimeout(() => { active.value = next }, intervalMs)
  onCleanup(() => window.clearTimeout(timer))
})
</script>

<template>
  <DefaultTheme.Layout>
    <template v-if="modules.length" #home-hero-image>
      <div class="illustrations">
        <img v-for="({ illustration }, index) in modules" :key="illustration.src"
          :src="withBase(illustration.src)" :alt="illustration.alt"
          :aria-hidden="active !== index" :class="{ visible: active === index }">
        <div class="picker" role="group" aria-label="Preview a module">
          <button v-for="(item, index) in modules" :key="item.link"
            :aria-label="item.title" :aria-pressed="active === index"
            @click="active = index"></button>
          <button :aria-label="playbackLabel" :title="playbackLabel" @click="paused = !paused">
            <svg width="16" height="16" viewBox="0 0 16 16" fill="currentColor" aria-hidden="true">
              <path v-if="paused" d="M4 2 14 8 4 14Z" />
              <path v-else d="M3 2h4v12H3zM9 2h4v12H9z" />
            </svg>
          </button>
        </div>
      </div>
    </template>
    <template v-if="modules.length" #home-features-before>
      <nav class="modules" aria-label="Build modules" @pointerleave="hovered = false">
        <VPLink v-for="(item, index) in modules" :key="item.link"
          class="module" :class="{ active: active === index }" :href="item.link"
          @pointerenter="hovered = true; active = index"
          @focus="focused = true; active = index" @blur="focused = false">
          <h2>{{ item.title }}</h2>
          <p>{{ item.details }}</p>
        </VPLink>
      </nav>
    </template>
  </DefaultTheme.Layout>
</template>

<style scoped>
.illustrations {
  position: absolute;
  inset: 0;
  display: grid;
  place-items: center;
}
.illustrations img {
  position: absolute;
  width: 62%;
  opacity: 0;
  transition: opacity .18s ease;
}
.illustrations img.visible { opacity: 1; }
.picker { display: flex; position: absolute; top: 81%; }
.picker button { display: grid; place-items: center; width: 32px; height: 36px; color: var(--vp-c-text-2); }
.picker button:hover { color: var(--vp-c-brand-1); }
.picker button[aria-pressed]::after {
  content: '';
  width: 8px;
  height: 8px;
  border-radius: 50%;
  background: var(--vp-c-text-3);
}
.picker button[aria-pressed=true]::after { background: var(--vp-c-brand-1); }
.modules {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 16px;
  max-width: 1280px;
  padding: 0 64px;
  margin: 0 auto;
}
.module {
  padding: 24px;
  border-radius: 12px;
  border: 1px solid transparent;
  background: var(--vp-c-bg-soft);
  transition: border-color .18s, background-color .18s;
}
.module.active {
  border-color: var(--vp-c-brand-2);
  background: var(--vp-c-brand-soft);
}
.module h2 { font-weight: 600; line-height: 24px; }
.module.active h2 { color: var(--vp-c-brand-1); }
.module p { margin-top: 8px; color: var(--vp-c-text-2); line-height: 24px; font-size: 14px; }
@media (min-width: 960px) {
  :global(.VPHomeHero .image-container) { transform: none; }
  :global(.VPHome .VPHomeHero) { padding-bottom: 88px; }
  .illustrations img { width: min(100%, 380px); }
  .picker { top: calc(50% + 190px); }
}
@media (max-width: 959px) {
  :global(.VPHomeHero .image) { margin-bottom: -10px; }
  .modules { grid-template-columns: repeat(2, minmax(0, 1fr)); padding: 0 48px; }
}
@media (max-width: 639px) {
  .modules { grid-template-columns: 1fr; padding: 0 24px; }
}
@media (hover: none) {
  .picker button { width: 40px; height: 40px; }
}
@media (prefers-reduced-motion: reduce) {
  .illustrations img, .module { transition: none; }
}
</style>
