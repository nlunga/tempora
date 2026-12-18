// Mailboxes the browser holds credentials for. The credentials themselves
// are HttpOnly cookies; this state only knows public mailbox details.

import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError, api, type Mailbox } from '../lib/api'

const ACTIVE_KEY = 'tempora-active-mailbox'

export interface MailboxesState {
  status: 'loading' | 'ready' | 'error'
  error: string | null
  mailboxes: Mailbox[]
  maxAllowed: number
  activeId: string | null
  /** Address of a mailbox that just expired, for the "expired" notice. */
  expired: string | null
  busy: boolean
}

function rememberActive(id: string | null) {
  try {
    if (id) sessionStorage.setItem(ACTIVE_KEY, id)
    else sessionStorage.removeItem(ACTIVE_KEY)
  } catch {
    /* session storage unavailable */
  }
}

function recallActive(): string | null {
  try {
    return sessionStorage.getItem(ACTIVE_KEY)
  } catch {
    return null
  }
}

function pickActive(list: Mailbox[], preferred: string | null): string | null {
  if (preferred && list.some((m) => m.id === preferred)) return preferred
  // Newest mailbox by default.
  return list.length ? list[list.length - 1].id : null
}

export function errorMessage(e: unknown): string {
  return e instanceof ApiError ? e.message : 'Something went wrong. Please try again.'
}

export function useMailboxes(opts: { autoCreate: boolean }) {
  const [state, setState] = useState<MailboxesState>({
    status: 'loading', error: null, mailboxes: [], maxAllowed: 1, activeId: null, expired: null, busy: false,
  })
  const autoCreated = useRef(false)

  // Remember the selected mailbox for this tab (an id, not a credential).
  useEffect(() => {
    if (state.status === 'ready') rememberActive(state.activeId)
  }, [state.status, state.activeId])

  const create = useCallback(async (domain?: string): Promise<Mailbox | null> => {
    setState((s) => ({ ...s, busy: true }))
    try {
      const m = await api.createMailbox(domain)
      setState((s) => ({
        ...s, busy: false, status: 'ready', error: null, expired: null,
        mailboxes: [...s.mailboxes.filter((x) => x.id !== m.id), m], activeId: m.id,
      }))
      return m
    } catch (e) {
      setState((s) => ({ ...s, busy: false }))
      throw e
    }
  }, [])

  const reload = useCallback(async (signal?: AbortSignal) => {
    try {
      const { addresses, max_allowed } = await api.listMailboxes(signal)
      setState((s) => {
        const lost = s.mailboxes.find((m) => m.id === s.activeId && !addresses.some((a) => a.id === m.id))
        return {
          ...s, status: 'ready', error: null, mailboxes: addresses, maxAllowed: max_allowed,
          activeId: pickActive(addresses, s.activeId ?? recallActive()),
          expired: lost && new Date(lost.expires_at).getTime() <= Date.now() + 1000 ? lost.address : s.expired,
        }
      })
      if (addresses.length === 0 && opts.autoCreate && !autoCreated.current) {
        autoCreated.current = true
        await create().catch((e: unknown) => setState((s) => ({ ...s, error: errorMessage(e) })))
      }
    } catch (e) {
      if (e instanceof DOMException && e.name === 'AbortError') return
      setState((s) => ({ ...s, status: s.mailboxes.length ? 'ready' : 'error', error: errorMessage(e) }))
    }
  }, [create, opts.autoCreate])

  useEffect(() => {
    const ctrl = new AbortController()
    void reload(ctrl.signal)
    return () => ctrl.abort()
  }, [reload])

  // Re-check when the earliest mailbox expires (the server clears its
  // cookie on the next request).
  useEffect(() => {
    if (!state.mailboxes.length) return
    const next = Math.min(...state.mailboxes.map((m) => new Date(m.expires_at).getTime()))
    const t = setTimeout(() => void reload(), Math.max(0, next - Date.now()) + 500)
    return () => clearTimeout(t)
  }, [state.mailboxes, reload])

  const select = useCallback((id: string) => {
    setState((s) => ({ ...s, activeId: id }))
  }, [])

  const remove = useCallback(async (id: string) => {
    setState((s) => ({ ...s, busy: true }))
    try {
      await api.deleteMailbox(id)
    } catch (e) {
      if (!(e instanceof ApiError && e.mailboxGone)) {
        setState((s) => ({ ...s, busy: false }))
        throw e
      }
    }
    setState((s) => {
      const mailboxes = s.mailboxes.filter((m) => m.id !== id)
      const activeId = s.activeId === id ? pickActive(mailboxes, null) : s.activeId
      return { ...s, busy: false, mailboxes, activeId }
    })
  }, [])

  const extend = useCallback(async (id: string) => {
    const m = await api.extendMailbox(id)
    setState((s) => ({ ...s, mailboxes: s.mailboxes.map((x) => (x.id === id ? m : x)) }))
    return m
  }, [])

  const dismissExpired = useCallback(() => setState((s) => ({ ...s, expired: null })), [])

  const active = state.mailboxes.find((m) => m.id === state.activeId) ?? null
  return { ...state, active, reload, create, select, remove, extend, dismissExpired }
}

export type MailboxesApi = ReturnType<typeof useMailboxes>
