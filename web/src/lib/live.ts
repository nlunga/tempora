// Live inbox updates.
//
// Prefers one Server-Sent Events stream for all of the browser's mailboxes
// (GET /api/v1/events). Falls back to polling when the stream is refused or
// keeps failing, and retries the stream later. Nothing stays connected for
// an inactive visitor: a hidden tab is paused after a short grace period
// and the browser being offline stops all activity. Whenever updates may
// have been missed (reconnect, tab shown again), a "resync" event asks the
// page to refetch.

export type LiveStatus = 'connecting' | 'live' | 'reconnecting' | 'polling' | 'paused' | 'offline'

export type LiveEvent =
  | { kind: 'message'; addressId: string; messageId?: string }
  | { kind: 'changed'; addressId: string }
  | { kind: 'resync' }

/** The subset of EventSource this module uses (replaceable in tests). */
export interface EventSourceLike {
  readonly readyState: number
  onerror: ((ev: Event) => void) | null
  addEventListener(type: string, listener: (ev: MessageEvent) => void): void
  close(): void
}

export interface LiveOptions {
  onEvent: (e: LiveEvent) => void
  onStatus: (s: LiveStatus) => void
  url?: string
  createSource?: (url: string) => EventSourceLike
  pollMs?: number
  hiddenGraceMs?: number
  sseRetryMs?: number
  maxStreamErrors?: number
}

const CLOSED = 2

export class LiveUpdates {
  private readonly o: Required<LiveOptions>
  private source: EventSourceLike | null = null
  private pollTimer: ReturnType<typeof setInterval> | null = null
  private sseRetryTimer: ReturnType<typeof setTimeout> | null = null
  private hiddenTimer: ReturnType<typeof setTimeout> | null = null
  private status: LiveStatus | null = null
  private streamErrors = 0
  private connectedBefore = false
  private running = false

  constructor(opts: LiveOptions) {
    this.o = {
      url: '/api/v1/events',
      createSource: (url) => new EventSource(url, { withCredentials: true }),
      pollMs: 15_000,
      hiddenGraceMs: 30_000,
      sseRetryMs: 120_000,
      maxStreamErrors: 3,
      ...opts,
    }
  }

  start() {
    if (this.running) return
    this.running = true
    document.addEventListener('visibilitychange', this.onVisibility)
    window.addEventListener('online', this.onOnline)
    window.addEventListener('offline', this.onOffline)
    this.resume(false)
  }

  stop() {
    if (!this.running) return
    this.running = false
    document.removeEventListener('visibilitychange', this.onVisibility)
    window.removeEventListener('online', this.onOnline)
    window.removeEventListener('offline', this.onOffline)
    this.clearHiddenTimer()
    this.teardown()
  }

  /** Reconnects, e.g. after the set of mailboxes changed. */
  restart() {
    if (!this.running) return
    this.teardown()
    this.streamErrors = 0
    this.resume(false)
  }

  private resume(missedUpdates: boolean) {
    if (!navigator.onLine) return this.setStatus('offline')
    if (document.hidden) return this.setStatus('paused')
    if (missedUpdates) this.o.onEvent({ kind: 'resync' })
    if (this.sseRetryTimer) this.startPolling()
    else this.connect()
  }

  private connect() {
    this.setStatus(this.connectedBefore ? 'reconnecting' : 'connecting')
    let es: EventSourceLike
    try {
      es = this.o.createSource(this.o.url)
    } catch {
      return this.fallBackToPolling()
    }
    this.source = es
    es.addEventListener('ready', () => {
      if (this.source !== es) return
      this.streamErrors = 0
      if (this.connectedBefore) this.o.onEvent({ kind: 'resync' })
      this.connectedBefore = true
      this.setStatus('live')
    })
    const forward = (kind: 'message' | 'changed') => (ev: MessageEvent) => {
      if (this.source !== es) return
      try {
        const d = JSON.parse(String(ev.data)) as { address_id?: string; message_id?: string }
        if (!d.address_id) return
        this.o.onEvent(
          kind === 'message'
            ? { kind, addressId: d.address_id, messageId: d.message_id }
            : { kind, addressId: d.address_id },
        )
      } catch {
        /* malformed event: ignore */
      }
    }
    es.addEventListener('message', forward('message'))
    es.addEventListener('changed', forward('changed'))
    es.onerror = () => {
      if (this.source !== es) return
      // CLOSED means the server refused the stream (204, 429, 5xx): the
      // browser will not retry by itself.
      if (es.readyState === CLOSED || ++this.streamErrors >= this.o.maxStreamErrors) {
        return this.fallBackToPolling()
      }
      this.setStatus('reconnecting')
    }
  }

  private fallBackToPolling() {
    this.closeSource()
    this.sseRetryTimer = setTimeout(() => {
      this.sseRetryTimer = null
      this.stopPolling()
      this.streamErrors = 0
      if (this.running && !document.hidden && navigator.onLine) this.connect()
    }, this.o.sseRetryMs)
    this.startPolling()
  }

  private startPolling() {
    this.stopPolling()
    this.setStatus('polling')
    this.pollTimer = setInterval(() => this.o.onEvent({ kind: 'resync' }), this.o.pollMs)
  }

  private stopPolling() {
    if (this.pollTimer) clearInterval(this.pollTimer)
    this.pollTimer = null
  }

  private closeSource() {
    this.source?.close()
    this.source = null
  }

  private teardown() {
    this.closeSource()
    this.stopPolling()
    if (this.sseRetryTimer) clearTimeout(this.sseRetryTimer)
    this.sseRetryTimer = null
  }

  private clearHiddenTimer() {
    if (this.hiddenTimer) clearTimeout(this.hiddenTimer)
    this.hiddenTimer = null
  }

  private setStatus(s: LiveStatus) {
    if (s === this.status) return
    this.status = s
    this.o.onStatus(s)
  }

  private onVisibility = () => {
    if (document.hidden) {
      this.clearHiddenTimer()
      this.hiddenTimer = setTimeout(() => {
        this.hiddenTimer = null
        this.teardown()
        this.setStatus('paused')
      }, this.o.hiddenGraceMs)
      return
    }
    const wasPaused = this.hiddenTimer === null && this.status === 'paused'
    this.clearHiddenTimer()
    if (wasPaused) this.resume(true)
  }

  private onOnline = () => {
    if (this.status === 'offline') this.resume(true)
  }

  private onOffline = () => {
    this.teardown()
    this.setStatus('offline')
  }
}
