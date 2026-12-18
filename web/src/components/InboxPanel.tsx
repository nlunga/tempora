import { ArrowDownUp, Inbox as InboxIcon, Paperclip, RotateCcw, Search, SearchX, Trash2, X } from 'lucide-react'
import type { Mailbox } from '../lib/api'
import { formatRelative, senderLabel } from '../lib/format'
import { linkHandler } from '../lib/router'
import type { InboxApi } from '../state/inbox'
import { errorMessage } from '../state/mailboxes'
import { api } from '../lib/api'
import { useNow } from '../lib/hooks'
import { Avatar, Spinner } from './ui'
import { useConfirm, useToast } from './feedback'

function EmptyIllustration() {
  return (
    <svg viewBox="0 0 120 96" className="h-24 w-32" aria-hidden>
      <defs>
        <linearGradient id="empty-g" x1="0" y1="0" x2="1" y2="1">
          <stop offset="0" stopColor="oklch(0.58 0.23 290)" stopOpacity="0.2" />
          <stop offset="1" stopColor="oklch(0.73 0.13 205)" stopOpacity="0.2" />
        </linearGradient>
      </defs>
      <ellipse cx="60" cy="86" rx="40" ry="5" className="fill-line" />
      <rect x="22" y="26" width="76" height="52" rx="10" fill="url(#empty-g)" className="stroke-line-strong" strokeWidth="1.5" />
      <path d="M24 30l36 26 36-26" fill="none" className="stroke-brand-400" strokeWidth="2.5" strokeLinecap="round" strokeLinejoin="round" />
      <circle cx="96" cy="22" r="9" className="fill-accent-500" opacity="0.9" />
      <path d="M96 17v5l3 2" fill="none" stroke="#fff" strokeWidth="2" strokeLinecap="round" />
      <path d="M14 18l3 3m0-3l-3 3M106 54l2 2m0-2l-2 2" className="stroke-fg-subtle" strokeWidth="1.5" strokeLinecap="round" />
    </svg>
  )
}

interface Props {
  inbox: InboxApi
  mailbox: Mailbox
  selectedId: string | null
}

