// Inbox listing for one mailbox: search, sort, pagination, selection.

import { useCallback, useEffect, useRef, useState } from 'react'
import { ApiError, api, type MessageSummary, type SortOrder } from '../lib/api'
import { errorMessage } from './mailboxes'

const PAGE = 25

export interface InboxState {
  status: 'loading' | 'ready' | 'error'
  error: string | null
  messages: MessageSummary[]
  nextCursor: string | null
  total: number
  unread: number
  loadingMore: boolean
  refreshing: boolean
}

const initial: InboxState = {
  status: 'loading', error: null, messages: [], nextCursor: null, total: 0, unread: 0, loadingMore: false, refreshing: false,
}

export function useInbox(mailboxId: string | null, onGone: () => void) {
  const [state, setState] = useState<InboxState>(initial)
  const [search, setSearch] = useState('')
  const [query, setQuery] = useState('') // debounced search
  const [sort, setSort] = useState<SortOrder>('newest')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const inflight = useRef<AbortController | null>(null)
  const loaded = useRef(0)
  const onGoneRef = useRef(onGone)
  useEffect(() => {
    onGoneRef.current = onGone
  })
  // New mailbox: start over (state reset during render, not in an effect).
  const [shownFor, setShownFor] = useState(mailboxId)
  if (shownFor !== mailboxId) {
    setShownFor(mailboxId)
    setState(initial)
    setSelected(new Set())
  }

  useEffect(() => {
    const t = setTimeout(() => setQuery(search.trim()), 250)
    return () => clearTimeout(t)
  }, [search])

  const fail = useCallback((e: unknown) => {
    if (e instanceof DOMException && e.name === 'AbortError') return
    if (e instanceof ApiError && e.mailboxGone) {
      onGoneRef.current()
      return
    }
    setState((s) => ({ ...s, status: s.messages.length ? 'ready' : 'error', error: errorMessage(e), refreshing: false, loadingMore: false }))
  }, [])

  /** Reloads the first page, keeping as many rows as are already shown. */
  const refresh = useCallback(async () => {
    if (!mailboxId) return
    inflight.current?.abort()
    const ctrl = new AbortController()
    inflight.current = ctrl
    setState((s) => ({ ...s, refreshing: true }))
    try {
      const limit = Math.min(100, Math.max(PAGE, loaded.current))
      const page = await api.inbox(mailboxId, { search: query, sort, limit }, ctrl.signal)
      loaded.current = page.messages.length
      setState({
        status: 'ready', error: null, messages: page.messages, nextCursor: page.next_cursor,
        total: page.total, unread: page.unread, loadingMore: false, refreshing: false,
      })
      setSelected((sel) => new Set([...sel].filter((id) => page.messages.some((m) => m.id === id))))
    } catch (e) {
      fail(e)
    }
  }, [mailboxId, query, sort, fail])

  useEffect(() => {
    loaded.current = 0
    void refresh()
    return () => inflight.current?.abort()
  }, [refresh])

  const loadMore = useCallback(async () => {
    if (!mailboxId || !state.nextCursor || state.loadingMore) return
    setState((s) => ({ ...s, loadingMore: true }))
    try {
      const page = await api.inbox(mailboxId, { search: query, sort, cursor: state.nextCursor, limit: PAGE })
      setState((s) => {
        const seen = new Set(s.messages.map((m) => m.id))
        const messages = [...s.messages, ...page.messages.filter((m) => !seen.has(m.id))]
        loaded.current = messages.length
        return { ...s, messages, nextCursor: page.next_cursor, total: page.total, unread: page.unread, loadingMore: false }
      })
    } catch (e) {
      fail(e)
    }
  }, [mailboxId, query, sort, state.nextCursor, state.loadingMore, fail])

  const toggle = useCallback((id: string) => {
    setSelected((sel) => {
      const next = new Set(sel)
      if (next.has(id)) next.delete(id)
      else next.add(id)
      return next
    })
  }, [])

  const selectAll = useCallback((on: boolean) => {
    setSelected(on ? new Set(state.messages.map((m) => m.id)) : new Set())
  }, [state.messages])

  /** Optimistically removes rows; the next refresh corrects counts. */
  const removeLocal = useCallback((ids: string[]) => {
    const gone = new Set(ids)
    setState((s) => {
      const removed = s.messages.filter((m) => gone.has(m.id))
      return {
        ...s,
        messages: s.messages.filter((m) => !gone.has(m.id)),
        total: Math.max(0, s.total - removed.length),
        unread: Math.max(0, s.unread - removed.filter((m) => !m.is_read).length),
      }
    })
    setSelected((sel) => new Set([...sel].filter((id) => !gone.has(id))))
  }, [])

  const markReadLocal = useCallback((id: string) => {
    setState((s) => {
      const m = s.messages.find((x) => x.id === id)
      if (!m || m.is_read) return s
      return { ...s, unread: Math.max(0, s.unread - 1), messages: s.messages.map((x) => (x.id === id ? { ...x, is_read: true } : x)) }
    })
  }, [])

  return {
    ...state, search, setSearch, query, sort, setSort, selected, toggle, selectAll,
    refresh, loadMore, removeLocal, markReadLocal,
  }
}

export type InboxApi = ReturnType<typeof useInbox>
