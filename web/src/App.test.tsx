// @vitest-environment jsdom
// End-to-end UI tests against an in-memory fake of the public API.

import { act, cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from './App'
import type { Mailbox, Message, MessageSummary } from './lib/api'

const MB_ID = '01jfakemailbox0000000000aa'
const MSG_ID = '01jfakemessage0000000000aa'

class FakeEventSource {
  static instances: FakeEventSource[] = []
  readyState = 0
  onerror: ((ev: Event) => void) | null = null
  url: string
  private listeners = new Map<string, ((ev: MessageEvent) => void)[]>()
  constructor(url: string) {
    this.url = url
    FakeEventSource.instances.push(this)
  }
  addEventListener(type: string, fn: (ev: MessageEvent) => void) {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), fn])
  }
  close() {
    this.readyState = 2
  }
  emit(type: string, data: unknown) {
    this.readyState = 1
    for (const fn of this.listeners.get(type) ?? []) fn(new MessageEvent(type, { data: JSON.stringify(data) }))
  }
}

interface Backend {
  mailboxes: Mailbox[]
  messages: MessageSummary[]
  html?: boolean
  previewError?: string
  calls: { method: string; path: string; headers: Record<string, string>; body?: string }[]
}

function mailbox(): Mailbox {
  const now = Date.now()
  return {
    id: MB_ID,
    address: 'quiet.river42@tempora.test',
    domain: 'tempora.test',
    created_at: new Date(now).toISOString(),
    expires_at: new Date(now + 2 * 3600_000).toISOString(),
    max_expires_at: new Date(now + 24 * 3600_000).toISOString(),
    extensions_remaining: 3,
  }
}

function summary(over: Partial<MessageSummary> = {}): MessageSummary {
  return {
    id: MSG_ID,
    from_address: 'hello@shop.example',
    from_name: 'Shop Example',
    subject: 'Confirm your account',
    snippet: 'Click the link to confirm',
    received_at: new Date().toISOString(),
    size_bytes: 2048,
    has_attachments: true,
    is_read: false,
    ...over,
  }
}

function fullMessage(s: MessageSummary, html = false): Message {
  return {
    ...s,
    mailbox_id: MB_ID,
    to_address: 'quiet.river42@tempora.test',
    sent_at: s.received_at,
    text_body: 'Welcome!\nConfirm here: https://shop.example/confirm?t=1.\nThanks',
    text_from_html: false,
    has_html: html,
    attachments: [
      { id: '01jfakeattach00000000000aa', filename: 'receipt.pdf', content_type: 'application/pdf', size_bytes: 12000, is_inline: false, content_id: '' },
    ],
    omitted_attachments: 1,
  }
}

function installBackend(b: Backend) {
  const ok = (data: unknown, status = 200) =>
    new Response(status === 204 ? null : JSON.stringify({ data }), { status, headers: { 'content-type': 'application/json' } })
  const fetchMock = vi.fn(async (input: RequestInfo | URL, init: RequestInit = {}) => {
    const url = new URL(String(input), 'http://localhost')
    const method = init.method ?? 'GET'
    const path = url.pathname.replace('/api/v1', '')
    b.calls.push({ method, path: path + url.search, headers: (init.headers ?? {}) as Record<string, string>, body: init.body as string | undefined })
    if (path === '/domains') return ok({ selection_enabled: false, domains: ['tempora.test'] })
    if (path === '/addresses' && method === 'GET') return ok({ addresses: b.mailboxes, max_allowed: 3 })
    if (path === '/addresses' && method === 'POST') {
      const m = mailbox()
      b.mailboxes.push(m)
      return ok(m, 201)
    }
    if (path === `/inbox/${MB_ID}` && method === 'GET') {
      const q = url.searchParams.get('q') ?? ''
      const list = b.messages.filter((m) => !q || m.subject.toLowerCase().includes(q.toLowerCase()))
      return ok({ messages: list, next_cursor: null, total: list.length, unread: list.filter((m) => !m.is_read).length })
    }
    if (path === `/inbox/${MB_ID}/delete` && method === 'POST') {
      const ids = (JSON.parse(String(init.body)) as { message_ids: string[] }).message_ids
      b.messages = b.messages.filter((m) => !ids.includes(m.id))
      return ok({ deleted: ids.length })
    }
    const prev = path.match(/^\/messages\/(\w+)\/preview$/)
    if (prev && method === 'POST') {
      if (b.previewError) {
        return new Response(JSON.stringify({ error: { code: b.previewError, message: 'Unavailable.' } }), { status: 503, headers: { 'content-type': 'application/json' } })
      }
      const remote = (JSON.parse(String(init.body)) as { remote_images: boolean }).remote_images
      return ok({ url: `https://preview.test/v/ticket-${b.calls.length}`, expires_at: new Date().toISOString(), sandbox: 'allow-scripts allow-same-origin', remote_images: remote }, 201)
    }
    const msg = path.match(/^\/messages\/(\w+)$/)
    if (msg && method === 'GET') {
      const s = b.messages.find((m) => m.id === msg[1])
      if (!s) return new Response(JSON.stringify({ error: { code: 'not_found', message: 'Not found.' } }), { status: 404, headers: { 'content-type': 'application/json' } })
      s.is_read = true
      return ok(fullMessage(s, b.html))
    }
    return new Response(JSON.stringify({ error: { code: 'not_found', message: 'Not found.' } }), { status: 404, headers: { 'content-type': 'application/json' } })
  })
  vi.stubGlobal('fetch', fetchMock)
  return fetchMock
}