export function InboxPanel({ inbox, mailbox, selectedId }: Props) {
  const now = useNow(30_000)
  const toast = useToast()
  const confirm = useConfirm()
  const hasMessages = inbox.messages.length > 0
  const allSelected = hasMessages && inbox.selected.size === inbox.messages.length

  const bulkDelete = async () => {
    const ids = [...inbox.selected]
    if (!ids.length) return
    try {
      await api.deleteMessages(mailbox.id, ids)
      inbox.removeLocal(ids)
      toast('success', ids.length === 1 ? 'Message deleted.' : `${ids.length} messages deleted.`)
    } catch (e) {
      toast('error', errorMessage(e))
    }
  }

  const clearAll = async () => {
    const ok = await confirm({
      title: 'Delete all messages?',
      body: 'Every message in this inbox will be deleted. Your address stays active and keeps receiving mail.',
      confirmLabel: 'Delete all',
      danger: true,
    })
    if (!ok) return
    try {
      const { deleted } = await api.clearInbox(mailbox.id)
      inbox.removeLocal(inbox.messages.map((m) => m.id))
      toast('success', deleted === 1 ? '1 message deleted.' : `${deleted} messages deleted.`)
      void inbox.refresh()
    } catch (e) {
      toast('error', errorMessage(e))
    }
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex items-center gap-2 border-b border-line p-3">
        <label className="relative flex-1">
          <span className="sr-only">Search messages</span>
          <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-fg-subtle" aria-hidden />
          <input
            type="search"
            value={inbox.search}
            onChange={(e) => inbox.setSearch(e.target.value)}
            placeholder="Search sender or subject"
            maxLength={200}
            className="input h-9 pr-8 pl-9"
          />
          {inbox.search && (
            <button
              className="absolute top-1/2 right-2 -translate-y-1/2 rounded p-0.5 text-fg-subtle hover:text-fg"
              onClick={() => inbox.setSearch('')}
              aria-label="Clear search"
            >
              <X className="size-3.5" aria-hidden />
            </button>
          )}
        </label>
        <button
          className="btn btn-ghost btn-sm h-9 px-2.5"
          onClick={() => inbox.setSort(inbox.sort === 'newest' ? 'oldest' : 'newest')}
          aria-label={`Sorted ${inbox.sort} first. Change order`}
          title={inbox.sort === 'newest' ? 'Newest first' : 'Oldest first'}
        >
          <ArrowDownUp className="size-4" aria-hidden />
          <span className="hidden text-xs xl:inline">{inbox.sort === 'newest' ? 'Newest' : 'Oldest'}</span>
        </button>
      </div>

      {hasMessages && (
        <div className="flex h-11 items-center gap-3 border-b border-line px-4 text-xs text-fg-muted">
          <input
            type="checkbox"
            className="size-4 rounded accent-brand-600"
            checked={allSelected}
            ref={(el) => {
              if (el) el.indeterminate = inbox.selected.size > 0 && !allSelected
            }}
            onChange={(e) => inbox.selectAll(e.target.checked)}
            aria-label="Select all messages"
          />
          {inbox.selected.size > 0 ? (
            <>
              <span>{inbox.selected.size} selected</span>
              <button className="btn btn-danger btn-sm ml-auto" onClick={() => void bulkDelete()}>
                <Trash2 className="size-3.5" aria-hidden /> Delete
              </button>
            </>
          ) : (
            <>
              <span>
                {inbox.total} {inbox.total === 1 ? 'message' : 'messages'}
                {inbox.unread > 0 && <span className="text-brand-600 dark:text-brand-300"> · {inbox.unread} unread</span>}
              </span>
              <button className="btn btn-ghost btn-sm ml-auto text-xs" onClick={() => void clearAll()}>
                Clear inbox
              </button>
            </>
          )}
        </div>
      )}

      <div className="min-h-0 flex-1 overflow-y-auto" aria-busy={inbox.status === 'loading'}>
        {inbox.status === 'loading' && (
          <ul aria-label="Loading messages">
            {[0, 1, 2].map((i) => (
              <li key={i} className="flex gap-3 border-b border-line px-4 py-3.5">
                <div className="size-9 animate-pulse rounded-full bg-surface-2" />
                <div className="flex-1 space-y-2 py-0.5">
                  <div className="h-3 w-1/3 animate-pulse rounded bg-surface-2" />
                  <div className="h-3 w-3/4 animate-pulse rounded bg-surface-2" />
                </div>
              </li>
            ))}
          </ul>
        )}

        {inbox.status === 'error' && (
          <div className="flex flex-col items-center gap-3 px-6 py-14 text-center">
            <p className="text-sm text-danger">{inbox.error}</p>
            <button className="btn btn-secondary btn-sm" onClick={() => void inbox.refresh()}>
              <RotateCcw className="size-3.5" aria-hidden /> Retry
            </button>
          </div>
        )}

        {inbox.status === 'ready' && !hasMessages && (
          inbox.query ? (
            <div className="flex flex-col items-center gap-2 px-6 py-14 text-center">
              <SearchX className="size-8 text-fg-subtle" aria-hidden />
              <p className="font-medium">No matches</p>
              <p className="text-sm text-fg-muted">No message matches “{inbox.query}”.</p>
            </div>
          ) : (
            <div className="flex flex-col items-center px-6 py-12 text-center">
              <EmptyIllustration />
              <p className="mt-4 font-medium">Waiting for email</p>
              <p className="mt-1 max-w-xs text-sm leading-6 text-fg-muted">
                Messages sent to <span className="font-mono text-fg">{mailbox.address}</span> appear here automatically.
              </p>
              <span className="mt-4 flex items-center gap-2 text-xs text-fg-subtle">
                <InboxIcon className="size-3.5" aria-hidden /> No need to refresh
              </span>
            </div>
          )
        )}

        {hasMessages && (
          <ul aria-label="Messages">
            {inbox.messages.map((m) => {
              const label = senderLabel(m)
              const active = m.id === selectedId
              const checked = inbox.selected.has(m.id)
              return (
                <li
                  key={m.id}
                  className={`group relative flex gap-3 border-b border-line px-4 py-3.5 transition-colors ${
                    active ? 'bg-brand-500/[0.07]' : 'hover:bg-surface-2/70'
                  }`}
                >
                  {active && <span aria-hidden className="absolute inset-y-0 left-0 w-0.5 bg-brand-500" />}
                  <div className="relative shrink-0">
                    <Avatar label={label} className={`size-9 text-xs transition-opacity ${checked ? 'opacity-0' : 'group-hover:opacity-0 group-focus-within:opacity-0'}`} />
                    <input
                      type="checkbox"
                      className={`absolute inset-0 m-auto size-4 rounded accent-brand-600 ${checked ? '' : 'opacity-0 group-hover:opacity-100 focus:opacity-100'}`}
                      checked={checked}
                      onChange={() => inbox.toggle(m.id)}
                      aria-label={`Select message from ${label}`}
                    />
                  </div>
                  <a
                    href={`/message/${m.id}`}
                    onClick={linkHandler(`/message/${m.id}`, { keepScroll: true })}
                    className="min-w-0 flex-1 rounded-md after:absolute after:inset-0 after:content-[''] focus-visible:outline-none"
                    aria-current={active ? 'true' : undefined}
                  >
                    <div className="flex items-baseline gap-2">
                      <p className={`truncate text-sm ${m.is_read ? 'text-fg-muted' : 'font-semibold text-fg'}`}>{label}</p>
                      <span className="ml-auto shrink-0 text-xs text-fg-subtle tabular-nums">
                        <time dateTime={m.received_at}>{formatRelative(m.received_at, now)}</time>
                      </span>
                    </div>
                    <div className="mt-0.5 flex items-center gap-1.5">
                      {!m.is_read && <span className="size-1.5 shrink-0 rounded-full bg-brand-500" aria-label="Unread" />}
                      <p className={`truncate text-sm ${m.is_read ? 'text-fg-muted' : 'text-fg'}`}>{m.subject || '(no subject)'}</p>
                      {m.has_attachments && <Paperclip className="size-3.5 shrink-0 text-fg-subtle" aria-label="Has attachments" />}
                    </div>
                    {m.snippet && <p className="mt-0.5 truncate text-xs text-fg-subtle">{m.snippet}</p>}
                  </a>
                </li>
              )
            })}
          </ul>
        )}

        {inbox.nextCursor && (
          <div className="p-3">
            <button className="btn btn-ghost btn-sm w-full" onClick={() => void inbox.loadMore()} disabled={inbox.loadingMore}>
              {inbox.loadingMore && <Spinner />} Load more
            </button>
          </div>
        )}
      </div>
    </div>
  )
}
