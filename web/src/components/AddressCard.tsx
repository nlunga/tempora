import {
  Check, ChevronDown, Clock, Copy, Plus, QrCode as QrIcon, RefreshCw, RotateCcw, Timer, Trash2, TriangleAlert,
} from 'lucide-react'
import { lazy, Suspense, useRef, useState } from 'react'
import type { DomainList, Mailbox } from '../lib/api'
import { formatCountdown } from '../lib/format'
import { useNow } from '../lib/hooks'
import type { LiveStatus } from '../lib/live'
import { errorMessage, type MailboxesApi } from '../state/mailboxes'
import { LiveBadge } from './LiveBadge'
import { Spinner } from './ui'
import { useConfirm, useToast } from './feedback'

const QrCode = lazy(() => import('./QrCode'))

async function copyText(text: string): Promise<boolean> {
  try {
    await navigator.clipboard.writeText(text)
    return true
  } catch {
    return false
  }
}

function Countdown({ mailbox, now }: { mailbox: Mailbox; now: number }) {
  const start = new Date(mailbox.created_at).getTime()
  const end = new Date(mailbox.expires_at).getTime()
  const left = end - now
  const fraction = Math.min(1, Math.max(0, left / Math.max(1, end - start)))
  const urgent = left < 5 * 60_000
  const r = 15
  const c = 2 * Math.PI * r
  return (
    <div className="flex items-center gap-3">
      <svg viewBox="0 0 36 36" className="size-10 -rotate-90" aria-hidden>
        <circle cx="18" cy="18" r={r} fill="none" strokeWidth="3" className="stroke-line" />
        <circle
          cx="18" cy="18" r={r} fill="none" strokeWidth="3" strokeLinecap="round"
          strokeDasharray={c} strokeDashoffset={c * (1 - fraction)}
          className={`transition-[stroke-dashoffset] duration-1000 ease-linear ${urgent ? 'stroke-warning' : 'stroke-brand-500'}`}
        />
      </svg>
      <div>
        <p className="text-xs text-fg-subtle">Expires in</p>
        <p
          className={`font-mono text-lg font-semibold tabular-nums ${urgent ? 'text-warning' : 'text-fg'}`}
          aria-label={`Expires in ${formatCountdown(left)}`}
        >
          {formatCountdown(left)}
        </p>
      </div>
    </div>
  )
}

interface Props {
  mb: MailboxesApi
  domains: DomainList | null
  live: LiveStatus | null
  newMail: Set<string>
  onSelect: (id: string) => void
  onRefresh: () => void
  refreshing: boolean
}