let backend: Backend

beforeEach(() => {
  backend = { mailboxes: [], messages: [], calls: [] }
  installBackend(backend)
  FakeEventSource.instances = []
  vi.stubGlobal('EventSource', FakeEventSource)
  vi.stubGlobal('scrollTo', () => {})
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
  window.history.replaceState(null, '', '/')
  sessionStorage.clear()
  localStorage.clear()
  // jsdom lacks the modal dialog API.
  HTMLDialogElement.prototype.showModal = function (this: HTMLDialogElement) {
    this.setAttribute('open', '')
  }
  HTMLDialogElement.prototype.close = function (this: HTMLDialogElement) {
    this.removeAttribute('open')
  }
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
})

describe('workspace', () => {
  it('creates an address on first visit and shows an empty inbox', async () => {
    render(<App />)
    expect(await screen.findByText('quiet.river42@tempora.test')).toBeTruthy()
    expect(await screen.findByText('Waiting for email')).toBeTruthy()

    const create = backend.calls.find((c) => c.method === 'POST' && c.path === '/addresses')
    expect(create?.headers['X-Tempora-Request']).toBe('1')
    // Only the mailbox id is kept in browser storage, never a credential.
    expect(sessionStorage.getItem('tempora-active-mailbox')).toBe(MB_ID)
    expect(JSON.stringify({ ...localStorage })).not.toContain('tm_')
  })

  it('reuses an existing address instead of creating another', async () => {
    backend.mailboxes.push(mailbox())
    render(<App />)
    await screen.findByText('quiet.river42@tempora.test')
    expect(backend.calls.some((c) => c.method === 'POST' && c.path === '/addresses')).toBe(false)
  })

  it('shows new mail when a live event arrives', async () => {
    backend.mailboxes.push(mailbox())
    render(<App />)
    await screen.findByText('Waiting for email')
    await waitFor(() => expect(FakeEventSource.instances.length).toBe(1))
    const es = FakeEventSource.instances[0]
    expect(es.url).toBe('/api/v1/events')

    act(() => es.emit('ready', { address_ids: [MB_ID] }))
    expect(await screen.findByText('Live')).toBeTruthy()

    backend.messages.push(summary())
    act(() => es.emit('message', { address_id: MB_ID, message_id: MSG_ID }))
    expect(await screen.findByText('Confirm your account')).toBeTruthy()
    expect(screen.getByLabelText('Has attachments')).toBeTruthy()
    expect(document.title).toBe('(1) Tempora — Instant temporary email')
  })

  it('opens a message with safe links, attachments and read state', async () => {
    backend.mailboxes.push(mailbox())
    backend.messages.push(summary())
    const user = userEvent.setup()
    render(<App />)
    await user.click(await screen.findByText('Confirm your account'))

    expect(window.location.pathname).toBe(`/message/${MSG_ID}`)
    const article = await screen.findByRole('article')
    const link = within(article).getByRole('link', { name: 'https://shop.example/confirm?t=1' })
    expect(link.getAttribute('href')).toBe('https://shop.example/confirm?t=1')
    expect(link.getAttribute('rel')).toContain('noopener')
    expect(link.getAttribute('rel')).toContain('noreferrer')
    expect(within(article).getByText('receipt.pdf')).toBeTruthy()
    expect(within(article).getByText(/1 attachment was too large/)).toBeTruthy()
    await waitFor(() => expect(screen.queryByLabelText('Unread')).toBeNull())
  })

  it('deletes selected messages', async () => {
    backend.mailboxes.push(mailbox())
    backend.messages.push(summary(), summary({ id: '01jfakemessage0000000000bb', subject: 'Second one' }))
    const user = userEvent.setup()
    render(<App />)
    await screen.findByText('Second one')
    await user.click(screen.getByLabelText('Select all messages'))
    expect(screen.getByText('2 selected')).toBeTruthy()
    await user.click(screen.getByRole('button', { name: 'Delete' }))
    expect(await screen.findByText('Waiting for email')).toBeTruthy()
    const del = backend.calls.find((c) => c.path === `/inbox/${MB_ID}/delete`)
    expect(JSON.parse(del?.body ?? '{}').message_ids).toHaveLength(2)
  })

  it('searches the inbox', async () => {
    backend.mailboxes.push(mailbox())
    backend.messages.push(summary(), summary({ id: '01jfakemessage0000000000bb', subject: 'Weekly digest' }))
    const user = userEvent.setup()
    render(<App />)
    await screen.findByText('Weekly digest')
    await user.type(screen.getByLabelText('Search messages'), 'digest')
    await waitFor(() => expect(screen.queryByText('Confirm your account')).toBeNull())
    expect(backend.calls.some((c) => c.path.includes('q=digest'))).toBe(true)
  })

  it('shows a not-found state for a deleted message link', async () => {
    backend.mailboxes.push(mailbox())
    window.history.replaceState(null, '', `/message/${MSG_ID}`)
    render(<App />)
    expect(await screen.findByText('Message not found')).toBeTruthy()
  })
})

