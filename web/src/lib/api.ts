// Typed client for the Tempora public API (/api/v1). Every response uses
// either {"data": ...} or {"error": {"code", "message", "request_id"}}.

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
}

interface ErrorEnvelope {
  error?: { code?: string; message?: string; request_id?: string }
}

export async function apiRequest<T>(
  path: string,
  init: RequestInit = {},
  fetchImpl: typeof fetch = fetch,
): Promise<T> {
  let res: Response
  try {
    res = await fetchImpl(`/api/v1${path}`, {
      credentials: 'same-origin',
      ...init,
      headers: { Accept: 'application/json', ...init.headers },
    })
  } catch {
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
  return (body as { data: T }).data
}

export interface ReadyStatus {
  status: 'ready' | 'not_ready'
  checks: Record<string, 'ok' | 'fail'>
}
