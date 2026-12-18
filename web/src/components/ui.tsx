// Small reusable UI building blocks.

import { CircleAlert, CircleCheck, Info, LoaderCircle, X } from 'lucide-react'
import { type ReactNode, useCallback, useEffect, useRef, useState } from 'react'
import { hueFor, initials } from '../lib/format'
import { type ConfirmOptions, ConfirmContext, ToastContext, type ToastKind } from './feedback'

export function Spinner({ className = 'size-4' }: { className?: string }) {
  return <LoaderCircle className={`${className} animate-spin`} aria-hidden />
}

export function Avatar({ label, className = 'size-9 text-xs' }: { label: string; className?: string }) {
  const hue = hueFor(label)
  return (
    <span
      aria-hidden
      className={`inline-grid shrink-0 place-items-center rounded-full font-semibold text-white ${className}`}
      style={{ backgroundImage: `linear-gradient(135deg, oklch(0.62 0.17 ${hue}), oklch(0.52 0.19 ${(hue + 40) % 360}))` }}
    >
      {initials(label)}
    </span>
  )
}

// ---- toasts ---------------------------------------------------------------

interface Toast {
  id: number
  kind: ToastKind
  text: string
}

export function ToastProvider({ children }: { children: ReactNode }) {
  const [toasts, setToasts] = useState<Toast[]>([])
  const next = useRef(1)
  const dismiss = useCallback((id: number) => setToasts((t) => t.filter((x) => x.id !== id)), [])
  const push = useCallback(
    (kind: ToastKind, text: string) => {
      const id = next.current++
      setToasts((t) => [...t.slice(-2), { id, kind, text }])
      setTimeout(() => dismiss(id), kind === 'error' ? 7000 : 3500)
    },
    [dismiss],
  )
  const icon = { success: CircleCheck, error: CircleAlert, info: Info }
  const tone = { success: 'text-success', error: 'text-danger', info: 'text-brand-500' }
  return (
    <ToastContext.Provider value={push}>
      {children}
      <div
        className="pointer-events-none fixed inset-x-0 bottom-4 z-50 flex flex-col items-center gap-2 px-4 sm:items-end sm:pr-6"
        role="status"
        aria-live="polite"
      >
        {toasts.map((t) => {
          const Icon = icon[t.kind]
          return (
            <div
              key={t.id}
              className="card pointer-events-auto flex w-full max-w-sm animate-pop items-start gap-3 px-4 py-3 text-sm shadow-[var(--shadow-lift)]"
            >
              <Icon className={`mt-0.5 size-4 shrink-0 ${tone[t.kind]}`} aria-hidden />
              <p className="flex-1 text-fg">{t.text}</p>
              <button className="-m-1 rounded-md p-1 text-fg-subtle hover:text-fg" onClick={() => dismiss(t.id)} aria-label="Dismiss">
                <X className="size-3.5" aria-hidden />
              </button>
            </div>
          )
        })}
      </div>
    </ToastContext.Provider>
  )
}

// ---- confirmation dialog -------------------------------------------------


export function ConfirmProvider({ children }: { children: ReactNode }) {
  const ref = useRef<HTMLDialogElement>(null)
  const [opts, setOpts] = useState<ConfirmOptions | null>(null)
  const resolver = useRef<((v: boolean) => void) | null>(null)

  const confirm = useCallback((o: ConfirmOptions) => {
    setOpts(o)
    return new Promise<boolean>((resolve) => {
      resolver.current = resolve
    })
  }, [])

  useEffect(() => {
    const d = ref.current
    if (opts && d && !d.open) d.showModal?.()
  }, [opts])

  const finish = (v: boolean) => {
    resolver.current?.(v)
    resolver.current = null
    ref.current?.close?.()
    setOpts(null)
  }

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      <dialog
        ref={ref}
        onCancel={(e) => {
          e.preventDefault()
          finish(false)
        }}
        aria-labelledby="confirm-title"
        className="card m-auto w-[calc(100%-2rem)] max-w-md p-0 text-fg backdrop:bg-black/40 backdrop:backdrop-blur-sm open:animate-pop"
      >
        {opts && (
          <form
            method="dialog"
            className="p-6"
            onSubmit={(e) => {
              e.preventDefault()
              finish(true)
            }}
          >
            <h2 id="confirm-title" className="text-lg font-semibold">
              {opts.title}
            </h2>
            <p className="mt-2 text-sm leading-6 text-fg-muted">{opts.body}</p>
            <div className="mt-6 flex justify-end gap-2">
              <button type="button" className="btn btn-secondary" onClick={() => finish(false)}>
                Cancel
              </button>
              <button
                type="submit"
                autoFocus
                className={`btn ${opts.danger ? 'bg-danger text-white hover:opacity-90' : 'btn-primary'}`}
              >
                {opts.confirmLabel}
              </button>
            </div>
          </form>
        )}
      </dialog>
    </ConfirmContext.Provider>
  )
}
