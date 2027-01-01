<script setup lang="ts">
import { computed, ref, shallowRef, watch } from 'vue'
import { useData } from 'vitepress'
import { parseTraces, timeline } from './trace'

const props = defineProps<{ sample: string, groupCompiles?: boolean }>()
const { lang } = useData()
const t = (zh: string, en: string) => lang.value === 'zh-CN' ? zh : en
const demo = parseTraces(props.sample)
const traces = shallowRef(demo)
const ids = computed(() => [...traces.value.keys()])
const traceId = ref(ids.value[0])
const trace = computed(() => timeline(traces.value.get(traceId.value)!))
const filename = ref('')
const error = ref('')
const fileInput = ref<HTMLInputElement>()
const query = ref('')
const page = ref(0)
const selected = ref('')
const pageSize = 50
const cacheReadWrite = /^cache (get|put)$/
const showCache = ref(false)
const hasCache = computed(() => trace.value.rows.some(row => cacheReadWrite.test(row.name)))
const filtered = computed(() => {
  const term = query.value.toLowerCase().trim()
  const rows = trace.value.rows.filter(row => {
    if (!term) return showCache.value || !cacheReadWrite.test(row.name)
    return [row.name, row.id, ...row.attributes.flat(), ...row.events.map(event => event.name)]
      .some(value => value.toLowerCase().includes(term))
  })
  // Group the demo by compiler start order. Keep imported traces chronological.
  if (!props.groupCompiles || filename.value || showCache.value) return rows
  const other = [], serial = [], free = []
  for (const row of rows) {
    if (!row.name.startsWith('compile ')) other.push(row)
    else if (row.events.some(event => event.name === 'compile started')) serial.push(row)
    else free.push(row)
  }
  serial.sort((a, b) => (a.offset + a.beforeStart) - (b.offset + b.beforeStart))
  return [...other, ...serial, ...free]
})
const pages = computed(() => Math.ceil(filtered.value.length / pageSize))
const visible = computed(() => filtered.value.slice(page.value * pageSize, (page.value + 1) * pageSize))
const detail = computed(() => visible.value.find(row => row.id === selected.value))

watch(trace, () => {
  query.value = ''
  showCache.value = trace.value.rows.every(row => cacheReadWrite.test(row.name))
})
watch(filtered, () => { page.value = 0 })
watch(visible, () => { selected.value = '' })

function display(data = demo, name = '') {
  traces.value = data
  traceId.value = ids.value[0]
  filename.value = name
  error.value = ''
}

async function openFile() {
  const input = fileInput.value!
  const file = input.files?.[0]
  if (!file) return
  input.value = ''
  if (file.size > 32 * 1024 * 1024) {
    error.value = t('请打开不超过 32 MiB 的文件。', 'Open a file up to 32 MiB.')
    return
  }
  try {
    display(parseTraces(await file.text()), file.name)
  } catch {
    error.value = t('无法读取追踪。请选择 GoBuild.d 导出的 OTLP JSON 或 JSONL 文件。',
      'Could not read the trace. Choose an OTLP JSON or JSONL file exported by GoBuild.d.')
  }
}

function time(ns: number) {
  if (ns === 0) return '0'
  if (ns < 1000) return ns + ' ns'
  if (ns < 1e6) return (ns / 1000).toFixed(1) + ' µs'
  if (ns < 1e9) return (ns / 1e6).toFixed(2) + ' ms'
  return (ns / 1e9).toFixed(2) + ' s'
}

function percent(ns: number) {
  return ns / (trace.value.duration || 1) * 100 + '%'
}
</script>

