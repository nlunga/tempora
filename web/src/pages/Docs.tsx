import { BookOpen, ChevronDown } from 'lucide-react'
import { Suspense, use, useEffect, useLayoutEffect, useState } from 'react'
import { nav, pages, source } from 'virtual:tempora-docs'
import { linkHandler, navigate } from '../lib/router'
import { Page } from './Legal'

// The pages are the repository's docs/, rendered to HTML at build time
// (build/docs.ts); each is a separate chunk loaded on first visit.

type Loaded = { html: string } | null
const cache = new Map<string, Promise<Loaded>>()

function load(slug: string): Promise<Loaded> {
  let p = cache.get(slug)
  if (!p) {
    p = pages[slug].load().catch(() => {
      cache.delete(slug) // a new deployment may have replaced the chunk; allow a retry
      return null
    })
    cache.set(slug, p)
  }
  return p
}

const hrefFor = (slug: string) => (slug ? `/docs/${slug}` : '/docs')

export function Docs({ slug }: { slug: string }) {
  const entry = pages[slug]

  useEffect(() => {
    document.title = `${entry ? entry.title : 'Page not found'} — Tempora`
  }, [entry])

  if (!entry) return <NotFound />
  return (
    <div className="relative">
      <div aria-hidden className="backdrop-glow pointer-events-none absolute inset-x-0 -top-16 h-80" />
      <div className="relative mx-auto grid max-w-6xl gap-6 px-4 pt-8 sm:px-6 lg:grid-cols-[15rem_minmax(0,1fr)] lg:gap-12 lg:pt-14">
        <DocsNav current={slug} />
        <Suspense fallback={<div className="min-h-[60vh]" aria-busy="true" />}>
          <DocContent key={slug} slug={slug} title={entry.title} file={entry.file} />
        </Suspense>
      </div>
    </div>
  )
}

function DocsNav({ current }: { current: string }) {
  const [open, setOpen] = useState(false)
  const [shownFor, setShownFor] = useState(current)
  // Close the mobile list after moving to another document.
  if (shownFor !== current) {
    setShownFor(current)
    setOpen(false)
  }

  const item = (slug: string, label: string) => (
    <li key={slug}>
      <a
        href={hrefFor(slug)}
        onClick={linkHandler(hrefFor(slug))}
        aria-current={slug === current ? 'page' : undefined}
        className={`block rounded-lg px-2.5 py-1.5 text-sm transition ${
          slug === current ? 'bg-brand-500/10 font-medium text-brand-700 dark:text-brand-300' : 'text-fg-muted hover:bg-surface-2 hover:text-fg'
        }`}
      >
        {label}
      </a>
    </li>
  )

  return (
    <nav aria-label="Documentation" className="lg:sticky lg:top-20 lg:max-h-[calc(100vh-6rem)] lg:self-start lg:overflow-y-auto lg:pb-8">
      <button
        type="button"
        aria-expanded={open}
        aria-controls="docs-nav-list"
        onClick={() => setOpen((o) => !o)}
        className="card flex w-full items-center justify-between px-4 py-3 text-sm font-medium text-fg lg:hidden"
      >
        <span className="flex items-center gap-2">
          <BookOpen className="size-4 text-brand-600 dark:text-brand-300" aria-hidden />
          All documents
        </span>
        <ChevronDown className={`size-4 transition ${open ? 'rotate-180' : ''}`} aria-hidden />
      </button>
      <div
        id="docs-nav-list"
        className={`${open ? 'block' : 'hidden'} card mt-2 p-3 lg:mt-0 lg:block lg:border-0 lg:bg-transparent lg:p-0 lg:shadow-none`}
      >
        <ul>{item('', 'Overview')}</ul>
        {nav.map((g) => (
          <div key={g.title} className="mt-5">
            <p className="px-2.5 text-xs font-semibold tracking-wide text-fg-subtle uppercase">{g.title}</p>
            <ul className="mt-1.5">{g.slugs.map((s) => item(s, pages[s].title))}</ul>
          </div>
        ))}
      </div>
    </nav>
  )
}

function DocContent({ slug, title, file }: { slug: string; title: string; file: string }) {
  const doc = use(load(slug))

  // Arriving with #anchor: scroll once the page is in the DOM.
  useLayoutEffect(() => {
    const id = decodeURIComponent(window.location.hash.slice(1))
    if (id) document.getElementById(id)?.scrollIntoView()
  }, [doc])

  // Links between documents stay in the app instead of reloading it.
  const onClick = (e: React.MouseEvent<HTMLDivElement>) => {
    const href = (e.target as Element).closest('a')?.getAttribute('href')
    if (!href?.startsWith('/docs') || e.defaultPrevented || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return
    e.preventDefault()
    navigate(href)
  }

  return (
    <article className="min-w-0 pb-8">
      <p className="eyebrow">Documentation</p>
      <h1 className="mt-3 text-3xl font-semibold sm:text-4xl">{title}</h1>
      {doc ? (
        // Trusted HTML: generated at build time from the repository's own
        // Markdown, with any raw HTML in it escaped (build/docs.ts).
        <div className="prose-tm mt-8" onClick={onClick} dangerouslySetInnerHTML={{ __html: doc.html }} />
      ) : (
        <p role="alert" className="mt-8 text-fg-muted">
          This page could not be loaded. Check your connection and{' '}
          <a className="font-medium text-brand-600 underline dark:text-brand-300" href={hrefFor(slug)}>
            reload
          </a>
          .
        </p>
      )}
      <p className="mt-12 border-t border-line pt-4 text-sm text-fg-subtle">
        Source:{' '}
        <a className="underline underline-offset-2 hover:text-fg" href={source + file} rel="noopener noreferrer">
          {file}
        </a>
      </p>
    </article>
  )
}

export function NotFound() {
  return (
    <Page eyebrow="404" title="Page not found" intro="This page does not exist. If you followed a link to a message, it may have been deleted or its address may have expired.">
      <p>
        <a href="/">Go to the home page</a> to get a temporary address.
      </p>
    </Page>
  )
}
