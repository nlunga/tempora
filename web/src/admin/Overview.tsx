import { CircleAlert, DatabaseBackup, Info, RefreshCw, TriangleAlert } from 'lucide-react'
import { useState } from 'react'
import { useToast } from '../components/feedback'
import { Spinner } from '../components/ui'
import { formatBytes, formatDateTime, formatRelative } from '../lib/format'
import { type Alert, type Count, type Overview as OverviewData, adminApi } from './api'
import { Dot, ErrorNote, Section, Stat } from './parts'
import { errorText, formatDuration, useLoad } from './util'

const SEVERITY = {
  critical: { Icon: CircleAlert, cls: 'border-danger/30 bg-danger/5 text-danger' },
  warning: { Icon: TriangleAlert, cls: 'border-warning/30 bg-warning/5 text-warning' },
  info: { Icon: Info, cls: 'border-line bg-surface-2 text-fg-muted' },
}

function Alerts({ alerts }: { alerts: Alert[] }) {
  if (alerts.length === 0) {
    return (
      <p className="rounded-xl border border-success/30 bg-success/5 px-4 py-3 text-sm text-success">
        No active alerts. All monitored conditions are within thresholds.
      </p>
    )
  }
  return (
    <ul className="space-y-2" aria-label="Active alerts">
      {alerts.map((a) => {
        const { Icon, cls } = SEVERITY[a.severity]
        return (
          <li key={a.id} className={`flex items-start gap-3 rounded-xl border px-4 py-3 text-sm ${cls}`}>
            <Icon className="mt-0.5 size-4 shrink-0" aria-hidden />
            <div className="min-w-0 flex-1">
              <p className="text-fg">{a.summary}</p>
              <p className="mt-0.5 text-xs text-fg-subtle">
                {a.severity} · {a.id} · since {formatRelative(a.since)}
              </p>
            </div>
          </li>
        )
      })}
    </ul>
  )
}

const hour = (c?: Count) => c?.last_hour ?? 0
const total = (c?: Count) => c?.total ?? 0

function MailFlow({ m }: { m: OverviewData['mailer'] }) {
  if (!m.configured) return <p className="text-sm text-fg-muted">Mail service monitoring is not configured (TEMPORA_MAILER_STATUS_URL).</p>
  if (!m.reachable) return <ErrorNote text={`The mail service cannot be reached: ${m.error ?? 'unknown error'}`} />
  const r = m.traffic.recipient_checks ?? {}
  const d = m.traffic.deliveries ?? {}
  const jobs = m.queue.jobs ?? {}
  const depth = (jobs.queued ?? 0) + (jobs.processing ?? 0) + (jobs.retry ?? 0)
  const p95 = m.traffic.delivery_latency_p95_seconds
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap gap-x-6 gap-y-2">
        <Dot ok={m.smtp.configured ? (m.smtp.checked ? m.smtp.up : null) : null} label={`SMTP ${m.smtp.configured ? (m.smtp.up ? 'accepting connections' : m.smtp.checked ? 'unavailable' : 'not checked yet') : 'probe not configured'}`} />
        <Dot ok={m.api.reachable} label={m.api.reachable ? 'Mail service reaches the API' : 'Mail service cannot reach the API'} />
      </div>
      <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        <Stat label="Recipients accepted (1 h)" value={hour(r.accepted)} hint={`${total(r.accepted)} since start`} />
        <Stat
          label="Recipients rejected (1 h)"
          value={hour(r.unknown_recipient) + hour(r.unknown_domain)}
          hint={`${hour(r.unknown_recipient)} unknown address · ${hour(r.unknown_domain)} unknown domain`}
        />
        <Stat label="Delivered (1 h)" value={hour(d.delivered)} hint={p95 != null ? `p95 ${p95}s to store` : 'no deliveries yet'} />
        <Stat
          label="Failures (1 h)"
          value={hour(d.failed) + hour(r.lookup_error)}
          hint={`${hour(d.retry)} retries · ${hour(m.traffic.size_rejections)} too large`}
          tone={hour(d.failed) > 0 ? 'bad' : undefined}
        />
        <Stat label="Queue depth" value={depth} hint={m.queue.oldest_pending_age_seconds != null ? `oldest ${formatDuration(m.queue.oldest_pending_age_seconds)}` : 'empty'} tone={depth > 0 ? 'warn' : undefined} />
        <Stat label="Failed jobs" value={jobs.failed ?? 0} tone={(jobs.failed ?? 0) > 0 ? 'bad' : undefined} hint="kept for recovery" />
      </dl>
      {(m.queue.recent_failures?.length ?? 0) > 0 && (
        <details className="text-sm">
          <summary className="cursor-pointer text-fg-muted">Recent failed or retrying jobs</summary>
          <ul className="mt-2 space-y-1 font-mono text-xs">
            {m.queue.recent_failures!.map((f) => (
              <li key={f.job_id} className="truncate">
                {f.state} · {f.attempts}× · {f.last_error} <span className="text-fg-subtle">({f.job_id})</span>
              </li>
            ))}
          </ul>
        </details>
      )}
      <p className="text-xs text-fg-subtle">
        Postfix does not report connections to Tempora, so SMTP activity is measured as the recipient checks and policy requests Postfix makes.
      </p>
    </div>
  )
}

