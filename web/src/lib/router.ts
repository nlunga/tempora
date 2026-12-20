// A minimal client-side router: a handful of static routes and one
// parameterised route do not justify a routing library.

import { useSyncExternalStore } from 'react'

export type Route =
  | { name: 'home' }
  | { name: 'message'; messageId: string }
  | { name: 'privacy' }
  | { name: 'terms' }
  | { name: 'abuse' }
  | { name: 'docs'; slug: string }
  | { name: 'not-found' }
  | { name: 'admin'; tab: AdminTab }

export type AdminTab = 'overview' | 'domains' | 'settings' | 'activity'
const ADMIN_TABS: AdminTab[] = ['domains', 'settings', 'activity']

const ID = /^[0-9a-hjkmnp-tv-z]{26}$/

export function matchRoute(pathname: string): Route {
  const path = pathname.replace(/\/+$/, '') || '/'
  switch (path) {
    case '/':
      return { name: 'home' }
    case '/privacy':
      return { name: 'privacy' }
    case '/terms':
      return { name: 'terms' }
    case '/abuse':
      return { name: 'abuse' }
    case '/docs':
      return { name: 'docs', slug: '' }
    case '/admin':
      return { name: 'admin', tab: 'overview' }
  }
  const a = /^\/admin\/([a-z]+)$/.exec(path)
  if (a && (ADMIN_TABS as string[]).includes(a[1])) return { name: 'admin', tab: a[1] as AdminTab }
  // Document slugs come from file names: /docs/deployment, /docs/diagrams/cleanup-lifecycle.
  const d = /^\/docs\/([a-z0-9-]+(?:\/[a-z0-9-]+)?)$/.exec(path)
  if (d) return { name: 'docs', slug: d[1] }
  const m = /^\/message\/([^/]+)$/.exec(path)
  if (m && ID.test(m[1])) return { name: 'message', messageId: m[1] }
  return { name: 'not-found' }
}

const listeners = new Set<() => void>()

function subscribe(fn: () => void) {
  listeners.add(fn)
  window.addEventListener('popstate', fn)
  return () => {
    listeners.delete(fn)
    window.removeEventListener('popstate', fn)
  }
}

export function navigate(to: string, opts: { replace?: boolean; keepScroll?: boolean } = {}) {
  if (to === window.location.pathname + window.location.hash) return
  if (opts.replace) window.history.replaceState(null, '', to)
  else window.history.pushState(null, '', to)
  listeners.forEach((fn) => fn())
  const hash = to.split('#')[1]
  if (hash) {
    requestAnimationFrame(() => document.getElementById(hash)?.scrollIntoView({ behavior: 'smooth' }))
  } else if (!opts.keepScroll) {
    window.scrollTo({ top: 0 })
  }
}

export function useLocationPath(): string {
  return useSyncExternalStore(subscribe, () => window.location.pathname)
}

/** Click handler for in-app links: lets the browser handle modified clicks. */
export function linkHandler(to: string, opts?: { keepScroll?: boolean }) {
  return (e: React.MouseEvent<HTMLAnchorElement>) => {
    if (e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    e.preventDefault()
    navigate(to, opts)
  }
}
