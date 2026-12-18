import { Menu, Monitor, Moon, Sun, X } from 'lucide-react'
import { useEffect, useState } from 'react'
import { linkHandler } from '../lib/router'
import { type ThemePref, useTheme } from '../lib/theme'
import { Logo } from './Logo'

const YEAR = new Date().getFullYear()

const NAV = [
  { label: 'Home', href: '/' },
  { label: 'Features', href: '/#features' },
  { label: 'How it works', href: '/#how-it-works' },
  { label: 'FAQ', href: '/#faq' },
  { label: 'Docs', href: '/docs' },
]

export function ThemeSwitch() {
  const { pref, choose } = useTheme()
  const options: { value: ThemePref; label: string; Icon: typeof Sun }[] = [
    { value: 'light', label: 'Light theme', Icon: Sun },
    { value: 'system', label: 'Match system theme', Icon: Monitor },
    { value: 'dark', label: 'Dark theme', Icon: Moon },
  ]
  return (
    <div role="radiogroup" aria-label="Theme" className="inline-flex rounded-xl border border-line bg-surface-2/70 p-0.5">
      {options.map(({ value, label, Icon }) => (
        <button
          key={value}
          role="radio"
          aria-checked={pref === value}
          aria-label={label}
          title={label}
          onClick={() => choose(value)}
          className={`grid size-7 place-items-center rounded-[0.6rem] transition ${
            pref === value ? 'bg-surface text-fg shadow-xs' : 'text-fg-subtle hover:text-fg'
          }`}
        >
          <Icon className="size-3.5" aria-hidden />
        </button>
      ))}
    </div>
  )
}

export function SiteHeader() {
  const [open, setOpen] = useState(false)
  const [scrolled, setScrolled] = useState(false)

  useEffect(() => {
    const onScroll = () => setScrolled(window.scrollY > 8)
    onScroll()
    window.addEventListener('scroll', onScroll, { passive: true })
    return () => window.removeEventListener('scroll', onScroll)
  }, [])

  return (
    <header
      className={`sticky top-0 z-40 border-b transition-colors duration-200 ${
        scrolled || open ? 'border-line bg-canvas/80 backdrop-blur-xl' : 'border-transparent'
      }`}
    >
      <div className="mx-auto flex h-16 max-w-6xl items-center gap-6 px-4 sm:px-6">
        <a href="/" onClick={linkHandler('/')} className="rounded-lg" aria-label="Tempora home">
          <Logo />
        </a>
        <nav aria-label="Main" className="ml-4 hidden items-center gap-1 md:flex">
          {NAV.map((n) => (
            <a
              key={n.href}
              href={n.href}
              onClick={linkHandler(n.href)}
              className="rounded-lg px-3 py-1.5 text-sm font-medium text-fg-muted transition hover:bg-surface-2 hover:text-fg"
            >
              {n.label}
            </a>
          ))}
        </nav>
        <div className="ml-auto flex items-center gap-2">
          <ThemeSwitch />
          <button
            className="btn btn-ghost btn-icon md:hidden"
            aria-expanded={open}
            aria-controls="mobile-nav"
            aria-label={open ? 'Close menu' : 'Open menu'}
            onClick={() => setOpen((o) => !o)}
          >
            {open ? <X className="size-5" aria-hidden /> : <Menu className="size-5" aria-hidden />}
          </button>
        </div>
      </div>
      {open && (
        <nav id="mobile-nav" aria-label="Main" className="animate-fade-in border-t border-line px-4 pb-4 md:hidden">
          {NAV.map((n) => (
            <a
              key={n.href}
              href={n.href}
              onClick={(e) => {
                setOpen(false)
                linkHandler(n.href)(e)
              }}
              className="block rounded-lg px-3 py-2.5 text-[0.95rem] font-medium text-fg-muted hover:bg-surface-2 hover:text-fg"
            >
              {n.label}
            </a>
          ))}
        </nav>
      )}
    </header>
  )
}

export function SiteFooter() {
  const links = [
    { label: 'Privacy policy', href: '/privacy' },
    { label: 'Terms of service', href: '/terms' },
    { label: 'Report abuse', href: '/abuse' },
    { label: 'Documentation', href: '/docs' },
  ]
  return (
    <footer className="mt-24 border-t border-line">
      <div className="mx-auto flex max-w-6xl flex-col gap-8 px-4 py-12 sm:px-6 md:flex-row md:items-start md:justify-between">
        <div className="max-w-sm">
          <Logo />
          <p className="mt-3 text-sm leading-6 text-fg-muted">
            Private, temporary inboxes that clean up after themselves. No sign-up, no tracking, nothing kept longer than it
            needs to be.
          </p>
        </div>
        <nav aria-label="Footer" className="grid grid-cols-2 gap-x-10 gap-y-2 text-sm">
          {links.map((l) => (
            <a key={l.href} href={l.href} onClick={linkHandler(l.href)} className="text-fg-muted hover:text-fg">
              {l.label}
            </a>
          ))}
        </nav>
      </div>
      <div className="border-t border-line">
        <p className="mx-auto max-w-6xl px-4 py-5 text-xs text-fg-subtle sm:px-6">
          © {YEAR} Tempora. Disposable email for sign-ups, testing and keeping your real inbox clean.
        </p>
      </div>
    </footer>
  )
}
