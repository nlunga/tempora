// The administrator console (/admin). Loaded on demand so it adds nothing
// to the public site's bundle.

import { LogOut } from 'lucide-react'
import { useEffect, useState } from 'react'
import { Logo } from '../components/Logo'
import { ThemeSwitch } from '../components/SiteChrome'
import { useToast } from '../components/feedback'
import { Spinner } from '../components/ui'
import { ApiError } from '../lib/api'
import { type AdminTab, linkHandler, navigate } from '../lib/router'
import { Activity } from './Activity'
import { type AdminUser, adminApi } from './api'
import { Domains } from './Domains'
import { Login } from './Login'
import { Overview } from './Overview'
import { ErrorNote } from './parts'
import { errorText } from './util'
import { Settings } from './Settings'

const TABS: { tab: AdminTab; label: string; href: string }[] = [
  { tab: 'overview', label: 'Overview', href: '/admin' },
  { tab: 'domains', label: 'Domains', href: '/admin/domains' },
  { tab: 'settings', label: 'Settings', href: '/admin/settings' },
  { tab: 'activity', label: 'Activity', href: '/admin/activity' },
]

export default function Admin({ tab }: { tab: AdminTab }) {
  const [user, setUser] = useState<AdminUser | null | undefined>(undefined)
  const [error, setError] = useState<string | null>(null)
  const toast = useToast()

  useEffect(() => {
    document.title = 'Administration — Tempora'
    adminApi.session().then(setUser, (e: unknown) => {
      if (e instanceof ApiError && (e.status === 401 || e.status === 404)) setUser(null)
      else setError(errorText(e))
    })
  }, [])

  if (error) return <div className="mx-auto max-w-md p-8"><ErrorNote text={error} /></div>
  if (user === undefined) return <div className="grid min-h-dvh place-items-center"><Spinner className="size-6" /></div>
  if (user === null) return <Login onSignedIn={setUser} />

  const canChange = user.role === 'admin'
  const signOut = async () => {
    try {
      await adminApi.logout()
    } catch (e) {
      toast('error', errorText(e))
    }
    setUser(null)
    navigate('/admin', { replace: true })
  }

  return (
    <div className="min-h-dvh bg-surface-2/40">
      <header className="border-b border-line bg-surface">
        <div className="mx-auto flex max-w-7xl flex-wrap items-center gap-4 px-4 py-3 sm:px-6">
          <Logo />
          <span className="badge bg-brand-500/10 text-brand-600 dark:text-brand-300">Admin</span>
          <nav aria-label="Admin sections" className="order-last flex w-full gap-1 overflow-x-auto sm:order-none sm:w-auto">
            {TABS.map((t) => (
              <a
                key={t.tab}
                href={t.href}
                onClick={linkHandler(t.href)}
                aria-current={tab === t.tab ? 'page' : undefined}
                className={`btn btn-sm ${tab === t.tab ? 'bg-surface-2 text-fg' : 'btn-ghost'}`}
              >
                {t.label}
              </a>
            ))}
          </nav>
          <div className="ml-auto flex items-center gap-3">
            <ThemeSwitch />
            <span className="hidden text-sm text-fg-muted sm:inline">
              {user.username} · {user.role}
            </span>
            <button className="btn btn-ghost btn-sm" onClick={signOut}>
              <LogOut className="size-3.5" aria-hidden /> Sign out
            </button>
          </div>
        </div>
      </header>
      <main id="main" className="mx-auto max-w-7xl px-4 py-6 sm:px-6">
        {!canChange && (
          <p className="mb-5 rounded-xl border border-line bg-surface px-4 py-2 text-sm text-fg-muted">
            You are signed in with the read-only viewer role.
          </p>
        )}
        {tab === 'overview' && <Overview canChange={canChange} />}
        {tab === 'domains' && <Domains canChange={canChange} />}
        {tab === 'settings' && <Settings canChange={canChange} />}
        {tab === 'activity' && <Activity />}
      </main>
    </div>
  )
}
