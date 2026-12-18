import { type FormEvent, useState } from 'react'
import { useConfirm, useToast } from '../components/feedback'
import { Spinner } from '../components/ui'
import { formatBytes } from '../lib/format'
import { type MailboxSettings, type Settings as SettingsData, adminApi } from './api'
import { ErrorNote, Section, Toggle } from './parts'
import { errorText, formatDuration, useLoad } from './util'

interface Draft {
  lifetimeMin: string
  maxLifetimeH: string
  maxExtensions: string
  maxPerClient: string
}

const toDraft = (m: MailboxSettings): Draft => ({
  lifetimeMin: String(m.lifetime_seconds / 60),
  maxLifetimeH: String(+(m.max_lifetime_seconds / 3600).toFixed(2)),
  maxExtensions: String(m.max_extensions),
  maxPerClient: String(m.max_per_client),
})

function Field({ label, hint, children }: { label: string; hint: string; children: React.ReactNode }) {
  return (
    <label className="block text-sm">
      <span className="mb-1 block text-fg-muted">{label}</span>
      {children}
      <span className="mt-1 block text-xs text-fg-subtle">{hint}</span>
    </label>
  )
}

const FIXED_LABELS: Record<string, (v: number | boolean) => string> = {
  max_message_bytes: (v) => `Message size limit: ${formatBytes(Number(v))}`,
  max_attachment_bytes: (v) => `Attachment size limit: ${formatBytes(Number(v))}`,
  max_attachments: (v) => `Attachments per message: ${v}`,
  create_per_hour: (v) => `Address creations per client per hour: ${v}`,
  create_burst: (v) => `Creation burst: ${v}`,
  api_per_minute: (v) => `API requests per client per minute: ${v}`,
  auth_failures_per_minute: (v) => `Failed mailbox authorizations before blocking: ${v}/min`,
  tombstone_retention_seconds: (v) => `Ended-mailbox records kept for: ${formatDuration(Number(v))}`,
  mfa_available: (v) => `Administrator MFA: ${v ? 'available' : 'unavailable (TEMPORA_ADMIN_KEY not set)'}`,
  admin_networks_restricted: (v) => `Admin console network restriction: ${v ? 'on' : 'off (any network)'}`,
}

