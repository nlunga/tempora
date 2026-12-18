import { CircleCheck, CircleX, LoaderCircle } from 'lucide-react'
import { useEffect, useState } from 'react'
import { ApiError, apiRequest, type ReadyStatus } from './lib/api'

type State =
  | { kind: 'loading' }
  | { kind: 'ok'; ready: ReadyStatus }
  | { kind: 'error'; message: string }

// Foundation screen: proves the frontend reaches the core backend through
// the documented API. Replaced by the product homepage in Phase 6.
export default function App() {
  const [state, setState] = useState<State>({ kind: 'loading' })

  useEffect(() => {
    const ctrl = new AbortController()
    apiRequest<ReadyStatus>('/ready', { signal: ctrl.signal })
      .then((ready) => setState({ kind: 'ok', ready }))
      .catch((e: unknown) => {
        if (ctrl.signal.aborted) return
        // A 503 still carries a readiness body, but we surface it as an error state.
        setState({ kind: 'error', message: e instanceof ApiError ? e.message : 'Unexpected error.' })
      })
    return () => ctrl.abort()
  }, [])

  return (
    <main className="mx-auto flex min-h-dvh max-w-xl flex-col justify-center gap-6 px-4">
      <h1 className="text-4xl font-semibold tracking-tight">
        <span className="bg-gradient-to-r from-brand-600 to-accent-500 bg-clip-text text-transparent">Tempora</span>
      </h1>
      <p className="text-zinc-600 dark:text-zinc-400">Development environment status</p>
      <section
        aria-live="polite"
        className="rounded-2xl border border-zinc-200 bg-white p-5 shadow-sm dark:border-zinc-800 dark:bg-zinc-900"
      >
        {state.kind === 'loading' && (
          <p className="flex items-center gap-2">
            <LoaderCircle className="size-5 animate-spin" aria-hidden /> Checking core API…
          </p>
        )}
        {state.kind === 'error' && (
          <p className="flex items-center gap-2 text-red-600 dark:text-red-400">
            <CircleX className="size-5" aria-hidden /> {state.message}
          </p>
        )}
        {state.kind === 'ok' && (
          <ul className="space-y-2">
            {Object.entries(state.ready.checks).map(([name, result]) => (
              <li key={name} className="flex items-center gap-2 capitalize">
                {result === 'ok' ? (
                  <CircleCheck className="size-5 text-green-600" aria-hidden />
                ) : (
                  <CircleX className="size-5 text-red-600" aria-hidden />
                )}
                {name}: <span className="font-medium">{result}</span>
              </li>
            ))}
          </ul>
        )}
      </section>
    </main>
  )
}
