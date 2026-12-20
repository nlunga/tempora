import { type FormEvent, useCallback, useState } from 'react'
import { Spinner } from '../components/ui'
import { formatDateTime } from '../lib/format'
import { type AuditEvent, type LogRecord, adminApi } from './api'
import { ErrorNote, Section } from './parts'
import { errorText, useLoad } from './util'

function details(d: Record<string, unknown>): string {
  return Object.entries(d)
    .map(([k, v]) => `${k}=${typeof v === 'object' ? JSON.stringify(v) : String(v)}`)
    .join(' ')
}

function AuditLog() {
  const [filters, setFilters] = useState({ actor: '', action: '' })
  const [applied, setApplied] = useState(filters)
  const load = useCallback(() => adminApi.audit({ ...applied, limit: 50 }), [applied])
  const { data, error, setData } = useLoad(load)
  const [more, setMore] = useState(false)
  const [moreError, setMoreError] = useState<string | null>(null)

  const loadMore = async () => {
    if (!data?.next_cursor) return
    setMore(true)
    try {
      const page = await adminApi.audit({ ...applied, limit: 50, before: data.next_cursor })
      setData({ events: [...data.events, ...page.events], next_cursor: page.next_cursor })
    } catch (e) {
      setMoreError(errorText(e))
    } finally {
      setMore(false)
    }
  }
  const apply = (e: FormEvent) => {
    e.preventDefault()
    setApplied(filters)
  }

  return (
    <Section title="Audit history">
      <form onSubmit={apply} className="mb-4 flex flex-wrap gap-2">
        <input className="input max-w-44" placeholder="Actor" aria-label="Filter by actor" value={filters.actor}
          onChange={(e) => setFilters({ ...filters, actor: e.target.value })} />
        <input className="input max-w-52" placeholder="Action prefix, e.g. domain." aria-label="Filter by action" value={filters.action}
          onChange={(e) => setFilters({ ...filters, action: e.target.value })} />
        <button className="btn btn-secondary">Filter</button>
      </form>
      <ErrorNote text={error ?? moreError} />
      {!data ? (
        !error && <Spinner className="size-6" />
      ) : data.events.length === 0 ? (
        <p className="text-sm text-fg-muted">No matching events.</p>
      ) : (
        <div className="-mx-5 overflow-x-auto">
          <table className="w-full min-w-[44rem] text-left text-sm">
            <thead className="text-xs text-fg-subtle">
              <tr className="border-b border-line">
                <th className="px-5 py-2 font-medium">Time</th>
                <th className="px-2 py-2 font-medium">Actor</th>
                <th className="px-2 py-2 font-medium">Action</th>
                <th className="px-2 py-2 font-medium">Target</th>
                <th className="px-5 py-2 font-medium">Details</th>
              </tr>
            </thead>
            <tbody>
              {data.events.map((e: AuditEvent) => (
                <tr key={e.id} className="border-b border-line last:border-0">
                  <td className="px-5 py-2 whitespace-nowrap text-fg-muted tabular-nums">{formatDateTime(e.created_at)}</td>
                  <td className="px-2 py-2">{e.actor}</td>
                  <td className="px-2 py-2 font-mono text-xs">{e.action}</td>
                  <td className="px-2 py-2">{e.target}</td>
                  <td className="px-5 py-2 font-mono text-xs text-fg-muted">{details(e.details)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {data?.next_cursor && (
        <button className="btn btn-secondary btn-sm mt-4" onClick={loadMore} disabled={more}>
          {more && <Spinner />} Load older events
        </button>
      )}
    </Section>
  )
}

function LogList({ records }: { records: LogRecord[] }) {
  if (records.length === 0) return <p className="text-sm text-fg-muted">No warnings or errors since the service started.</p>
  return (
    <ul className="max-h-96 space-y-1 overflow-y-auto font-mono text-xs">
      {records.map((r, i) => (
        <li key={`${r.time}-${i}`} className="break-words">
          <span className="text-fg-subtle">{formatDateTime(r.time)}</span>{' '}
          <span className={r.level === 'ERROR' ? 'text-danger' : 'text-warning'}>{r.level}</span> {r.message}
          {r.attrs && <span className="text-fg-muted"> {Object.entries(r.attrs).map(([k, v]) => `${k}=${v}`).join(' ')}</span>}
        </li>
      ))}
    </ul>
  )
}

function Logs() {
  const { data, error, reload } = useLoad(adminApi.logs)
  return (
    <Section title="Recent warnings and errors" action={<button className="btn btn-secondary btn-sm" onClick={reload}>Refresh</button>}>
      <ErrorNote text={error} />
      {!data ? (
        !error && <Spinner className="size-6" />
      ) : (
        <div className="grid gap-5 lg:grid-cols-2">
          <div>
            <h3 className="mb-2 text-sm font-medium">Core API</h3>
            <LogList records={data.api} />
          </div>
          <div>
            <h3 className="mb-2 text-sm font-medium">Mail service</h3>
            {data.mailer_error ? <ErrorNote text={data.mailer_error} /> : <LogList records={data.mailer} />}
          </div>
        </div>
      )}
      <p className="mt-3 text-xs text-fg-subtle">Logs never contain message content, credentials or addresses. Full logs: <code>docker compose logs</code>.</p>
    </Section>
  )
}

export function Activity() {
  return (
    <div className="space-y-5">
      <AuditLog />
      <Logs />
    </div>
  )
}
