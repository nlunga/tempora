import { lazy, Suspense, useEffect } from 'react'
import { SiteFooter, SiteHeader } from './components/SiteChrome'
import { ConfirmProvider, ToastProvider } from './components/ui'
import { matchRoute, useLocationPath } from './lib/router'
import { Docs, NotFound } from './pages/Docs'
import { Home } from './pages/Home'
import { Abuse, Privacy, Terms } from './pages/Legal'

// The admin console is a separate chunk, fetched only on /admin.
const Admin = lazy(() => import('./admin/Admin'))

const TITLES: Record<string, string> = {
  privacy: 'Privacy policy',
  terms: 'Terms of service',
  abuse: 'Report abuse',
  docs: 'Documentation',
  'not-found': 'Page not found',
}

export default function App() {
  const route = matchRoute(useLocationPath())
  const isWorkspace = route.name === 'home' || route.name === 'message'

  useEffect(() => {
    const t = TITLES[route.name]
    if (t) document.title = `${t} — Tempora`
  }, [route.name])

  if (route.name === 'admin') {
    return (
      <ToastProvider>
        <ConfirmProvider>
          <Suspense fallback={null}>
            <Admin tab={route.tab} />
          </Suspense>
        </ConfirmProvider>
      </ToastProvider>
    )
  }

  return (
    <ToastProvider>
      <ConfirmProvider>
        <a
          href="#main"
          className="sr-only z-50 rounded-lg bg-brand-600 px-4 py-2 text-white focus:not-sr-only focus:fixed focus:top-3 focus:left-3"
        >
          Skip to content
        </a>
        <SiteHeader />
        <main id="main">
          {isWorkspace && <Home selectedId={route.name === 'message' ? route.messageId : null} />}
          {route.name === 'privacy' && <Privacy />}
          {route.name === 'terms' && <Terms />}
          {route.name === 'abuse' && <Abuse />}
          {route.name === 'docs' && <Docs />}
          {route.name === 'not-found' && <NotFound />}
        </main>
        <SiteFooter />
      </ConfirmProvider>
    </ToastProvider>
  )
}
