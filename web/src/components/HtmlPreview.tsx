// Sanitized HTML email, rendered by the isolated preview origin inside a
// sandboxed iframe. The application never inserts email HTML into its own
// document; the frame's origin receives no cookies, and scripts are
// disabled both by this sandbox and by the preview's own CSP.

import { ImageOff, Images, RotateCcw, ShieldCheck } from 'lucide-react'
import { useEffect, useState } from 'react'
import { ApiError, api } from '../lib/api'
import { errorMessage } from '../state/mailboxes'
import { Spinner } from './ui'

/** No scripts, no same-origin access, no forms or top navigation. Links
 *  open in a new tab. Fixed here rather than taken from the server. */
export const PREVIEW_SANDBOX = 'allow-popups allow-popups-to-escape-sandbox'

type State =
  | { status: 'loading' }
  | { status: 'ready'; url: string }
  | { status: 'error'; text: string; unavailable: boolean }

export function HtmlPreview({ messageId, subject }: { messageId: string; subject: string }) {
  const [remote, setRemote] = useState(false)
  const [attempt, setAttempt] = useState(0)
  const [state, setState] = useState<State>({ status: 'loading' })

  // Each view needs a fresh ticket: tickets open their document once.
  useEffect(() => {
    const ctrl = new AbortController()
    api
      .createPreview(messageId, remote, ctrl.signal)
      .then((p) => setState({ status: 'ready', url: p.url }))
      .catch((e: unknown) => {
        if (ctrl.signal.aborted) return
        const unavailable = e instanceof ApiError && (e.code === 'preview_unavailable' || e.code === 'no_html')
        setState({ status: 'error', text: errorMessage(e), unavailable })
      })
    return () => ctrl.abort()
  }, [messageId, remote, attempt])

  const reload = (nextRemote: boolean) => {
    setState({ status: 'loading' })
    setRemote(nextRemote)
    setAttempt((a) => a + 1)
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col gap-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 rounded-xl bg-surface-2 px-3 py-2.5 text-xs leading-5 text-fg-muted">
        <ShieldCheck className="size-3.5 shrink-0 text-success" aria-hidden />
        <span className="flex-1">
          {remote
            ? 'Remote images are loaded. The sender can see your IP address and when you opened this email.'
            : 'Sanitised HTML shown in an isolated frame with scripts disabled. Remote images are blocked so the sender cannot track when you open it.'}
        </span>
        <button
          className="btn btn-ghost btn-sm h-7 px-2 text-xs"
          onClick={() => reload(!remote)}
          title={remote ? 'Block remote images again' : 'Loading images reveals your IP address to the sender'}
        >
          {remote ? <ImageOff className="size-3.5" aria-hidden /> : <Images className="size-3.5" aria-hidden />}
          {remote ? 'Block images' : 'Load remote images'}
        </button>
      </div>

      {state.status === 'loading' && (
        <div className="grid min-h-80 flex-1 place-items-center rounded-xl border border-line" aria-busy="true">
          <Spinner className="size-5 text-fg-subtle" />
        </div>
      )}
      {state.status === 'error' && (
        <div className="flex min-h-60 flex-col items-center justify-center gap-3 rounded-xl border border-line p-6 text-center">
          <p className="text-sm text-fg-muted">
            {state.unavailable ? 'The HTML version is not available on this server. The text version is shown instead.' : state.text}
          </p>
          {!state.unavailable && (
            <button className="btn btn-secondary btn-sm" onClick={() => reload(remote)}>
              <RotateCcw className="size-3.5" aria-hidden /> Retry
            </button>
          )}
        </div>
      )}
      {state.status === 'ready' && (
        <iframe
          key={state.url}
          src={state.url}
          title={`Email content: ${subject || 'no subject'}`}
          sandbox={PREVIEW_SANDBOX}
          referrerPolicy="no-referrer"
          loading="lazy"
          className="min-h-[70vh] w-full flex-1 rounded-xl border border-line bg-white lg:min-h-0"
        />
      )}
    </div>
  )
}
