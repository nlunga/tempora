import type { LiveStatus } from '../lib/live'

const LABELS: Record<LiveStatus, { text: string; tone: string; pulse?: boolean; hint: string }> = {
  connecting: { text: 'Connecting', tone: 'bg-fg-subtle', hint: 'Connecting for live updates.' },
  live: { text: 'Live', tone: 'bg-success', pulse: true, hint: 'New messages appear instantly.' },
  reconnecting: { text: 'Reconnecting', tone: 'bg-warning', hint: 'Live connection interrupted; reconnecting.' },
  polling: { text: 'Auto-refresh', tone: 'bg-accent-500', hint: 'Checking for new messages every few seconds.' },
  paused: { text: 'Paused', tone: 'bg-fg-subtle', hint: 'Updates pause while this tab is in the background.' },
  offline: { text: 'Offline', tone: 'bg-danger', hint: 'You appear to be offline.' },
}

export function LiveBadge({ status }: { status: LiveStatus | null }) {
  if (!status) return null
  const l = LABELS[status]
  return (
    <span className="badge border border-line bg-surface-2/60 text-fg-muted" title={l.hint} role="status" aria-label={`Inbox connection: ${l.text}. ${l.hint}`}>
      <span className="relative flex size-2">
        {l.pulse && <span className={`absolute inline-flex size-full animate-ping rounded-full opacity-60 ${l.tone}`} />}
        <span className={`relative inline-flex size-2 rounded-full ${l.tone}`} />
      </span>
      {l.text}
    </span>
  )
}
