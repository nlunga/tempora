// Typed client for the administration API (/api/v1/admin). The session
// lives in an HttpOnly cookie that this code never sees.

import { apiRequest } from '../lib/api'

export type Role = 'admin' | 'viewer'

export interface AdminUser {
  username: string
  role: Role
  mfa_enabled: boolean
}

export interface Count {
  total: number
  last_hour: number
}

export interface Alert {
  id: string
  severity: 'critical' | 'warning' | 'info'
  summary: string
  since: string
}

export interface AlertEvent extends Alert {
  status: 'firing' | 'resolved'
  at: string
}

export interface BackupStatus {
  last_attempt?: string
  last_success?: string
  last_file?: string
  last_size_bytes?: number
  last_duration_ms?: number
  last_error?: string
  schedule_enabled: boolean
  interval_seconds: number
  keep: number
  files: number
  running: boolean
}

export interface LogRecord {
  time: string
  level: string
  message: string
  attrs?: Record<string, string>
}

export interface Overview {
  generated_at: string
  version: string
  health: { name: string; ok: boolean; error?: string }[]
  generation_enabled: boolean
  volume: {
    active_mailboxes: number
    mailboxes_created_last_hour: number
    messages: number
    messages_received_last_hour: number
    message_bytes: number
    attachments: number
    attachment_bytes: number
  }
  database: {
    size_bytes: number
    schema_version: number
    latest_version: number
    pending_migrations: number
    writer: { open: number; in_use: number; wait_count: number; wait_total_ms: number }
    readers: { open: number; in_use: number; wait_count: number; wait_total_ms: number }
    error?: string
  }
  storage: { total_bytes: number; free_bytes: number; free_percent: number; error?: string }
  retention: { at: string; error?: string; total_expired: number; total_purged: number; total_orphan_files: number }
  mailer: {
    configured: boolean
    reachable: boolean
    error?: string
    version?: string
    api: { reachable: boolean; last_error: string }
    queue: {
      jobs?: Record<string, number>
      oldest_pending_age_seconds?: number
      recent_failures?: { job_id: string; state: string; attempts: number; last_error: string; updated_at: string }[]
    }
    smtp: { configured: boolean; checked: boolean; up: boolean; last_error: string; greeting_ms?: number }
    traffic: {
      recipient_checks?: Record<string, Count>
      domain_lookups?: Record<string, Count>
      lmtp?: Record<string, Count>
      deliveries?: Record<string, Count>
      size_rejections?: Count
      delivery_latency_p50_seconds?: number | null
      delivery_latency_p95_seconds?: number | null
    }
  }
  traffic: {
    requests: Record<string, Count>
    requests_last_5m: number
    error_rate_percent: number
    latency_p50_ms: number | null
    latency_p95_ms: number | null
    rate_limited: Record<string, Count>
    mailbox_auth_failures: Count
    mailbox_auth_failures_last_5m: number
    mailboxes_created: Count
    internal_errors: Count
    admin_logins: Record<string, Count>
  }
  live_streams: number
  domains: { total: number; active: number; receiving: number; health: Record<string, number> }
  backup: BackupStatus
  errors?: string[]
}

export interface OverviewResponse {
  overview: Overview
  alerts: Alert[]
  alert_history: AlertEvent[]
}

export interface AdminDomain {
  name: string
  status: 'active' | 'disabled'
  user_selectable: boolean
  accepts_mail: boolean
  health_check_enabled: boolean
  weight: number
  health: 'unknown' | 'healthy' | 'degraded' | 'failing'
  health_detail: string
  health_checked_at: string | null
  max_message_bytes: number | null
  last_assigned_at: string | null
  last_received_at: string | null
  active_addresses?: number
  created_at: string
}

export interface DomainChange {
  status?: 'active' | 'disabled'
  user_selectable?: boolean
  accepts_mail?: boolean
  health_check_enabled?: boolean
  weight?: number
  max_message_bytes?: number
}

export interface CheckResult {
  status: AdminDomain['health']
  findings: { level: string; check: string; message: string }[]
}

export interface MailboxSettings {
  generation_enabled: boolean
  lifetime_seconds: number
  max_lifetime_seconds: number
  max_extensions: number
  max_per_client: number
}

export interface Settings {
  mailbox: MailboxSettings
  mailbox_defaults: MailboxSettings
  mailbox_bounds: Record<string, number>
  domains: { user_selection: boolean; strategy: string; preferred: string }
  strategies: string[]
  fixed: Record<string, number | boolean>
}

export interface AuditEvent {
  id: string
  actor: string
  action: string
  target: string
  details: Record<string, unknown>
  created_at: string
}

const json = (method: string, body?: unknown): RequestInit => ({
  method,
  body: body === undefined ? undefined : JSON.stringify(body),
})
const seg = encodeURIComponent

export const adminApi = {
  login: (username: string, password: string, code?: string) =>
    apiRequest<AdminUser>('/admin/session', json('POST', { username, password, ...(code ? { code } : {}) })),
  session: () => apiRequest<AdminUser>('/admin/session'),
  logout: () => apiRequest<void>('/admin/session', json('DELETE')),
  overview: () => apiRequest<OverviewResponse>('/admin/overview'),
  logs: () => apiRequest<{ api: LogRecord[]; mailer: LogRecord[]; mailer_error: string }>('/admin/logs'),
  audit: (q: { before?: string; actor?: string; action?: string; limit?: number } = {}) => {
    const p = new URLSearchParams()
    for (const [k, v] of Object.entries(q)) if (v !== undefined && v !== '') p.set(k, String(v))
    const qs = p.toString()
    return apiRequest<{ events: AuditEvent[]; next_cursor: string }>(`/admin/audit${qs ? `?${qs}` : ''}`)
  },
  domains: () => apiRequest<AdminDomain[]>('/admin/domains'),
  addDomain: (name: string, change: DomainChange = {}) => apiRequest<AdminDomain>('/admin/domains', json('POST', { name, ...change })),
  updateDomain: (name: string, change: DomainChange) => apiRequest<AdminDomain>(`/admin/domains/${seg(name)}`, json('PATCH', change)),
  removeDomain: (name: string) => apiRequest<void>(`/admin/domains/${seg(name)}`, json('DELETE')),
  checkDomain: (name: string) => apiRequest<CheckResult>(`/admin/domains/${seg(name)}/check`, json('POST')),
  settings: () => apiRequest<Settings>('/admin/settings'),
  updateMailbox: (change: Partial<MailboxSettings>) => apiRequest<MailboxSettings>('/admin/settings/mailbox', json('PATCH', change)),
  resetMailbox: () => apiRequest<MailboxSettings>('/admin/settings/mailbox', json('DELETE')),
  updateDomainSettings: (change: Partial<Settings['domains']>) =>
    apiRequest<Settings['domains']>('/admin/settings/domains', json('PATCH', change)),
  runBackup: () => apiRequest<BackupStatus>('/admin/backups', json('POST')),
}
