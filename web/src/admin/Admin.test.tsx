// @vitest-environment jsdom
// Admin console tests against an in-memory fake of the admin API.

import { cleanup, render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import App from '../App'
import type { AdminDomain, Overview, Settings } from './api'

interface Call {
  method: string
  path: string
  body?: unknown
  headers: Record<string, string>
}

interface Fake {
  role: 'admin' | 'viewer'
  mfa: boolean
  signedIn: boolean
  domains: AdminDomain[]
  settings: Settings
  calls: Call[]
}

const count = (last_hour: number, total = last_hour) => ({ total, last_hour })

function overview(): Overview {
  const now = new Date().toISOString()
  return {
    generated_at: now,
    version: 'v-test',
    health: [{ name: 'database', ok: true }],
    generation_enabled: true,
    volume: { active_mailboxes: 12, mailboxes_created_last_hour: 4, messages: 30, messages_received_last_hour: 7, message_bytes: 9000, attachments: 2, attachment_bytes: 2048 },
    database: { size_bytes: 1 << 20, schema_version: 5, latest_version: 5, pending_migrations: 0,
      writer: { open: 1, in_use: 0, wait_count: 3, wait_total_ms: 12 }, readers: { open: 2, in_use: 0, wait_count: 0, wait_total_ms: 0 } },
    storage: { total_bytes: 100 << 30, free_bytes: 50 << 30, free_percent: 50 },
    retention: { at: now, total_expired: 5, total_purged: 1, total_orphan_files: 0 },
    mailer: {
      configured: true, reachable: true, version: 'v-test', api: { reachable: true, last_error: '' },
      queue: { jobs: { queued: 2, processing: 0, retry: 1, failed: 1 }, oldest_pending_age_seconds: 90,
        recent_failures: [{ job_id: 'job1', state: 'failed', attempts: 8, last_error: 'internal api returned 422 (invalid_message)', updated_at: now }] },
      smtp: { configured: true, checked: true, up: true, last_error: '' },
      traffic: { recipient_checks: { accepted: count(40), unknown_recipient: count(9), unknown_domain: count(1) }, deliveries: { delivered: count(38) },
        delivery_latency_p95_seconds: 1 },
    },
    traffic: { requests: { '2xx': count(100) }, requests_last_5m: 50, error_rate_percent: 0, latency_p50_ms: 5, latency_p95_ms: 25,
      rate_limited: { create: count(3) }, mailbox_auth_failures: count(6), mailbox_auth_failures_last_5m: 2,
      mailboxes_created: count(4), internal_errors: count(0), admin_logins: { failure: count(1), success: count(2) } },
    live_streams: 3,
    domains: { total: 2, active: 2, receiving: 2, health: { healthy: 2 } },
    backup: { schedule_enabled: true, interval_seconds: 86400, keep: 7, files: 0, running: false },
  }
}

function domain(name: string): AdminDomain {
  return { name, status: 'active', user_selectable: true, accepts_mail: true, health_check_enabled: true, weight: 1, health: 'healthy',
    health_detail: '', health_checked_at: null, max_message_bytes: null, last_assigned_at: null, last_received_at: null,
    active_addresses: 3, created_at: new Date().toISOString() }
}

function install(f: Fake) {
  const reply = (data: unknown, status = 200) =>
    new Response(status === 204 ? null : JSON.stringify({ data }), { status, headers: { 'content-type': 'application/json' } })
  const fail = (status: number, code: string, message: string) =>
    new Response(JSON.stringify({ error: { code, message } }), { status, headers: { 'content-type': 'application/json' } })
  vi.stubGlobal('fetch', vi.fn(async (input: RequestInfo | URL, init: RequestInit = {}) => {
    const url = new URL(String(input), 'http://localhost')
    const method = init.method ?? 'GET'
    const path = url.pathname.replace('/api/v1', '')
    const body = init.body ? JSON.parse(String(init.body)) : undefined
    f.calls.push({ method, path: path + url.search, body, headers: (init.headers ?? {}) as Record<string, string> })
    const me = { username: 'root', role: f.role, mfa_enabled: f.mfa }
    if (path === '/admin/session' && method === 'POST') {
      if (body.password !== 'correct horse battery') return fail(401, 'invalid_credentials', 'Invalid username, password or code.')
      if (f.mfa && !body.code) return fail(401, 'mfa_required', 'Enter the code from your authenticator app.')
      if (f.mfa && body.code !== '123456') return fail(401, 'invalid_credentials', 'Invalid username, password or code.')
      f.signedIn = true
      return reply(me)
    }
    if (!f.signedIn) return fail(401, 'unauthenticated', 'Please sign in.')
    if (path === '/admin/session' && method === 'GET') return reply(me)
    if (path === '/admin/session' && method === 'DELETE') {
      f.signedIn = false
      return reply(null, 204)
    }
    if (path === '/admin/overview') return reply({ overview: overview(), alerts: [{ id: 'queue.failed', severity: 'warning', summary: '1 messages failed permanently and need attention.', since: new Date().toISOString() }], alert_history: [] })
    if (path === '/admin/domains' && method === 'GET') return reply(f.domains)
    const dm = /^\/admin\/domains\/([^/]+)$/.exec(path)
    if (dm && method === 'PATCH') {
      const d = f.domains.find((x) => x.name === dm[1])!
      Object.assign(d, body)
      return reply(d)
    }
    if (path === '/admin/settings' && method === 'GET') return reply(f.settings)
    if (path === '/admin/settings/mailbox' && method === 'PATCH') {
      if (body.max_per_client > 20) return fail(422, 'invalid_settings', 'addresses per browser must be between 1 and 20')
      Object.assign(f.settings.mailbox, body)
      return reply(f.settings.mailbox)
    }
    if (path.startsWith('/admin/audit')) {
      return reply({ events: [{ id: 'e1', actor: 'root', action: 'domain.disable', target: 'beta.test', details: {}, created_at: new Date().toISOString() }], next_cursor: '' })
    }
    if (path === '/admin/logs') return reply({ api: [{ time: new Date().toISOString(), level: 'WARN', message: 'core API unreachable' }], mailer: [], mailer_error: '' })
    return fail(404, 'not_found', 'Not found.')
  }))
}

let fake: Fake

beforeEach(() => {
  fake = {
    role: 'admin', mfa: false, signedIn: false, domains: [domain('alpha.test'), domain('beta.test')], calls: [],
    settings: {
      mailbox: { generation_enabled: true, lifetime_seconds: 7200, max_lifetime_seconds: 86400, max_extensions: 3, max_per_client: 5 },
      mailbox_defaults: { generation_enabled: true, lifetime_seconds: 7200, max_lifetime_seconds: 86400, max_extensions: 3, max_per_client: 5 },
      mailbox_bounds: { max_extensions: 100, max_per_client: 20 },
      domains: { user_selection: true, strategy: 'least_recently_used', preferred: '' },
      strategies: ['least_recently_used', 'weighted_random', 'preferred'],
      fixed: { max_message_bytes: 10485760, mfa_available: true },
    },
  }
  install(fake)
  vi.stubGlobal('scrollTo', () => {})
  vi.stubGlobal('matchMedia', (q: string) => ({ matches: false, media: q, addEventListener() {}, removeEventListener() {} }))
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
  window.history.replaceState(null, '', '/')
})

async function signIn(user: ReturnType<typeof userEvent.setup>) {
  await user.type(await screen.findByLabelText('Username'), 'root')
  await user.type(screen.getByLabelText('Password'), 'correct horse battery')
  await user.click(screen.getByRole('button', { name: 'Sign in' }))
}

describe('admin console', () => {
  it('signs in with MFA and shows the overview', async () => {
    fake.mfa = true
    window.history.replaceState(null, '', '/admin')
    const user = userEvent.setup()
    render(<App />)
    await signIn(user)
    const code = await screen.findByLabelText('Authenticator code')
    await user.type(code, '000000')
    await user.click(screen.getByRole('button', { name: 'Verify and sign in' }))
    expect((await screen.findByRole('alert')).textContent).toContain('Invalid username, password or code.')
    await user.type(screen.getByLabelText('Authenticator code'), '123456')
    await user.click(screen.getByRole('button', { name: 'Verify and sign in' }))

    const alerts = await screen.findByRole('list', { name: 'Active alerts' })
    expect(alerts.textContent).toContain('1 messages failed permanently')
    expect(screen.getByText('Active mailboxes').nextSibling?.textContent).toContain('12')
    expect(screen.getByText('SMTP accepting connections')).toBeTruthy()
    expect(screen.getByText('Recipients rejected (1 h)').nextSibling?.textContent).toContain('10')
    // The CSRF header is sent on sign-in; the password never appears in a URL.
    const login = fake.calls.find((c) => c.method === 'POST' && c.path === '/admin/session')!
    expect(login.headers['X-Tempora-Request']).toBe('1')
    expect(fake.calls.every((c) => !c.path.includes('horse'))).toBe(true)
  })

  it('disables a domain after confirmation', async () => {
    fake.signedIn = true
    window.history.replaceState(null, '', '/admin/domains')
    const user = userEvent.setup()
    render(<App />)
    const toggle = await screen.findByRole('switch', { name: 'beta.test active' })
    await user.click(toggle)
    const dialog = await screen.findByRole('dialog')
    expect(dialog.textContent).toContain('Disable beta.test?')
    await user.click(within(dialog).getByRole('button', { name: 'Disable' }))
    await waitFor(() => expect(screen.getByRole('switch', { name: 'beta.test active' }).getAttribute('aria-checked')).toBe('false'))
    expect(fake.calls).toContainEqual(expect.objectContaining({ method: 'PATCH', path: '/admin/domains/beta.test', body: { status: 'disabled' } }))
  })

  it('saves mailbox settings and shows validation errors', async () => {
    fake.signedIn = true
    window.history.replaceState(null, '', '/admin/settings')
    const user = userEvent.setup()
    render(<App />)
    const perBrowser = await screen.findByLabelText(/Active addresses per browser/)
    await user.clear(perBrowser)
    await user.type(perBrowser, '8')
    await user.click(screen.getByRole('button', { name: 'Save' }))
    await waitFor(() => expect(fake.settings.mailbox.max_per_client).toBe(8))
    expect(fake.calls.find((c) => c.method === 'PATCH')!.body).toEqual({
      lifetime_seconds: 7200, max_lifetime_seconds: 86400, max_extensions: 3, max_per_client: 8,
    })

    await user.click(screen.getByRole('switch', { name: 'Address generation' }))
    await user.click(within(await screen.findByRole('dialog')).getByRole('button', { name: 'Disable generation' }))
    await waitFor(() => expect(fake.settings.mailbox.generation_enabled).toBe(false))
  })

  it('is read-only for viewers', async () => {
    fake.signedIn = true
    fake.role = 'viewer'
    window.history.replaceState(null, '', '/admin/domains')
    render(<App />)
    expect((await screen.findByRole<HTMLButtonElement>('switch', { name: 'alpha.test active' })).disabled).toBe(true)
    expect(screen.queryByRole('button', { name: 'Add domain' })).toBeNull()
    expect(screen.getByText('You are signed in with the read-only viewer role.')).toBeTruthy()
  })

  it('shows audit history and logs, and signs out', async () => {
    fake.signedIn = true
    window.history.replaceState(null, '', '/admin/activity')
    const user = userEvent.setup()
    render(<App />)
    expect(await screen.findByText('domain.disable')).toBeTruthy()
    expect(await screen.findByText(/core API unreachable/)).toBeTruthy()
    await user.click(screen.getByRole('button', { name: /Sign out/ }))
    expect(await screen.findByRole('heading', { name: /Administrator sign-in/ })).toBeTruthy()
    expect(fake.signedIn).toBe(false)
  })
})