export function Overview({ canChange }: { canChange: boolean }) {
  const { data, error, reload, setData } = useLoad(adminApi.overview, 30_000)
  const toast = useToast()
  const [backingUp, setBackingUp] = useState(false)

  if (!data) return error ? <ErrorNote text={error} /> : <Spinner className="size-6" />
  const o = data.overview
  const t = o.traffic
  const backup = async () => {
    setBackingUp(true)
    try {
      const b = await adminApi.runBackup()
      setData({ ...data, overview: { ...o, backup: b } })
      toast('success', `Backup written: ${b.last_file}`)
    } catch (e) {
      toast('error', errorText(e))
    } finally {
      setBackingUp(false)
    }
  }

  return (
    <div className="space-y-5">
      <div className="flex items-center justify-between gap-3">
        <p className="text-sm text-fg-muted">
          Updated {formatDateTime(o.generated_at)} · version {o.version}
        </p>
        <button className="btn btn-secondary btn-sm" onClick={reload}>
          <RefreshCw className="size-3.5" aria-hidden /> Refresh
        </button>
      </div>
      <ErrorNote text={error} />
      {o.errors?.map((e) => <ErrorNote key={e} text={`Could not read ${e}`} />)}
      <Section title="Alerts">
        <Alerts alerts={data.alerts} />
      </Section>

      <div className="grid gap-5 lg:grid-cols-2">
        <Section title="Service health">
          <div className="flex flex-wrap gap-x-6 gap-y-2">
            {o.health.map((h) => (
              <Dot key={h.name} ok={h.ok} label={h.ok ? h.name : `${h.name}: ${h.error}`} />
            ))}
            <Dot ok={o.generation_enabled} label={o.generation_enabled ? 'Address generation on' : 'Address generation OFF'} />
          </div>
          <dl className="mt-4 grid grid-cols-2 gap-4 sm:grid-cols-3">
            <Stat label="Active mailboxes" value={o.volume.active_mailboxes} hint={`${o.volume.mailboxes_created_last_hour} created in 1 h`} />
            <Stat label="Stored messages" value={o.volume.messages} hint={`${o.volume.messages_received_last_hour} received in 1 h`} />
            <Stat label="Live streams" value={o.live_streams} />
            <Stat label="Domains receiving" value={`${o.domains.receiving}/${o.domains.total}`} tone={o.domains.receiving === 0 ? 'bad' : undefined}
              hint={o.domains.health.failing ? `${o.domains.health.failing} failing` : undefined} />
            <Stat label="Expired (since start)" value={o.retention.total_expired} hint={o.retention.error ? 'last sweep failed' : o.retention.at ? `swept ${formatRelative(o.retention.at)}` : undefined} />
          </dl>
        </Section>

        <Section title="API traffic and abuse">
          <dl className="grid grid-cols-2 gap-4 sm:grid-cols-3">
            <Stat label="Requests (5 min)" value={t.requests_last_5m} hint={`${t.error_rate_percent.toFixed(1)}% server errors`}
              tone={t.error_rate_percent >= 5 ? 'bad' : undefined} />
            <Stat label="Latency p50 / p95" value={t.latency_p50_ms == null ? '—' : `${t.latency_p50_ms} / ${t.latency_p95_ms} ms`} />
            <Stat label="Addresses created (1 h)" value={hour(t.mailboxes_created)} />
            <Stat label="Rate limited (1 h)" value={Object.values(t.rate_limited).reduce((n, c) => n + c.last_hour, 0)}
              hint={Object.entries(t.rate_limited).filter(([, c]) => c.last_hour > 0).map(([k, c]) => `${k} ${c.last_hour}`).join(' · ') || 'none'} />
            <Stat label="Failed mailbox auth (1 h)" value={hour(t.mailbox_auth_failures)} hint={`${t.mailbox_auth_failures_last_5m} in 5 min`} />
            <Stat label="Admin sign-in failures (1 h)" value={hour(t.admin_logins.failure)} tone={hour(t.admin_logins.failure) > 0 ? 'warn' : undefined} />
          </dl>
        </Section>
      </div>

      <Section title="Mail flow">
        <MailFlow m={o.mailer} />
      </Section>

      <div className="grid gap-5 lg:grid-cols-2">
        <Section title="Database and storage">
          <ErrorNote text={o.database.error ?? o.storage.error ?? null} />
          <dl className="grid grid-cols-2 gap-4 sm:grid-cols-3">
            <Stat label="Database size" value={formatBytes(o.database.size_bytes)} hint={`schema v${o.database.schema_version}`} />
            <Stat label="Write waits" value={o.database.writer.wait_count} hint={`${o.database.writer.wait_total_ms} ms total (lock contention)`} />
            <Stat label="Attachments" value={formatBytes(o.volume.attachment_bytes)} hint={`${o.volume.attachments} files`} />
            <Stat label="Disk free" value={o.storage.total_bytes ? `${o.storage.free_percent.toFixed(1)}%` : '—'}
              hint={o.storage.total_bytes ? `${formatBytes(o.storage.free_bytes)} of ${formatBytes(o.storage.total_bytes)}` : undefined}
              tone={o.storage.total_bytes && o.storage.free_percent < 10 ? 'bad' : undefined} />
            <Stat label="Internal errors (1 h)" value={hour(t.internal_errors)} tone={hour(t.internal_errors) > 0 ? 'warn' : undefined} />
          </dl>
        </Section>

        <Section
          title="Backups"
          action={
            canChange && (
              <button className="btn btn-secondary btn-sm" onClick={backup} disabled={backingUp || o.backup.running}>
                {backingUp ? <Spinner /> : <DatabaseBackup className="size-3.5" aria-hidden />} Back up now
              </button>
            )
          }
        >
          <dl className="grid grid-cols-2 gap-4">
            <Stat label="Last successful backup" value={o.backup.last_success ? formatRelative(o.backup.last_success) : 'never'}
              hint={o.backup.last_file ? `${o.backup.last_file} · ${formatBytes(o.backup.last_size_bytes ?? 0)}` : undefined}
              tone={o.backup.last_success ? undefined : 'warn'} />
            <Stat label="Schedule" value={o.backup.schedule_enabled ? `every ${formatDuration(o.backup.interval_seconds)}` : 'disabled'}
              hint={`${o.backup.files} kept of ${o.backup.keep}`} />
          </dl>
          {o.backup.last_error && <div className="mt-3"><ErrorNote text={`Last attempt failed: ${o.backup.last_error}`} /></div>}
          <p className="mt-3 text-xs text-fg-subtle">Backups stay on this server. Copy them elsewhere regularly.</p>
        </Section>
      </div>

      {data.alert_history.length > 0 && (
        <Section title="Alert history">
          <ul className="space-y-1 text-sm">
            {data.alert_history.map((e) => (
              <li key={`${e.id}-${e.at}-${e.status}`} className="flex gap-3">
                <span className="w-40 shrink-0 text-fg-subtle tabular-nums">{formatDateTime(e.at)}</span>
                <span className={e.status === 'firing' ? 'text-danger' : 'text-success'}>{e.status}</span>
                <span className="truncate text-fg-muted">{e.summary}</span>
              </li>
            ))}
          </ul>
        </Section>
      )}
    </div>
  )
}