export function Settings({ canChange }: { canChange: boolean }) {
  const { data, error, setData } = useLoad(adminApi.settings)
  const toast = useToast()
  const confirm = useConfirm()
  const [draft, setDraft] = useState<Draft | null>(null)
  const [saving, setSaving] = useState(false)
  const [formError, setFormError] = useState<string | null>(null)

  if (!data) return error ? <ErrorNote text={error} /> : <Spinner className="size-6" />
  const m = data.mailbox
  // The form edits a draft; without one it shows the saved values.
  const form = draft ?? toDraft(m)
  const update = (next: Partial<SettingsData>) => setData({ ...data, ...next })

  const setGeneration = async (on: boolean) => {
    if (!on) {
      const ok = await confirm({
        title: 'Stop creating new addresses?',
        body: 'Visitors will see "temporarily unavailable". Existing mailboxes keep working and receiving mail.',
        confirmLabel: 'Disable generation',
        danger: true,
      })
      if (!ok) return
    }
    try {
      update({ mailbox: await adminApi.updateMailbox({ generation_enabled: on }) })
      toast('success', on ? 'Address generation enabled.' : 'Address generation disabled.')
    } catch (e) {
      toast('error', errorText(e))
    }
  }

  const save = async (e: FormEvent) => {
    e.preventDefault()
    setSaving(true)
    setFormError(null)
    try {
      const mailbox = await adminApi.updateMailbox({
        lifetime_seconds: Math.round(Number(form.lifetimeMin) * 60),
        max_lifetime_seconds: Math.round(Number(form.maxLifetimeH) * 3600),
        max_extensions: Number(form.maxExtensions),
        max_per_client: Number(form.maxPerClient),
      })
      update({ mailbox })
      setDraft(null)
      toast('success', 'Mailbox settings saved.')
    } catch (err) {
      setFormError(errorText(err))
    } finally {
      setSaving(false)
    }
  }

  const reset = async () => {
    try {
      update({ mailbox: await adminApi.resetMailbox() })
      setDraft(null)
      toast('success', 'Mailbox settings reverted to the configured defaults.')
    } catch (e) {
      toast('error', errorText(e))
    }
  }

  const setDomainSetting = async (change: Partial<SettingsData['domains']>) => {
    try {
      update({ domains: await adminApi.updateDomainSettings(change) })
      toast('success', 'Domain settings saved.')
    } catch (e) {
      toast('error', errorText(e))
    }
  }

  const d = data.mailbox_defaults
  return (
    <div className="space-y-5">
      <Section title="Address generation">
        <div className="flex items-center justify-between gap-4">
          <div>
            <p className="font-medium">{m.generation_enabled ? 'New addresses can be created' : 'New addresses are disabled'}</p>
            <p className="text-sm text-fg-muted">Emergency switch for abuse or maintenance. Existing mailboxes are not affected.</p>
          </div>
          <Toggle label="Address generation" checked={m.generation_enabled} disabled={!canChange} onChange={setGeneration} />
        </div>
      </Section>

      <Section title="Mailbox lifetimes and limits">
        <form onSubmit={save} className="space-y-4">
          <fieldset disabled={!canChange} className="grid gap-4 sm:grid-cols-2">
            <Field label="Lifetime (minutes)" hint={`Initial lifetime and extension step. Default ${formatDuration(d.lifetime_seconds)}.`}>
              <input className="input" type="number" min={5} step="any" required value={form.lifetimeMin}
                onChange={(e) => setDraft({ ...form, lifetimeMin: e.target.value })} />
            </Field>
            <Field label="Maximum lifetime (hours)" hint={`Hard cap from creation. Default ${formatDuration(d.max_lifetime_seconds)}.`}>
              <input className="input" type="number" min={0.1} step="any" required value={form.maxLifetimeH}
                onChange={(e) => setDraft({ ...form, maxLifetimeH: e.target.value })} />
            </Field>
            <Field label="Extensions allowed" hint={`Default ${d.max_extensions}.`}>
              <input className="input" type="number" min={0} max={data.mailbox_bounds.max_extensions} required value={form.maxExtensions}
                onChange={(e) => setDraft({ ...form, maxExtensions: e.target.value })} />
            </Field>
            <Field label="Active addresses per browser" hint={`Default ${d.max_per_client}; at most ${data.mailbox_bounds.max_per_client}.`}>
              <input className="input" type="number" min={1} max={data.mailbox_bounds.max_per_client} required value={form.maxPerClient}
                onChange={(e) => setDraft({ ...form, maxPerClient: e.target.value })} />
            </Field>
          </fieldset>
          <p className="text-xs text-fg-subtle">
            Changes apply to new addresses and to later extensions of existing ones. A mailbox's current expiry is never shortened.
          </p>
          <ErrorNote text={formError} />
          {canChange && (
            <div className="flex gap-2">
              <button className="btn btn-primary" disabled={saving}>
                {saving && <Spinner />} Save
              </button>
              <button type="button" className="btn btn-secondary" onClick={reset}>
                Revert to defaults
              </button>
            </div>
          )}
        </form>
      </Section>

      <Section title="Domain selection">
        <div className="space-y-4">
          <div className="flex items-center justify-between gap-4">
            <div>
              <p className="font-medium">Visitors may choose a domain</p>
              <p className="text-sm text-fg-muted">Otherwise a domain is assigned automatically.</p>
            </div>
            <Toggle label="Visitors may choose a domain" checked={data.domains.user_selection} disabled={!canChange}
              onChange={(v) => setDomainSetting({ user_selection: v })} />
          </div>
          <label className="block max-w-xs text-sm">
            <span className="mb-1 block text-fg-muted">Rotation strategy</span>
            <select className="input" value={data.domains.strategy} disabled={!canChange}
              onChange={(e) => setDomainSetting({ strategy: e.target.value })}>
              {data.strategies.map((s) => (
                <option key={s} value={s}>
                  {s.replaceAll('_', ' ')}
                </option>
              ))}
            </select>
          </label>
          {data.domains.strategy === 'preferred' && (
            <p className="text-sm text-fg-muted">Preferred domain: {data.domains.preferred || '(none)'}. Change it with <code>tempora-api domains settings --preferred</code>.</p>
          )}
        </div>
      </Section>

      <Section title="Set in the server environment">
        <ul className="grid gap-1 text-sm text-fg-muted sm:grid-cols-2">
          {Object.entries(data.fixed).map(([k, v]) => (
            <li key={k}>{FIXED_LABELS[k]?.(v) ?? `${k}: ${String(v)}`}</li>
          ))}
        </ul>
        <p className="mt-3 text-xs text-fg-subtle">These limits are enforced by Postfix and the services at startup; change them in the environment and restart.</p>
      </Section>
    </div>
  )
}
