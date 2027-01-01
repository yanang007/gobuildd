import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { test } from 'node:test'
import { parseTraces, timeline } from './theme/trace.ts'

const span = {
  name: 'build',
  traceId: 'a'.repeat(32),
  spanId: 'b'.repeat(16),
  startTimeUnixNano: '1798745656775898500',
  endTimeUnixNano: '1798745656775898507'
}
const batch = (...spans) => JSON.stringify({ resourceSpans: [{ scopeSpans: [{ spans }] }] })

test('combine out-of-order batches and retries while keeping trace IDs separate', () => {
  const child = {
    ...span, name: 'compile', spanId: 'c'.repeat(16), parentSpanId: span.spanId,
    startTimeUnixNano: '1798745656775898501',
    attributes: [{ key: 'cached', value: { boolValue: false } }]
  }
  const other = { ...span, traceId: 'd'.repeat(32) }
  const traces = parseTraces([batch(child), batch(other, span), '', batch(child)].join('\r\n'))
  assert.equal(traces.size, 2)
  const { rows, duration } = timeline(traces.get(span.traceId))
  assert.equal(duration, 7)
  assert.deepEqual(rows.map(r => [r.name, r.depth, r.offset, r.duration]),
    [['build', 0, 0, 7], ['compile', 1, 1, 6]])
  assert.deepEqual(rows[1].attributes, [['cached', 'false']])
})

test('accept pretty-printed OTLP JSON with a missing parent and zero duration', () => {
  const single = { ...span, parentSpanId: 'c'.repeat(16), endTimeUnixNano: span.startTimeUnixNano }
  const traces = parseTraces(JSON.stringify(JSON.parse(batch(single)), null, 2))
  const { rows, duration } = timeline(traces.get(span.traceId))
  assert.equal(duration, 0)
  assert.equal(rows[0].depth, 0)
})

test('reject empty, truncated and invalid input', () => {
  for (const invalid of [batch(), batch(span) + '\n{', batch({ ...span, endTimeUnixNano: '0' })]) {
    assert.throws(() => parseTraces(invalid))
  }
})

test('four compilers take turns while four ungrouped packages overlap', () => {
  const file = new URL('../assets/examples/build-tracing/serial.json', import.meta.url)
  const [spans] = parseTraces(readFileSync(file, 'utf8')).values()
  const compiles = timeline(spans).rows.filter(row => row.name.startsWith('compile '))
  assert.equal(compiles.length, 8)
  const packages = prefix => [1, 2, 3, 4].map(i =>
    compiles.find(row => row.name === `compile example.org/demo/${prefix}${i}`))
  const serial = packages('serial').sort((a, b) => a.events[0].offset - b.events[0].offset)
  for (const [i, row] of serial.entries()) {
    const [event] = row.events
    assert.equal(event.name, 'compile started')
    assert.equal(event.offset, row.offset + row.beforeStart)
    assert.ok(event.time >= row.start && event.time < row.end)
    if (i) assert.ok(event.time >= serial[i - 1].end)
  }
  // All four free spans overlap the first serialized compile at the same time.
  const free = packages('free')
  const overlap = Math.max(serial[0].events[0].offset, ...free.map(row => row.offset))
  for (const row of free) {
    assert.ok(!row.events.some(event => event.name === 'compile started'))
    assert.ok(!row.attributes.some(([key]) => key === 'gobuildd.serial.wait_ms'))
  }
  assert.ok([serial[0], ...free].every(row => overlap < row.offset + row.duration))
})
