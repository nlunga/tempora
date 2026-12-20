import { describe, expect, it } from 'vitest'
import { matchRoute } from './router'

describe('matchRoute', () => {
  it('routes the documentation index and pages', () => {
    expect(matchRoute('/docs')).toEqual({ name: 'docs', slug: '' })
    expect(matchRoute('/docs/')).toEqual({ name: 'docs', slug: '' })
    expect(matchRoute('/docs/environment-variables')).toEqual({ name: 'docs', slug: 'environment-variables' })
    expect(matchRoute('/docs/diagrams/cleanup-lifecycle')).toEqual({ name: 'docs', slug: 'diagrams/cleanup-lifecycle' })
  })

  it('rejects document paths that cannot be slugs', () => {
    expect(matchRoute('/docs/a/b/c')).toEqual({ name: 'not-found' })
    expect(matchRoute('/docs/Upper')).toEqual({ name: 'not-found' })
    expect(matchRoute('/docs/../admin')).toEqual({ name: 'not-found' })
  })

  it('keeps the existing routes', () => {
    expect(matchRoute('/')).toEqual({ name: 'home' })
    expect(matchRoute('/admin/domains')).toEqual({ name: 'admin', tab: 'domains' })
    expect(matchRoute('/message/01hzzzzzzzzzzzzzzzzzzzzzzz')).toEqual({ name: 'message', messageId: '01hzzzzzzzzzzzzzzzzzzzzzzz' })
  })
})
