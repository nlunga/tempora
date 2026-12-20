// The product itself: address card, inbox and message viewer, kept up to
// date by live events.

import { MailOpen } from 'lucide-react'
import { useCallback, useEffect, useEffectEvent, useRef, useState } from 'react'
import { api, type DomainList } from '../lib/api'
import { type LiveEvent, type LiveStatus, LiveUpdates } from '../lib/live'
import { navigate } from '../lib/router'
import { useInbox } from '../state/inbox'
import { useMailboxes } from '../state/mailboxes'
import { AddressCard } from './AddressCard'
import { InboxPanel } from './InboxPanel'
import { MessageViewer } from './MessageViewer'

function useLive(key: string, onEvent: (e: LiveEvent) => void): LiveStatus | null {
  const [status, setStatus] = useState<LiveStatus | null>(null)
  const handler = useEffectEvent(onEvent)
  const [prevKey, setPrevKey] = useState(key)
  if (prevKey !== key) {
    setPrevKey(key)
    if (!key) setStatus(null)
  }

  // One controller per set of mailboxes: a new mailbox needs a new stream
  // that includes it.
  useEffect(() => {
    if (!key) return
    const live = new LiveUpdates({ onEvent: (e) => handler(e), onStatus: setStatus })
    live.start()
    return () => live.stop()
  }, [key])

  return status
}

export function Workspace({ selectedId }: { selectedId: string | null }) {
  const mb = useMailboxes({ autoCreate: true })
  const [domains, setDomains] = useState<DomainList | null>(null)
  const [newMail, setNewMail] = useState<Set<string>>(new Set())
  const [announcement, setAnnouncement] = useState('')
  const activeId = mb.activeId
  const { reload } = mb
  const onGone = useCallback(() => void reload(), [reload])
  const inbox = useInbox(activeId, onGone)
  const { refresh, markReadLocal, removeLocal } = inbox
  const refreshTimer = useRef<ReturnType<typeof setTimeout> | null>(null)

  useEffect(() => {
    const ctrl = new AbortController()
    api.domains(ctrl.signal).then(setDomains, () => setDomains(null))
    return () => ctrl.abort()
  }, [])

  const refreshSoon = useCallback(() => {
    if (refreshTimer.current) clearTimeout(refreshTimer.current)
    refreshTimer.current = setTimeout(() => void refresh(), 150)
  }, [refresh])

  const onEvent = useCallback(
    (e: LiveEvent) => {
      if (e.kind === 'resync') return refreshSoon()
      if (e.addressId === activeId) {
        refreshSoon()
        if (e.kind === 'message') setAnnouncement(`New message received at ${new Date().toLocaleTimeString()}`)
      } else if (e.kind === 'message') {
        setNewMail((s) => new Set(s).add(e.addressId))
      }
    },
    [activeId, refreshSoon],
  )

  const liveKey = mb.mailboxes.map((m) => m.id).sort().join(',')
  const live = useLive(liveKey, onEvent)

  const { select } = mb
  const onSelect = useCallback(
    (id: string) => {
      select(id)
      setNewMail((s) => {
        if (!s.has(id)) return s
        const n = new Set(s)
        n.delete(id)
        return n
      })
    },
    [select],
  )

  // Unread count in the tab title.
  useEffect(() => {
    const base = 'Tempora — Instant temporary email'
    document.title = inbox.unread > 0 ? `(${inbox.unread}) ${base}` : base
    return () => {
      document.title = base
    }
  }, [inbox.unread])

  const onDeleted = useCallback(
    (id: string) => {
      removeLocal([id])
      navigate('/', { keepScroll: true })
    },
    [removeLocal],
  )
  const back = useCallback(() => navigate('/', { keepScroll: true }), [])

  return (
    <div className="space-y-4">
      <AddressCard mb={mb} domains={domains} live={live} newMail={newMail} onSelect={onSelect} onRefresh={() => void refresh()} refreshing={inbox.refreshing} />
      <p className="sr-only" aria-live="polite">
        {announcement}
      </p>
      {mb.active && (
        <section
          id="inbox"
          aria-label="Inbox"
          className="card grid min-h-[28rem] grid-cols-1 overflow-hidden lg:h-[42rem] lg:grid-cols-[minmax(0,23rem)_minmax(0,1fr)]"
        >
          <div className={`${selectedId ? 'hidden lg:flex' : 'flex'} min-h-0 min-w-0 flex-col lg:border-r lg:border-line`}>
            <InboxPanel inbox={inbox} mailbox={mb.active} selectedId={selectedId} />
          </div>
          <div className={`${selectedId ? 'flex' : 'hidden lg:flex'} min-h-0 min-w-0 flex-col`}>
            {selectedId ? (
              <MessageViewer key={selectedId} messageId={selectedId} onBack={back} onOpened={markReadLocal} onDeleted={onDeleted} />
            ) : (
              <div className="m-auto flex flex-col items-center gap-3 p-8 text-center text-fg-subtle">
                <span className="grid size-14 place-items-center rounded-2xl bg-surface-2">
                  <MailOpen className="size-6" aria-hidden />
                </span>
                <p className="text-sm">Select a message to read it</p>
              </div>
            )}
          </div>
        </section>
      )}
    </div>
  )
}