describe('html preview', () => {
  it('renders sanitized HTML in a sandboxed frame from the preview origin', async () => {
    backend.mailboxes.push(mailbox())
    backend.messages.push(summary())
    backend.html = true
    const user = userEvent.setup()
    window.history.replaceState(null, '', `/message/${MSG_ID}`)
    render(<App />)
    // Plain text is the default view.
    expect(await screen.findByText(/Switch to HTML/)).toBeTruthy()
    expect(document.querySelector('iframe')).toBeNull()

    await user.click(screen.getByRole('radio', { name: 'HTML' }))
    const frame = (await screen.findByTitle('Email content: Confirm your account')) as HTMLIFrameElement
    // The sandbox is fixed by the client, never taken from the response.
    expect(frame.getAttribute('sandbox')).toBe('allow-popups allow-popups-to-escape-sandbox')
    expect(frame.getAttribute('src')).toMatch(/^https:\/\/preview\.test\/v\/ticket-/)
    expect(frame.getAttribute('referrerpolicy')).toBe('no-referrer')
    const first = backend.calls.filter((c) => c.path.endsWith('/preview'))
    expect(JSON.parse(first[first.length - 1].body ?? '{}')).toEqual({ remote_images: false })
    expect(first[first.length - 1].headers['X-Tempora-Request']).toBe('1')

    await user.click(screen.getByRole('button', { name: 'Load remote images' }))
    expect(await screen.findByText(/The sender can see your IP address/)).toBeTruthy()
    const calls = backend.calls.filter((c) => c.path.endsWith('/preview'))
    expect(JSON.parse(calls[calls.length - 1].body ?? '{}')).toEqual({ remote_images: true })
    // Email HTML never enters the application document.
    expect(document.body.innerHTML).not.toContain('<script')
  })

  it('explains when previews are not available', async () => {
    backend.mailboxes.push(mailbox())
    backend.messages.push(summary())
    backend.html = true
    backend.previewError = 'preview_unavailable'
    const user = userEvent.setup()
    window.history.replaceState(null, '', `/message/${MSG_ID}`)
    render(<App />)
    await user.click(await screen.findByRole('radio', { name: 'HTML' }))
    expect(await screen.findByText(/HTML version is not available/)).toBeTruthy()
  })
})

describe('site', () => {
  it('switches theme and remembers the choice', async () => {
    const user = userEvent.setup()
    render(<App />)
    await user.click(screen.getByRole('radio', { name: 'Dark theme' }))
    expect(document.documentElement.classList.contains('dark')).toBe(true)
    expect(localStorage.getItem('tempora-theme')).toBe('dark')
    await user.click(screen.getByRole('radio', { name: 'Light theme' }))
    expect(document.documentElement.classList.contains('dark')).toBe(false)
  })

  it('navigates to the privacy policy', async () => {
    const user = userEvent.setup()
    render(<App />)
    await user.click(within(screen.getByRole('navigation', { name: 'Footer' })).getByText('Privacy policy'))
    expect(await screen.findByRole('heading', { level: 1, name: 'Privacy policy' })).toBeTruthy()
    expect(screen.getByText(/private, not anonymous/)).toBeTruthy()
    expect(document.title).toBe('Privacy policy — Tempora')
  })

  it('renders a 404 page for unknown paths', async () => {
    window.history.replaceState(null, '', '/nope')
    render(<App />)
    expect(await screen.findByRole('heading', { level: 1, name: 'Page not found' })).toBeTruthy()
  })
})
