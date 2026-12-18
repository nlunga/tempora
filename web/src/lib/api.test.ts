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
