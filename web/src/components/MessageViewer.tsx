import {
  ArrowLeft, Download, File, FileArchive, FileImage, FileText, MailX, PackageX, RotateCcw, ShieldCheck, Trash2, TriangleAlert,
} from 'lucide-react'
import { useEffect, useMemo, useState } from 'react'
import { ApiError, api, type Attachment, type Message } from '../lib/api'
import { canRunCode } from '../lib/attachments'
import { formatBytes, formatDateTime, senderLabel } from '../lib/format'
import { linkify } from '../lib/linkify'
import { errorMessage } from '../state/mailboxes'
import { HtmlPreview } from './HtmlPreview'
import { Avatar, Spinner } from './ui'
import { useConfirm, useToast } from './feedback'

function FileIcon({ type }: { type: string }) {
  const cls = 'size-5'
  if (type.startsWith('image/')) return <FileImage className={cls} aria-hidden />
  if (type.startsWith('text/') || type === 'application/pdf') return <FileText className={cls} aria-hidden />
  if (/zip|compressed|rar|gzip|7z/.test(type)) return <FileArchive className={cls} aria-hidden />
  return <File className={cls} aria-hidden />
}

function AttachmentItem({ a }: { a: Attachment }) {
  const risky = canRunCode(a.filename)
  return (
    <li>
      <a
        href={api.attachmentUrl(a.id)}
        download={a.filename}
        className={`group flex items-center gap-3 rounded-xl border bg-surface p-3 transition hover:shadow-xs ${
          risky ? 'border-warning/50 hover:border-warning' : 'border-line hover:border-brand-300 dark:hover:border-brand-700'
        }`}
      >
        <span
          className={`grid size-10 shrink-0 place-items-center rounded-lg ${
            risky ? 'bg-warning/10 text-warning' : 'bg-brand-500/10 text-brand-600 dark:text-brand-300'
          }`}
        >
          {risky ? <TriangleAlert className="size-5" aria-hidden /> : <FileIcon type={a.content_type} />}
        </span>
        <span className="min-w-0 flex-1">
          <span className="block truncate text-sm font-medium text-fg">{a.filename}</span>
          <span className="block text-xs text-fg-subtle">
            {formatBytes(a.size_bytes)}
            {a.is_inline && ' · inline image'}
          </span>
          {risky && <span className="block text-xs font-medium text-warning">Can run programs on your device. Open only if you trust the sender.</span>}
        </span>
        <Download className="size-4 text-fg-subtle transition group-hover:text-brand-500" aria-label={`Download ${a.filename}`} />
      </a>
    </li>
  )
}

function Body({ text }: { text: string }) {
  const parts = useMemo(() => linkify(text), [text])
  return (
    <div className="font-sans text-[0.95rem] leading-7 break-words whitespace-pre-wrap text-fg">
      {parts.map((p, i) =>
        p.kind === 'text' ? (
          <span key={i}>{p.text}</span>
        ) : (
          <a
            key={i}
            href={p.href}
            target="_blank"
            rel="noopener noreferrer nofollow"
            referrerPolicy="no-referrer"
            className="text-brand-600 underline decoration-brand-300 underline-offset-2 hover:decoration-brand-600 dark:text-brand-300"
          >
            {p.text}
          </a>
        ),
      )}
    </div>
  )
}

interface Props {
  messageId: string
  onBack: () => void
  onOpened: (id: string) => void
  onDeleted: (id: string) => void
}

