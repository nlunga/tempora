import { lazy, Suspense, useEffect } from 'react'
import { SiteFooter, SiteHeader } from './components/SiteChrome'
import { ConfirmProvider, ToastProvider } from './components/ui'
import { matchRoute, useLocationPath } from './lib/router'
import { Home } from './pages/Home'

// Only the home page is in the main bundle. The admin console, the
// documentation and the legal pages are separate chunks, fetched when
// first visited.
const Admin = lazy(() => import('./admin/Admin'))
const Docs = lazy(() => import('./pages/Docs').then((m) => ({ default: m.Docs })))
const NotFound = lazy(() => import('./pages/Docs').then((m) => ({ default: m.NotFound })))
const Privacy = lazy(() => import('./pages/Legal').then((m) => ({ default: m.Privacy })))
const Terms = lazy(() => import('./pages/Legal').then((m) => ({ default: m.Terms })))
const Abuse = lazy(() => import('./pages/Legal').then((m) => ({ default: m.Abuse })))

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
          <Suspense fallback={<div className="min-h-[60vh]" aria-busy="true" />}>
            {route.name === 'privacy' && <Privacy />}
            {route.name === 'terms' && <Terms />}
            {route.name === 'abuse' && <Abuse />}
            {route.name === 'docs' && <Docs />}
            {route.name === 'not-found' && <NotFound />}
          </Suspense>
        </main>
        <SiteFooter />
      </ConfirmProvider>
    </ToastProvider>
  )
}
