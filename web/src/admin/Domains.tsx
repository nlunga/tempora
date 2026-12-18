import { Plus, Stethoscope, Trash2 } from 'lucide-react'
import { type FormEvent, useState } from 'react'
import { useConfirm, useToast } from '../components/feedback'
import { Spinner } from '../components/ui'
import { formatRelative } from '../lib/format'
import { type AdminDomain, type CheckResult, type DomainChange, adminApi } from './api'
import { ErrorNote, Section, Toggle } from './parts'
import { errorText, useLoad } from './util'

const HEALTH_TONE: Record<AdminDomain['health'], string> = {
  healthy: 'bg-success/10 text-success',
  degraded: 'bg-warning/10 text-warning',
  failing: 'bg-danger/10 text-danger',
  unknown: 'bg-surface-2 text-fg-muted',
}

export function Domains({ canChange }: { canChange: boolean }) {
  const { data, error, reload, setData } = useLoad(adminApi.domains)
  const toast = useToast()
  const confirm = useConfirm()
  const [name, setName] = useState('')
  const [adding, setAdding] = useState(false)
  const [checks, setChecks] = useState<Record<string, CheckResult | 'running'>>({})

  const replace = (d: AdminDomain) =>
    setData((list) => list?.map((x) => (x.name === d.name ? { ...d, active_addresses: x.active_addresses } : x)) ?? null)

  const change = async (d: AdminDomain, c: DomainChange, describe: string) => {
    if (c.status === 'disabled' || c.accepts_mail === false) {
      const ok = await confirm({
        title: `${describe} ${d.name}?`,
        body:
          c.status === 'disabled'
            ? 'No new addresses will be created on this domain. Existing addresses keep receiving mail unless you also stop accepting mail.'
            : 'All mail to this domain will be rejected at SMTP, including mail for existing addresses.',
        confirmLabel: describe,
        danger: true,
      })
      if (!ok) return
    }
    try {
      replace(await adminApi.updateDomain(d.name, c))
      toast('success', `${d.name} updated.`)
    } catch (e) {
      toast('error', errorText(e))
    }
  }

  const add = async (e: FormEvent) => {
    e.preventDefault()
    setAdding(true)
    try {
      const d = await adminApi.addDomain(name)
      setName('')
      toast('success', `${d.name} added. Run a check once its DNS is in place.`)
      reload()
    } catch (err) {
      toast('error', errorText(err))
    } finally {
      setAdding(false)
    }
  }

  const check = async (d: AdminDomain) => {
    setChecks((c) => ({ ...c, [d.name]: 'running' }))
    try {
      const r = await adminApi.checkDomain(d.name)
      setChecks((c) => ({ ...c, [d.name]: r }))
      reload()
    } catch (e) {
      setChecks((c) => {
        const next = { ...c }
        delete next[d.name]
        return next
      })
      toast('error', errorText(e))
    }
  }

  const remove = async (d: AdminDomain) => {
    const ok = await confirm({
      title: `Remove ${d.name}?`,
      body: 'Only domains that have never had addresses can be removed. Disable it instead to keep its history.',
      confirmLabel: 'Remove',
      danger: true,
    })
    if (!ok) return
    try {
      await adminApi.removeDomain(d.name)
      toast('success', `${d.name} removed.`)
      reload()
    } catch (e) {
      toast('error', errorText(e))
    }
  }

  return (
    <Section title="Receiving domains">
      <ErrorNote text={error} />
      {canChange && (
        <form onSubmit={add} className="mb-4 flex gap-2">
          <label className="sr-only" htmlFor="new-domain">
            New domain
          </label>
          <input id="new-domain" className="input max-w-xs" placeholder="mail.example.com" value={name} onChange={(e) => setName(e.target.value)} required />
          <button className="btn btn-primary" disabled={adding}>
            {adding ? <Spinner /> : <Plus className="size-4" aria-hidden />} Add domain
          </button>
        </form>
      )}
      {!data ? (
        !error && <Spinner className="size-6" />
      ) : (
        <div className="-mx-5 overflow-x-auto">
          <table className="w-full min-w-[52rem] text-left text-sm">
            <thead className="text-xs text-fg-subtle">
              <tr className="border-b border-line">
                <th className="px-5 py-2 font-medium">Domain</th>
                <th className="px-2 py-2 font-medium">Health</th>
                <th className="px-2 py-2 font-medium">Active</th>
                <th className="px-2 py-2 font-medium">Selectable</th>
                <th className="px-2 py-2 font-medium">Accepts mail</th>
                <th className="px-2 py-2 font-medium">Addresses</th>
                <th className="px-2 py-2 font-medium">Last mail</th>
                <th className="px-5 py-2" />
              </tr>
            </thead>
            <tbody>
              {data.map((d) => {
                const c = checks[d.name]
                return (
                  <tr key={d.name} className="border-b border-line align-top last:border-0">
                    <td className="px-5 py-3 font-medium">
                      {d.name}
                      {d.weight === 0 && <span className="ml-2 text-xs text-fg-subtle">(out of rotation)</span>}
                    </td>
                    <td className="px-2 py-3">
                      <span className={`badge ${HEALTH_TONE[d.health]}`} title={d.health_detail || undefined}>
                        {d.health}
                      </span>
                      {d.health_checked_at && <div className="mt-1 text-xs text-fg-subtle">{formatRelative(d.health_checked_at)}</div>}
                      {c && c !== 'running' && (
                        <ul className="mt-2 max-w-xs space-y-0.5 text-xs text-fg-muted">
                          {c.findings.filter((f) => f.level !== 'ok').map((f) => (
                            <li key={f.check + f.message}>
                              {f.level}: {f.message}
                            </li>
                          ))}
                        </ul>
                      )}
                    </td>
                    <td className="px-2 py-3">
                      <Toggle label={`${d.name} active`} checked={d.status === 'active'} disabled={!canChange}
                        onChange={(v) => change(d, { status: v ? 'active' : 'disabled' }, v ? 'Enable' : 'Disable')} />
                    </td>
                    <td className="px-2 py-3">
                      <Toggle label={`${d.name} selectable by visitors`} checked={d.user_selectable} disabled={!canChange}
                        onChange={(v) => change(d, { user_selectable: v }, 'Update')} />
                    </td>
                    <td className="px-2 py-3">
                      <Toggle label={`${d.name} accepts mail`} checked={d.accepts_mail} disabled={!canChange}
                        onChange={(v) => change(d, { accepts_mail: v }, v ? 'Accept mail for' : 'Stop accepting mail for')} />
                    </td>
                    <td className="px-2 py-3 tabular-nums">{d.active_addresses ?? 0}</td>
                    <td className="px-2 py-3 text-fg-muted">{d.last_received_at ? formatRelative(d.last_received_at) : 'never'}</td>
                    <td className="px-5 py-3">
                      {canChange && (
                        <div className="flex justify-end gap-1">
                          <button className="btn btn-ghost btn-sm" onClick={() => check(d)} disabled={c === 'running'}>
                            {c === 'running' ? <Spinner /> : <Stethoscope className="size-3.5" aria-hidden />} Check DNS
                          </button>
                          <button className="btn btn-danger btn-sm btn-icon" onClick={() => remove(d)} aria-label={`Remove ${d.name}`}>
                            <Trash2 className="size-3.5" aria-hidden />
                          </button>
                        </div>
                      )}
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        </div>
      )}
      <p className="mt-4 text-xs text-fg-subtle">
        Changes apply to new addresses immediately and reach SMTP within 30 seconds. Weights and size limits: <code>tempora-api domains update</code>.
      </p>
    </Section>
  )
}