export function MessageViewer({ messageId, onBack, onOpened, onDeleted }: Props) {
  const [state, setState] = useState<{ status: 'loading' } | { status: 'ready'; msg: Message } | { status: 'error'; notFound: boolean; text: string }>({
    status: 'loading',
  })
  const [attempt, setAttempt] = useState(0)
  const [deleting, setDeleting] = useState(false)
  const [view, setView] = useState<'text' | 'html'>('text')
  const toast = useToast()
  const confirm = useConfirm()

  useEffect(() => {
    const ctrl = new AbortController()
    api
      .message(messageId, ctrl.signal)
      .then((msg) => {
        setState({ status: 'ready', msg })
        onOpened(messageId)
      })
      .catch((e: unknown) => {
        if (ctrl.signal.aborted) return
        const notFound = e instanceof ApiError && (e.status === 404 || e.status === 410)
        setState({ status: 'error', notFound, text: errorMessage(e) })
      })
    return () => ctrl.abort()
  }, [messageId, attempt, onOpened])

  const remove = async () => {
    const ok = await confirm({ title: 'Delete this message?', body: 'The message and its attachments will be deleted immediately.', confirmLabel: 'Delete', danger: true })
    if (!ok) return
    setDeleting(true)
    try {
      await api.deleteMessage(messageId)
      toast('success', 'Message deleted.')
      onDeleted(messageId)
    } catch (e) {
      toast('error', errorMessage(e))
      setDeleting(false)
    }
  }

  const backButton = (
    <button className="btn btn-ghost btn-sm -ml-2 lg:hidden" onClick={onBack}>
      <ArrowLeft className="size-4" aria-hidden /> Inbox
    </button>
  )

  if (state.status === 'loading') {
    return (
      <div className="flex-1 p-6" aria-busy="true">
        {backButton}
        <div className="mt-2 h-6 w-2/3 animate-pulse rounded bg-surface-2" />
        <div className="mt-6 flex gap-3">
          <div className="size-10 animate-pulse rounded-full bg-surface-2" />
          <div className="flex-1 space-y-2">
            <div className="h-3 w-1/3 animate-pulse rounded bg-surface-2" />
            <div className="h-3 w-1/4 animate-pulse rounded bg-surface-2" />
          </div>
        </div>
        <div className="mt-8 space-y-2.5">
          {[90, 75, 82, 40].map((w) => (
            <div key={w} className="h-3 animate-pulse rounded bg-surface-2" style={{ width: `${w}%` }} />
          ))}
        </div>
      </div>
    )
  }

  if (state.status === 'error') {
    return (
      <div className="flex flex-1 flex-col p-6">
        {backButton}
        <div className="m-auto flex max-w-xs flex-col items-center gap-3 py-12 text-center">
          <MailX className="size-9 text-fg-subtle" aria-hidden />
          <p className="font-medium">{state.notFound ? 'Message not found' : 'Could not open this message'}</p>
          <p className="text-sm text-fg-muted">
            {state.notFound ? 'It may have been deleted, or its address has expired.' : state.text}
          </p>
          {!state.notFound && (
            <button className="btn btn-secondary btn-sm" onClick={() => {
                setState({ status: 'loading' })
                setAttempt((a) => a + 1)
              }}>
              <RotateCcw className="size-3.5" aria-hidden /> Retry
            </button>
          )}
        </div>
      </div>
    )
  }

  const m = state.msg
  const label = senderLabel(m)
  const files = m.attachments
  return (
    <article className="flex min-w-0 flex-1 animate-fade-in flex-col" aria-labelledby="message-subject">
      <header className="border-b border-line px-5 pt-4 pb-5 sm:px-7">
        <div className="flex items-center justify-between">
          {backButton}
          <button className="btn btn-ghost btn-sm ml-auto text-fg-subtle hover:text-danger" onClick={() => void remove()} disabled={deleting}>
            {deleting ? <Spinner /> : <Trash2 className="size-4" aria-hidden />} Delete
          </button>
        </div>
        <h2 id="message-subject" className="mt-2 text-xl leading-snug font-semibold break-words sm:text-2xl">
          {m.subject || '(no subject)'}
        </h2>
        <div className="mt-4 flex items-start gap-3">
          <Avatar label={label} className="size-10 text-sm" />
          <div className="min-w-0 flex-1 text-sm">
            <p className="truncate">
              <span className="font-semibold text-fg">{label}</span>
              {m.from_address && m.from_name && <span className="text-fg-subtle"> &lt;{m.from_address}&gt;</span>}
            </p>
            <p className="truncate text-fg-muted">To {m.to_address}</p>
          </div>
          <p className="shrink-0 text-right text-xs text-fg-subtle">
            <time dateTime={m.sent_at ?? m.received_at}>{formatDateTime(m.sent_at ?? m.received_at)}</time>
            <span className="block">{formatBytes(m.size_bytes)}</span>
          </p>
        </div>
      </header>

      <div className="flex flex-1 flex-col overflow-y-auto px-5 py-6 sm:px-7">
        {m.has_html && (
          <div role="radiogroup" aria-label="Message format" className="mb-4 inline-flex self-start rounded-xl border border-line bg-surface-2/70 p-0.5 text-xs font-medium">
            {(['text', 'html'] as const).map((v) => (
              <button
                key={v}
                role="radio"
                aria-checked={view === v}
                onClick={() => setView(v)}
                className={`rounded-[0.6rem] px-3 py-1 transition ${view === v ? 'bg-surface text-fg shadow-xs' : 'text-fg-muted hover:text-fg'}`}
              >
                {v === 'text' ? 'Plain text' : 'HTML'}
              </button>
            ))}
          </div>
        )}
        {view === 'html' && m.has_html ? (
          <HtmlPreview messageId={m.id} subject={m.subject} />
        ) : (
          <>
            <p className="mb-5 flex items-start gap-2 rounded-xl bg-surface-2 px-3 py-2.5 text-xs leading-5 text-fg-muted">
              <ShieldCheck className="mt-0.5 size-3.5 shrink-0 text-success" aria-hidden />
              {m.text_from_html
                ? 'This email was written in HTML and is shown as plain text, so no images, styling or tracking pixels are loaded.'
                : 'Shown as plain text. Images, styling and tracking pixels are not loaded.'}
              {m.has_html && ' Switch to HTML for the original layout in an isolated frame.'}
            </p>
            {m.text_body.trim() ? <Body text={m.text_body} /> : <p className="text-sm text-fg-subtle italic">This message has no text content.</p>}
          </>
        )}

        {(files.length > 0 || m.omitted_attachments > 0) && (
          <section className="mt-8 border-t border-line pt-6" aria-label="Attachments">
            <h3 className="mb-3 text-sm font-semibold">
              {files.length} {files.length === 1 ? 'attachment' : 'attachments'}
            </h3>
            {files.length > 0 && <ul className="grid gap-2 sm:grid-cols-2">{files.map((a) => <AttachmentItem key={a.id} a={a} />)}</ul>}
            {m.omitted_attachments > 0 && (
              <p className="mt-3 flex items-center gap-2 text-xs text-fg-muted">
                <PackageX className="size-4 text-warning" aria-hidden />
                {m.omitted_attachments === 1
                  ? '1 attachment was too large or over the limit and was not stored.'
                  : `${m.omitted_attachments} attachments were too large or over the limit and were not stored.`}
              </p>
            )}
            <p className="mt-3 text-xs text-fg-subtle">Attachments come from unknown senders. Only open files you expected.</p>
          </section>
        )}
      </div>
    </article>
  )
}
