import { describe, expect, it } from 'vitest'
import { formatBytes, formatCountdown, formatRelative, hueFor, initials, senderLabel } from './format'
import { linkify } from './linkify'
import { matchRoute } from './router'

describe('format', () => {
  it('formats countdowns', () => {
    expect(formatCountdown(0)).toBe('0:00')
    expect(formatCountdown(-5)).toBe('0:00')
    expect(formatCountdown(65_000)).toBe('1:05')
    expect(formatCountdown(3_725_000)).toBe('1:02:05')
    expect(formatCountdown(999)).toBe('0:01') // never shows 0 while time remains
  })
  it('formats relative times', () => {
    const now = Date.parse('2030-01-01T12:00:00Z')
    expect(formatRelative('2030-01-01T11:59:40Z', now)).toBe('now')
    expect(formatRelative('2030-01-01T11:55:00Z', now)).toBe('5m')
    expect(formatRelative('2030-01-01T09:00:00Z', now)).toBe('3h')
  })
  it('formats sizes', () => {
    expect(formatBytes(512)).toBe('512 B')
    expect(formatBytes(1536)).toBe('1.5 KB')
    expect(formatBytes(25 * 1024 * 1024)).toBe('25 MB')
  })
  it('labels senders', () => {
    expect(senderLabel({ from_name: ' Ada ', from_address: 'a@x' })).toBe('Ada')
    expect(senderLabel({ from_name: '', from_address: 'a@x' })).toBe('a@x')
    expect(senderLabel({ from_name: '', from_address: '' })).toBe('Unknown sender')
    expect(initials('Ada Lovelace')).toBe('AL')
    expect(initials('news@example.org')).toBe('NO')
    expect(initials('Émile')).toBe('É')
    expect(initials('!!!')).toBe('?')
    expect(hueFor('a')).toBe(hueFor('a'))
  })
})

describe('linkify', () => {
  it('finds http(s) and mailto links and trims sentence punctuation', () => {
    expect(linkify('See https://example.org/a?b=1. Thanks')).toEqual([
      { kind: 'text', text: 'See ' },
      { kind: 'link', text: 'https://example.org/a?b=1', href: 'https://example.org/a?b=1' },
      { kind: 'text', text: '. Thanks' },
    ])
    expect(linkify('(https://en.wikipedia.org/wiki/A_(b))')[1]).toMatchObject({ href: 'https://en.wikipedia.org/wiki/A_(b)' })
    expect(linkify('mail mailto:a@b.test now')[1]).toMatchObject({ kind: 'link', href: 'mailto:a@b.test' })
  })
  it('never links dangerous schemes', () => {
    const parts = linkify('javascript:alert(1) data:text/html,x vbscript:x')
    expect(parts.every((p) => p.kind === 'text')).toBe(true)
  })
  it('handles text without links', () => {
    expect(linkify('')).toEqual([])
    expect(linkify('plain')).toEqual([{ kind: 'text', text: 'plain' }])
  })
})

describe('router', () => {
  it('matches routes', () => {
    expect(matchRoute('/')).toEqual({ name: 'home' })
    expect(matchRoute('/privacy/')).toEqual({ name: 'privacy' })
    expect(matchRoute('/message/06h8gt5wjxe6t0zhyhrmgt6p8w')).toEqual({ name: 'message', messageId: '06h8gt5wjxe6t0zhyhrmgt6p8w' })
    expect(matchRoute('/message/not-an-id')).toEqual({ name: 'not-found' })
    expect(matchRoute('/message/../etc')).toEqual({ name: 'not-found' })
    expect(matchRoute('/nope')).toEqual({ name: 'not-found' })
  })
})
