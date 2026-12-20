// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { type EventSourceLike, type LiveEvent, type LiveStatus, LiveUpdates } from './live'

class FakeSource implements EventSourceLike {
  readyState = 0
  onerror: ((ev: Event) => void) | null = null
  closed = false
  private listeners = new Map<string, ((ev: MessageEvent) => void)[]>()
  addEventListener(type: string, fn: (ev: MessageEvent) => void) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), fn])
  }
  close() {
    this.closed = true
    this.readyState = 2
  }
  emit(type: string, data: unknown = {}) {
    this.readyState = 1
    for (const fn of this.listeners.get(type) ?? []) fn(new MessageEvent(type, { data: JSON.stringify(data) }))
  }
  fail(closed: boolean) {
    this.readyState = closed ? 2 : 0
    this.onerror?.(new Event('error'))
  }
}

function setHidden(hidden: boolean) {
  Object.defineProperty(document, 'hidden', { configurable: true, get: () => hidden })
  document.dispatchEvent(new Event('visibilitychange'))
}

function setup() {
  const sources: FakeSource[] = []
  const events: LiveEvent[] = []
  const statuses: LiveStatus[] = []
  const live = new LiveUpdates({
    onEvent: (e) => events.push(e),
    onStatus: (s) => statuses.push(s),
    createSource: () => {
      const s = new FakeSource()
      sources.push(s)
      return s
    },
    pollMs: 1000,
    hiddenGraceMs: 5000,
    sseRetryMs: 60_000,
  })
  return { live, sources, events, statuses, last: () => sources[sources.length - 1] }
}

beforeEach(() => {
  vi.useFakeTimers()
  setHidden(false)
  Object.defineProperty(navigator, 'onLine', { configurable: true, get: () => true })
})
afterEach(() => vi.useRealTimers())

describe('LiveUpdates', () => {
  it('forwards stream events and reports live status', () => {
    const { live, events, statuses, last } = setup()
    live.start()
    last().emit('ready', { address_ids: ['m1'] })
    last().emit('message', { kind: 'message', address_id: 'm1', message_id: 'x' })
    last().emit('changed', { kind: 'changed', address_id: 'm1' })
    last().emit('message', 'garbage')
    expect(statuses).toEqual(['connecting', 'live'])
    expect(events).toEqual([
      { kind: 'message', addressId: 'm1', messageId: 'x' },
      { kind: 'changed', addressId: 'm1' },
    ])
    live.stop()
    expect(last().closed).toBe(true)
  })

  it('falls back to polling when the server refuses the stream, then retries it', () => {
    const { live, sources, events, statuses, last } = setup()
    live.start()
    last().fail(true)
    expect(statuses.at(-1)).toBe('polling')
    vi.advanceTimersByTime(3000)
    expect(events.filter((e) => e.kind === 'resync')).toHaveLength(3)
    vi.advanceTimersByTime(60_000)
    expect(sources).toHaveLength(2)
    last().emit('ready')
    expect(statuses.at(-1)).toBe('live')
    const polls = events.length
    vi.advanceTimersByTime(5000)
    expect(events.length).toBe(polls + 0) // polling stopped once live
    live.stop()
  })

  it('tolerates transient errors but polls after repeated failures', () => {
    const { live, statuses, last } = setup()
    live.start()
    last().emit('ready')
    last().fail(false)
    expect(statuses.at(-1)).toBe('reconnecting')
    last().fail(false)
    last().fail(false)
    expect(statuses.at(-1)).toBe('polling')
    live.stop()
  })

  it('resyncs after a reconnect so missed messages appear', () => {
    const { live, events, last } = setup()
    live.start()
    last().emit('ready')
    last().fail(false)
    last().emit('ready')
    expect(events).toEqual([{ kind: 'resync' }])
    live.stop()
  })

  it('disconnects hidden tabs after a grace period and resyncs when shown', () => {
    const { live, sources, events, statuses, last } = setup()
    live.start()
    last().emit('ready')
    setHidden(true)
    vi.advanceTimersByTime(4000)
    expect(last().closed).toBe(false) // brief tab switch keeps the stream
    setHidden(false)
    setHidden(true)
    vi.advanceTimersByTime(5000)
    expect(last().closed).toBe(true)
    expect(statuses.at(-1)).toBe('paused')
    vi.advanceTimersByTime(600_000)
    expect(sources).toHaveLength(1) // nothing reconnects while hidden
    setHidden(false)
    expect(events.at(-1)).toEqual({ kind: 'resync' })
    expect(sources).toHaveLength(2)
    live.stop()
  })

  it('stops while offline and resumes when back online', () => {
    const { live, statuses, sources, last } = setup()
    live.start()
    window.dispatchEvent(new Event('offline'))
    expect(last().closed).toBe(true)
    expect(statuses.at(-1)).toBe('offline')
    window.dispatchEvent(new Event('online'))
    expect(sources).toHaveLength(2)
    live.stop()
  })

  it('restart reconnects with a fresh stream', () => {
    const { live, sources } = setup()
    live.start()
    live.restart()
    expect(sources).toHaveLength(2)
    expect(sources[0].closed).toBe(true)
    live.stop()
  })
})
