// Typed client for the Tempora public API (/api/v1). Every response uses
// either {"data": ...} or {"error": {"code", "message", "request_id"}}.
// Mailbox credentials live in HttpOnly cookies that this code never sees.

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly requestId?: string

  constructor(status: number, code: string, message: string, requestId?: string) {
    super(message)
    this.name = 'ApiError'
    this.status = status
    this.code = code
    this.requestId = requestId
  }

  /** The mailbox no longer exists or has expired for this browser. */
  get mailboxGone(): boolean {
    return this.status === 410 || this.code === 'mailbox_not_found'
  }
}

interface ErrorEnvelope {
  error?: { code?: string; message?: string; request_id?: string }
}

const MUTATING = new Set(['POST', 'PUT', 'PATCH', 'DELETE'])

export async function apiRequest<T>(
  path: string,
  init: RequestInit = {},
  fetchImpl: typeof fetch = fetch,
): Promise<T> {
  const method = (init.method ?? 'GET').toUpperCase()
  const headers: Record<string, string> = { Accept: 'application/json' }
  // Required by the API's CSRF protection on state-changing requests.
  if (MUTATING.has(method)) headers['X-Tempora-Request'] = '1'
  if (typeof init.body === 'string') headers['Content-Type'] = 'application/json'

  let res: Response
  try {
    res = await fetchImpl(`/api/v1${path}`, {
      credentials: 'same-origin',
      ...init,
      headers: { ...headers, ...(init.headers as Record<string, string> | undefined) },
    })
  } catch (e) {
    if (e instanceof DOMException && e.name === 'AbortError') throw e
    throw new ApiError(0, 'network_error', 'Unable to reach Tempora. Check your connection.')
  }

  let body: unknown = null
  if (res.headers.get('content-type')?.includes('application/json')) {
    body = await res.json().catch(() => null)
  }

  if (!res.ok) {
    const err = (body as ErrorEnvelope | null)?.error
    throw new ApiError(
      res.status,
      err?.code ?? 'http_error',
      err?.message ?? `Request failed with status ${res.status}.`,
      err?.request_id,
    )
  }
  return (body as { data: T } | null)?.data as T
}

// ---- types (see api/openapi.yaml) ---------------------------------------

export interface Mailbox {
  id: string
  address: string
  domain: string
  created_at: string
  expires_at: string
  max_expires_at: string
  extensions_remaining: number
}

export interface MailboxList {
  addresses: Mailbox[]
  max_allowed: number
}

export interface DomainList {
  selection_enabled: boolean
  domains: string[]
}

export interface MessageSummary {
  id: string
  from_address: string
  from_name: string
  subject: string
  snippet: string
  received_at: string
  size_bytes: number
  has_attachments: boolean
  is_read: boolean
}

export interface InboxPage {
  messages: MessageSummary[]
  next_cursor: string | null
  total: number
  unread: number
}

export interface Attachment {
  id: string
  filename: string
  content_type: string
  size_bytes: number
  content_id?: string
  is_inline: boolean
}

export interface Message extends MessageSummary {
  mailbox_id: string
  to_address: string
  sent_at: string | null
  text_body: string
  text_from_html: boolean
  has_html: boolean
  attachments: Attachment[]
  omitted_attachments: number
}

export type SortOrder = 'newest' | 'oldest'

/** A single-use link to the sanitized HTML on the isolated preview origin. */
export interface Preview {
  url: string
  expires_at: string
  sandbox: string
  remote_images: boolean
}

// ---- endpoints ------------------------------------------------------------

const json = (v: unknown) => JSON.stringify(v)

export const api = {
  domains: (signal?: AbortSignal) => apiRequest<DomainList>('/domains', { signal }),
  listMailboxes: (signal?: AbortSignal) => apiRequest<MailboxList>('/addresses', { signal }),
  createMailbox: (domain?: string) =>
    apiRequest<Mailbox>('/addresses', { method: 'POST', body: domain ? json({ domain }) : undefined }),
  extendMailbox: (id: string) => apiRequest<Mailbox>(`/addresses/${id}/refresh`, { method: 'POST' }),
  deleteMailbox: (id: string) => apiRequest<void>(`/addresses/${id}`, { method: 'DELETE' }),

  inbox: (id: string, q: { cursor?: string | null; search?: string; sort?: SortOrder; limit?: number }, signal?: AbortSignal) => {
    const p = new URLSearchParams()
    if (q.limit) p.set('limit', String(q.limit))
    if (q.cursor) p.set('cursor', q.cursor)
    if (q.search) p.set('q', q.search)
    if (q.sort && q.sort !== 'newest') p.set('sort', q.sort)
    const qs = p.toString()
    return apiRequest<InboxPage>(`/inbox/${id}${qs ? `?${qs}` : ''}`, { signal })
  },
  clearInbox: (id: string) => apiRequest<{ deleted: number }>(`/inbox/${id}`, { method: 'DELETE' }),
  deleteMessages: (id: string, messageIds: string[]) =>
    apiRequest<{ deleted: number }>(`/inbox/${id}/delete`, { method: 'POST', body: json({ message_ids: messageIds }) }),

  message: (id: string, signal?: AbortSignal) => apiRequest<Message>(`/messages/${id}`, { signal }),
  deleteMessage: (id: string) => apiRequest<void>(`/messages/${id}`, { method: 'DELETE' }),
  createPreview: (id: string, remoteImages: boolean, signal?: AbortSignal) =>
    apiRequest<Preview>(`/messages/${id}/preview`, { method: 'POST', body: json({ remote_images: remoteImages }), signal }),
  attachmentUrl: (id: string) => `/api/v1/attachments/${id}`,
}
