import { describe, expect, it } from 'vitest'
import { ApiError, apiRequest } from './api'

const json = (status: number, body: unknown) =>
  new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } })

describe('apiRequest', () => {
  it('unwraps the data envelope and prefixes the versioned path', async () => {
    let calledWith = ''
    const fetchImpl = (async (input: RequestInfo | URL) => {
      calledWith = String(input)
      return json(200, { data: { status: 'ok' } })
    }) as typeof fetch
    await expect(apiRequest('/health', {}, fetchImpl)).resolves.toEqual({ status: 'ok' })
    expect(calledWith).toBe('/api/v1/health')
  })

  it('maps error envelopes to ApiError', async () => {
    const fetchImpl = (async () =>
      json(404, { error: { code: 'not_found', message: 'Nope', request_id: 'abc' } })) as typeof fetch
    const err = await apiRequest('/x', {}, fetchImpl).catch((e: unknown) => e)
    expect(err).toBeInstanceOf(ApiError)
    expect(err).toMatchObject({ status: 404, code: 'not_found', message: 'Nope', requestId: 'abc' })
  })

  it('handles non-JSON failures', async () => {
    const fetchImpl = (async () => new Response('bad gateway', { status: 502 })) as typeof fetch
    await expect(apiRequest('/x', {}, fetchImpl)).rejects.toMatchObject({ status: 502, code: 'http_error' })
  })

  it('reports network failures without leaking details', async () => {
    const fetchImpl = (async () => {
      throw new TypeError('Failed to fetch')
    }) as typeof fetch
    await expect(apiRequest('/x', {}, fetchImpl)).rejects.toMatchObject({ status: 0, code: 'network_error' })
  })
})

describe('api client', () => {
  it('sends the CSRF header and JSON body only where needed', async () => {
    const seen: { url: string; init: RequestInit }[] = []
    const fetchImpl = (async (input: RequestInfo | URL, init?: RequestInit) => {
      seen.push({ url: String(input), init: init ?? {} })
      return json(200, { data: {} })
    }) as typeof fetch
    await apiRequest('/addresses', { method: 'POST', body: '{"domain":"a.test"}' }, fetchImpl)
    await apiRequest('/inbox/x', {}, fetchImpl)
    const post = seen[0].init.headers as Record<string, string>
    const get = seen[1].init.headers as Record<string, string>
    expect(post['X-Tempora-Request']).toBe('1')
    expect(post['Content-Type']).toBe('application/json')
    expect(get['X-Tempora-Request']).toBeUndefined()
    expect(seen[0].init.credentials).toBe('same-origin')
  })

  it('recognises a gone mailbox', () => {
    expect(new ApiError(410, 'mailbox_expired', '').mailboxGone).toBe(true)
    expect(new ApiError(404, 'mailbox_not_found', '').mailboxGone).toBe(true)
    expect(new ApiError(404, 'message_not_found', '').mailboxGone).toBe(false)
  })

  it('propagates aborts instead of reporting a network error', async () => {
    const fetchImpl = (async () => {
      throw new DOMException('aborted', 'AbortError')
    }) as typeof fetch
    await expect(apiRequest('/x', {}, fetchImpl)).rejects.toMatchObject({ name: 'AbortError' })
  })
})
