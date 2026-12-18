import { LockKeyhole } from 'lucide-react'
import { type FormEvent, useState } from 'react'
import { ApiError } from '../lib/api'
import { Logo } from '../components/Logo'
import { Spinner } from '../components/ui'
import { type AdminUser, adminApi } from './api'
import { ErrorNote } from './parts'
import { errorText } from './util'

export function Login({ onSignedIn }: { onSignedIn: (u: AdminUser) => void }) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [code, setCode] = useState('')
  const [needCode, setNeedCode] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    try {
      onSignedIn(await adminApi.login(username, password, needCode ? code : undefined))
    } catch (err) {
      if (err instanceof ApiError && err.code === 'mfa_required') {
        setNeedCode(true)
      } else {
        setError(errorText(err))
        setCode('')
      }
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="grid min-h-dvh place-items-center bg-surface-2/40 px-4">
      <form onSubmit={submit} className="card w-full max-w-sm space-y-4 p-6" aria-labelledby="admin-login-title">
        <div className="flex items-center gap-3">
          <Logo />
        </div>
        <div>
          <h1 id="admin-login-title" className="flex items-center gap-2 text-lg font-semibold">
            <LockKeyhole className="size-4 text-brand-500" aria-hidden /> Administrator sign-in
          </h1>
          <p className="mt-1 text-sm text-fg-muted">Accounts are created by an operator with the server CLI.</p>
        </div>
        <label className="block text-sm">
          <span className="mb-1 block text-fg-muted">Username</span>
          <input className="input" autoComplete="username" required value={username} onChange={(e) => setUsername(e.target.value)} />
        </label>
        <label className="block text-sm">
          <span className="mb-1 block text-fg-muted">Password</span>
          <input
            className="input"
            type="password"
            autoComplete="current-password"
            required
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </label>
        {needCode && (
          <label className="block text-sm">
            <span className="mb-1 block text-fg-muted">Authenticator code</span>
            <input
              className="input tracking-[0.3em]"
              inputMode="numeric"
              autoComplete="one-time-code"
              pattern="[0-9]{6}"
              maxLength={6}
              required
              autoFocus
              value={code}
              onChange={(e) => setCode(e.target.value.replace(/\D/g, ''))}
            />
          </label>
        )}
        <ErrorNote text={error} />
        <button className="btn btn-primary w-full" disabled={busy}>
          {busy && <Spinner />} {needCode ? 'Verify and sign in' : 'Sign in'}
        </button>
      </form>
    </div>
  )
}