<template>
  <section class="viewer" :aria-label="t('追踪查看器', 'Trace viewer')">
    <div class="tools">
      <strong>{{ filename || t('示例构建', 'Example build') }} · {{ time(trace.duration) }}</strong>
      <input ref="fileInput" hidden type="file" accept=".json,.jsonl,.ndjson" @change="openFile">
      <button v-if="filename" @click="display()">{{ t('恢复示例', 'Reset sample') }}</button>
      <button class="open" @click="fileInput?.click()">{{ t('打开本地文件', 'Open local file') }}</button>
    </div>
    <div v-if="error" role="alert">{{ error }}</div>
    <label v-if="ids.length > 1" class="tools">Trace ID
      <select v-model="traceId">
        <option v-for="id in ids" :key="id">{{ id }}</option>
      </select>
    </label>
    <div class="tools">
      <input v-model="query" type="search" :aria-label="t('搜索全部 span', 'Search all spans')"
        :placeholder="t('搜索名称、事件、ID 或属性', 'Search name, event, ID or attribute')">
      <label v-if="hasCache && !query.trim()">
        <input v-model="showCache" type="checkbox"> {{ t('显示缓存读写', 'Show cache reads and writes') }}
      </label>
    </div>
    <div class="row scale">
      <span>{{ filtered.length }} / {{ trace.rows.length }} spans</span>
      <span class="axis"><span>0</span><span>{{ time(trace.duration) }}</span></span>
      <span>{{ t('耗时', 'Duration') }}</span>
    </div>
    <div class="rows" :class="{ expanded: groupCompiles && !filename && !showCache }" :key="page">
      <button v-for="row in visible" :key="row.id" class="row" :title="row.name"
        :class="{ failed: row.failed }" :aria-expanded="row.id === selected"
        @click="selected = row.id === selected ? '' : row.id">
        <span class="label" :style="{ paddingLeft: row.depth * 10 + 'px' }">
          <span class="name">{{ row.failed ? '⚠ ' : '' }}{{ row.name }}</span>
          <span v-if="row.events.length" class="event">
            <span class="diamond"></span>{{ row.events[0].name }} · {{ time(row.events[0].offset) }}
            <span v-if="row.events.length > 1"> (+{{ row.events.length - 1 }})</span>
          </span>
        </span>
        <span class="track">
          <span v-if="row.beforeStart" class="bar pending"
            :style="{ left: percent(row.offset), width: percent(row.beforeStart) }"></span>
          <span class="bar" :class="{ cache: row.name.startsWith('cache ') || row.name === 'gocacheprog' }"
            :style="{ left: percent(row.offset + row.beforeStart), width: percent(row.duration - row.beforeStart) }"></span>
          <span v-for="(event, index) in row.events" :key="index" class="diamond"
            :title="event.name + ' · ' + time(event.offset)"
            :style="{ left: percent(Math.min(trace.duration, Math.max(0, event.offset))) }"></span>
        </span>
        <span>{{ time(row.duration) }}</span>
      </button>
      <div v-if="!visible.length" class="tools">{{ t('没有匹配的 span', 'No matching spans') }}</div>
    </div>
    <div v-if="pages > 1" class="tools">
      <button :disabled="page === 0" @click="page--">{{ t('上一页', 'Previous') }}</button>
      {{ page + 1 }} / {{ pages }}
      <button :disabled="page + 1 === pages" @click="page++">{{ t('下一页', 'Next') }}</button>
    </div>
    <div v-if="detail" class="detail">
      <strong>{{ detail.name }} · {{ time(detail.duration) }}</strong>
      <div>{{ t('开始', 'Start') }} {{ time(detail.offset) }} · {{ t('结束', 'End') }} {{ time(detail.offset + detail.duration) }}</div>
      <div>Trace ID · {{ traceId }}</div>
      <div>Span ID · {{ detail.id }}</div>
      <div v-if="detail.parent">Parent ID · {{ detail.parent }}</div>
      <div v-if="detail.events.length" class="events">
        <strong>{{ t('事件 · 相对追踪起点', 'Events · from trace start') }}</strong>
        <div v-for="(event, index) in detail.events" :key="index">
          <span class="diamond"></span>{{ time(event.offset) }} · {{ event.name }}
          <span> ({{ t('距 span 开始', 'from span start') }} {{ time(Number(event.time - detail.start)) }})</span>
          <div v-for="([key, value], i) in event.attributes" :key="i">{{ key }} · {{ value }}</div>
        </div>
      </div>
      <div v-for="([key, value], index) in detail.attributes" :key="index">
        {{ key }} · {{ value }}
      </div>
    </div>
  </section>
