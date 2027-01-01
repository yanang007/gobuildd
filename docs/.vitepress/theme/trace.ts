export interface Span {
  id: string
  parent: string
  name: string
  start: bigint
  end: bigint
  failed: boolean
  attributes: [string, string][]
  events: { name: string, time: bigint, attributes: [string, string][] }[]
}

type Attributes = { key: string, value: Record<string, unknown> }[]

function readAttributes(attributes: Attributes = []): Span['attributes'] {
  return attributes.map(({ key, value }) => [String(key), String(Object.values(value)[0])])
}

function timestamp(value: string) {
  if (typeof value !== 'string' || !/^\d{1,20}$/.test(value)) throw Error('Invalid timestamp')
  return BigInt(value)
}

interface OtlpSpan {
  spanId: string
  parentSpanId?: string
  name: string
  startTimeUnixNano: string
  endTimeUnixNano: string
  attributes?: Attributes
  events?: { name: string, timeUnixNano: string, attributes?: Attributes }[]
  status?: { code?: number, message?: string }
}

function readSpan(raw: OtlpSpan): Span {
  const start = timestamp(raw.startTimeUnixNano)
  const end = timestamp(raw.endTimeUnixNano)
  if (end < start || !raw.name || typeof raw.name !== 'string') throw Error('Invalid span')
  const attributes = readAttributes(raw.attributes)
  if (raw.status?.message) attributes.push(['status.message', String(raw.status.message)])
  return {
    id: raw.spanId, parent: raw.parentSpanId || '', name: raw.name, start, end,
    failed: raw.status?.code === 2, attributes,
    events: (raw.events ?? []).map(event => ({
      name: String(event.name), time: timestamp(event.timeUnixNano),
      attributes: readAttributes(event.attributes)
    })).sort((a, b) => Number(a.time - b.time))
  }
}

// One OTLP JSON request, or a JSONL stream of export batches (including retries).
export function parseTraces(text: string) {
  const traces = new Map<string, Map<string, Span>>()
  let batches
  try {
    batches = [JSON.parse(text)]
  } catch {
    batches = text.split(/\r?\n/).filter(line => line.trim()).map(line => JSON.parse(line))
  }
  for (const batch of batches) {
    for (const resource of batch.resourceSpans) {
      for (const scope of resource.scopeSpans) {
        for (const raw of scope.spans) {
          const { traceId, spanId } = raw
          if (typeof traceId !== 'string' || !/^[a-f0-9]{32}$/i.test(traceId) ||
              typeof spanId !== 'string' || !/^[a-f0-9]{16}$/i.test(spanId) ||
              (raw.parentSpanId && typeof raw.parentSpanId !== 'string')) throw Error('Invalid ID')
          if (!traces.has(traceId)) traces.set(traceId, new Map())
          traces.get(traceId)!.set(spanId, readSpan(raw))
        }
      }
    }
  }
  if (!traces.size) throw Error('No spans')
  return traces
}

export function timeline(spans: Map<string, Span>) {
  const ordered = [...spans.values()].sort((a, b) => Number(a.start - b.start))
  const start = ordered[0].start
  let end = start
  const rows = ordered.map(span => {
    if (span.end > end) end = span.end
    let depth = 0
    let parent = spans.get(span.parent)
    // Bound indentation even for incomplete or cyclic parent chains.
    while (parent && depth < 5) {
      depth++
      parent = spans.get(parent.parent)
    }
    const events = span.events.map(event => ({ ...event, offset: Number(event.time - start) }))
    const started = events.find(event => event.name === 'compile started' &&
      event.time >= span.start && event.time <= span.end)
    const beforeStart = started ? Number(started.time - span.start) : 0
    return { ...span, events, beforeStart, depth, offset: Number(span.start - start), duration: Number(span.end - span.start) }
  })
  return { rows, duration: Number(end - start) }
}