export function AddressCard({ mb, domains, live, newMail, onSelect, onRefresh, refreshing }: Props) {
  const now = useNow()
  const toast = useToast()
  const confirm = useConfirm()
  const [copied, setCopied] = useState(false)
  const [qrFor, setQrFor] = useState<string | null>(null)
  const [domain, setDomain] = useState('')
  const [extending, setExtending] = useState(false)
  const addressRef = useRef<HTMLParagraphElement>(null)
  const m = mb.active
  const showQr = !!m && qrFor === m.id
  const atLimit = mb.mailboxes.length >= mb.maxAllowed
  const selectable = domains?.selection_enabled && domains.domains.length > 1

  const copy = async () => {
    if (!m) return
    if (await copyText(m.address)) {
      setCopied(true)
      setTimeout(() => setCopied(false), 1800)
    } else {
      // Clipboard blocked: select the text so the user can copy it.
      const sel = window.getSelection()
      if (addressRef.current && sel) {
        sel.selectAllChildren(addressRef.current)
        toast('info', 'Press Ctrl+C (or ⌘C) to copy the selected address.')
      }
    }
  }

  const create = async () => {
    try {
      await mb.create(selectable && domain ? domain : undefined)
      toast('success', 'New address ready.')
    } catch (e) {
      toast('error', errorMessage(e))
    }
  }

  const extend = async () => {
    if (!m) return
    setExtending(true)
    try {
      await mb.extend(m.id)
      toast('success', 'Lifetime extended.')
    } catch (e) {
      toast('error', errorMessage(e))
    } finally {
      setExtending(false)
    }
  }

  const remove = async () => {
    if (!m) return
    const ok = await confirm({
      title: 'Delete this address?',
      body: `${m.address} and all of its messages will be deleted immediately. This cannot be undone.`,
      confirmLabel: 'Delete address',
      danger: true,
    })
    if (!ok) return
    try {
      await mb.remove(m.id)
      toast('success', 'Address deleted.')
    } catch (e) {
      toast('error', errorMessage(e))
    }
  }

  if (mb.status === 'loading' || (mb.status === 'ready' && !m && mb.busy)) {
    return (
      <div className="card p-6 sm:p-8" aria-busy="true">
        <div className="h-4 w-32 animate-pulse rounded bg-surface-2" />
        <div className="mt-4 h-10 w-full max-w-md animate-pulse rounded-lg bg-surface-2" />
        <div className="mt-6 flex gap-2">
          <div className="h-10 w-28 animate-pulse rounded-xl bg-surface-2" />
          <div className="h-10 w-36 animate-pulse rounded-xl bg-surface-2" />
        </div>
        <p className="sr-only">Preparing your temporary address…</p>
      </div>
    )
  }

  if (mb.status === 'error' && !m) {
    return (
      <div className="card flex flex-col items-start gap-4 p-6 sm:p-8">
        <div className="flex items-center gap-2 text-danger">
          <TriangleAlert className="size-5" aria-hidden />
          <p className="font-medium">We couldn&apos;t load your address.</p>
        </div>
        <p className="text-sm text-fg-muted">{mb.error}</p>
        <button className="btn btn-primary" onClick={() => void mb.reload()}>
          <RotateCcw className="size-4" aria-hidden /> Try again
        </button>
      </div>
    )
  }

  if (!m) {
    return (
      <div className="card flex flex-col items-start gap-4 p-6 sm:p-8">
        {mb.expired ? (
          <>
            <div className="flex items-center gap-2 text-warning">
              <Clock className="size-5" aria-hidden />
              <p className="font-medium text-fg">Your address has expired</p>
            </div>
            <p className="text-sm text-fg-muted">
              <span className="font-mono">{mb.expired}</span> and its messages have been deleted.
            </p>
          </>
        ) : (
          <p className="text-fg-muted">{mb.error ?? 'You have no active address.'}</p>
        )}
        <button className="btn btn-primary" onClick={() => void create()} disabled={mb.busy}>
          {mb.busy ? <Spinner /> : <Plus className="size-4" aria-hidden />} Get a new address
        </button>
      </div>
    )
  }

  const canExtend = m.extensions_remaining > 0 && new Date(m.expires_at).getTime() < new Date(m.max_expires_at).getTime() - 1000

  return (
    <section aria-labelledby="your-address" className="card relative overflow-hidden">
      <div aria-hidden className="pointer-events-none absolute inset-x-0 top-0 h-px bg-gradient-to-r from-transparent via-brand-400/60 to-transparent" />
      {mb.mailboxes.length > 1 && (
        <div className="flex gap-1.5 overflow-x-auto border-b border-line px-4 pt-3 pb-2 sm:px-6" role="tablist" aria-label="Your addresses">
          {mb.mailboxes.map((x) => {
            const active = x.id === m.id
            return (
              <button
                key={x.id}
                role="tab"
                aria-selected={active}
                onClick={() => onSelect(x.id)}
                className={`relative max-w-48 shrink-0 truncate rounded-lg px-2.5 py-1 font-mono text-xs transition ${
                  active ? 'bg-brand-500/10 text-brand-700 dark:text-brand-200' : 'text-fg-muted hover:bg-surface-2 hover:text-fg'
                }`}
                title={x.address}
              >
                {x.address.split('@')[0]}
                {newMail.has(x.id) && !active && (
                  <span className="absolute top-1 right-0.5 size-1.5 rounded-full bg-accent-500" aria-label="new mail" />
                )}
              </button>
            )
          })}
        </div>
      )}

      <div className="p-5 sm:p-7">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h2 id="your-address" className="text-sm font-medium text-fg-muted">
            Your temporary address
          </h2>
          <LiveBadge status={live} />
        </div>

        <div className="mt-3 flex flex-col gap-4 lg:flex-row lg:items-center lg:justify-between">
          <p
            ref={addressRef}
            className="font-mono text-[clamp(1.15rem,4.2vw,1.9rem)] leading-tight font-semibold tracking-tight wrap-anywhere text-fg selection:bg-accent-300/60"
          >
            {/* On narrow screens wrap after the @ rather than mid-word. */}
            {m.address.slice(0, m.address.indexOf('@') + 1)}
            <wbr />
            {m.address.slice(m.address.indexOf('@') + 1)}
          </p>
          <div className="flex shrink-0 items-center gap-2">
            <button className="btn btn-primary min-w-28" onClick={() => void copy()} aria-live="polite">
              {copied ? <Check className="size-4" aria-hidden /> : <Copy className="size-4" aria-hidden />}
              {copied ? 'Copied' : 'Copy'}
            </button>
            <button
              className={`btn btn-secondary btn-icon ${showQr ? 'border-brand-400' : ''}`}
              onClick={() => setQrFor(showQr ? null : (m?.id ?? null))}
              aria-expanded={showQr}
              aria-label="Show QR code"
              title="QR code"
            >
              <QrIcon className="size-4" aria-hidden />
            </button>
          </div>
        </div>

        {showQr && (
          <div className="mt-4 flex animate-fade-in items-center gap-4 rounded-2xl border border-line bg-surface-2 p-4">
            <Suspense fallback={<div className="grid size-32 place-items-center"><Spinner /></div>}>
              <div className="overflow-hidden rounded-xl bg-white p-1.5 shadow-xs">
                <QrCode value={m.address} className="size-32" />
              </div>
            </Suspense>
            <p className="text-sm leading-6 text-fg-muted">Scan to use this address on your phone. The QR code contains only the email address, not access to the inbox.</p>
          </div>
        )}

        <div className="mt-6 flex flex-col gap-4 border-t border-line pt-5 sm:flex-row sm:items-center sm:justify-between">
          <div className="flex items-center gap-4">
            <Countdown mailbox={m} now={now} />
            {canExtend && (
              <button className="btn btn-ghost btn-sm" onClick={() => void extend()} disabled={extending} title="Extend the lifetime">
                {extending ? <Spinner /> : <Timer className="size-4" aria-hidden />} Extend
              </button>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2">
            <button className="btn btn-secondary" onClick={onRefresh} disabled={refreshing} aria-label="Refresh inbox">
              <RefreshCw className={`size-4 ${refreshing ? 'animate-spin' : ''}`} aria-hidden />
              <span className="hidden sm:inline">Refresh</span>
            </button>
            <div className="flex">
              {selectable && (
                <label className="relative">
                  <span className="sr-only">Domain for the new address</span>
                  <select
                    value={domain}
                    onChange={(e) => setDomain(e.target.value)}
                    className="h-10 appearance-none rounded-l-xl border border-r-0 border-line bg-surface py-0 pr-8 pl-3 text-sm text-fg hover:border-line-strong"
                  >
                    <option value="">Any domain</option>
                    {domains.domains.map((d) => (
                      <option key={d} value={d}>
                        @{d}
                      </option>
                    ))}
                  </select>
                  <ChevronDown className="pointer-events-none absolute top-3 right-2.5 size-4 text-fg-subtle" aria-hidden />
                </label>
              )}
              <button
                className={`btn btn-secondary ${selectable ? 'rounded-l-none' : ''}`}
                onClick={() => void create()}
                disabled={mb.busy || atLimit}
                title={atLimit ? `You can have up to ${mb.maxAllowed} addresses at once. Delete one to create another.` : undefined}
              >
                {mb.busy ? <Spinner /> : <Plus className="size-4" aria-hidden />} New address
              </button>
            </div>
            <button className="btn btn-ghost btn-icon text-fg-subtle hover:text-danger" onClick={() => void remove()} aria-label="Delete this address" title="Delete address">
              <Trash2 className="size-4" aria-hidden />
            </button>
          </div>
        </div>
        {atLimit && mb.maxAllowed > 1 && (
          <p className="mt-3 text-xs text-fg-subtle">
            You have {mb.maxAllowed} active addresses, the maximum. Delete one to create another.
          </p>
        )}
      </div>
    </section>
  )
}