</template>

<style scoped>
.viewer {
  margin: 16px 0;
  padding: 14px;
  border: 1px solid var(--vp-c-divider);
  border-radius: 12px;
  font-size: 14px;
  line-height: 1.6;
  overflow-wrap: anywhere;
}
.tools, .axis { display: flex; align-items: center; justify-content: space-between; }
.tools { flex-wrap: wrap; gap: 10px; margin-bottom: 10px; }
.tools strong { flex: 1; min-width: 120px; }
.tools button { color: var(--vp-c-brand-1); font-weight: 600; }
.tools .open { padding: 6px 12px; color: #fff; background: var(--vp-c-brand-3); border-radius: 8px; }
.tools button:hover { text-decoration: underline; }
.tools button:disabled { opacity: .5; cursor: default; }
input[type=search], select {
  min-width: 120px;
  flex: 1;
  background: var(--vp-c-bg-soft);
  border: 1px solid var(--vp-c-divider);
  padding: 5px 8px;
  border-radius: 6px;
}
input[type=checkbox] { accent-color: var(--vp-c-brand-1); vertical-align: middle; }
.viewer :focus-visible { outline: 2px solid var(--vp-c-brand-1); outline-offset: -2px; }
.rows { max-height: 340px; overflow: auto; }
.rows.expanded { max-height: none; }
.row {
  display: grid;
  grid-template-columns: 43% 1fr 74px;
  gap: 8px;
  width: 100%;
  padding: 0 4px;
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  text-align: right;
  align-items: center;
  border-top: 1px solid var(--vp-c-divider);
}
.row > :first-child { text-align: left; }
.scale { padding-block: 6px; color: var(--vp-c-text-2); }
.label { min-width: 0; padding-block: 5px; }
.name, .event { display: block; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.name { font-family: var(--vp-font-family-mono); }
.event { color: var(--vp-c-text-2); }
.events { margin: 8px 0; }
.diamond {
  display: inline-block;
  width: 9px;
  height: 9px;
  margin: 0 7px 0 2px;
  transform: rotate(45deg);
  background: var(--vp-c-warning-1);
}
.track .diamond {
  position: absolute;
  top: 50%;
  margin: 0;
  transform: translate(-50%, -50%) rotate(45deg);
  outline: 2px solid var(--vp-c-bg);
}
.track {
  position: relative;
  align-self: stretch;
  min-height: 34px;
  background: linear-gradient(90deg, var(--vp-c-divider) 1px, transparent 1px) 0 0 / 25% 100%;
}
.bar { position: absolute; top: calc(50% - 6px); height: 12px; min-width: 2px; border-radius: 3px; background: var(--vp-c-brand-1); }
.bar.pending { opacity: .25; }
.bar.cache { background: var(--vp-c-purple-1); }
.failed, [role=alert] { color: var(--vp-c-danger-1); }
.failed .bar { background: currentColor; }
.row:hover, .row[aria-expanded=true] { background: var(--vp-c-brand-soft); }
.detail { padding: 10px; background: var(--vp-c-bg-soft); font: 12px/1.7 var(--vp-font-family-mono); }
@media (max-width: 600px) {
  .viewer { padding: 10px; }
  .row { grid-template-columns: 1fr 70px; }
  .row > :first-child { grid-column: 1 / -1; }
  .row:not(.scale) { gap: 0; padding-top: 4px; }
  .track { min-height: 26px; }
}
</style>
