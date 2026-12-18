import {
  Bell, Clock3, Copy, EyeOff, Globe, Inbox, KeyRound, Layers, MoonStar, Paperclip, ShieldCheck, Smartphone, Sparkles,
  Timer, Trash2, UserX,
} from 'lucide-react'
import { Workspace } from '../components/Workspace'
import { linkHandler } from '../lib/router'

const STEPS = [
  { Icon: Copy, title: 'Copy your address', text: 'A private address is created the moment you arrive. One click copies it.' },
  { Icon: Globe, title: 'Use it anywhere', text: 'Sign up for a newsletter, a trial, a download or a test account without handing over your real email.' },
  { Icon: Inbox, title: 'Read, then let it go', text: 'Mail appears here instantly. When the timer runs out, the address and every message are deleted.' },
]

const PRIVACY = [
  { Icon: UserX, title: 'No account, no profile', text: 'There is nothing to sign up for. We never ask for your name, phone number or real email address.' },
  { Icon: KeyRound, title: 'Only you can open your inbox', text: 'Knowing an address is not enough to read it. Access needs a private key stored in a secure, HttpOnly cookie in your browser.' },
  { Icon: EyeOff, title: 'Senders can’t track you', text: 'Messages open as plain text. The HTML view runs in an isolated frame with scripts disabled, and remote images and tracking pixels stay blocked unless you choose to load them.' },
  { Icon: Trash2, title: 'Deleted, not archived', text: 'Messages and attachments are permanently deleted when an address expires or when you delete them.' },
]

const FEATURES = [
  { Icon: Bell, title: 'Live inbox', text: 'New mail appears within moments, without refreshing. Updates pause when the tab is in the background.' },
  { Icon: Layers, title: 'Several addresses', text: 'Keep a few addresses side by side for different sites, and switch between them in one click.' },
  { Icon: Globe, title: 'Choose your domain', text: 'Where more than one receiving domain is offered, pick the one you prefer.' },
  { Icon: Paperclip, title: 'Safe attachments', text: 'Download attachments with strict safety headers. Files that could run code are never opened in the browser.' },
  { Icon: Timer, title: 'Extend when needed', text: 'Need a little longer? Extend an address’s lifetime a few times, up to a fixed maximum.' },
  { Icon: Smartphone, title: 'Any device', text: 'Works on phones, tablets and desktops. Scan a QR code to use your address on another device.' },
  { Icon: MoonStar, title: 'Light and dark', text: 'Follows your system theme, or choose your own.' },
  { Icon: Sparkles, title: 'Open API', text: 'Everything the site does is available through a documented REST API for testing and automation.' },
]

const FAQ = [
  {
    q: 'How long does an address last?',
    a: 'By default an address lasts two hours and can be extended a few times, up to 24 hours in total. The timer on your address shows exactly how long is left. The operator of this service can configure these limits.',
  },
  {
    q: 'Can someone else read my messages if they know my address?',
    a: 'No. Reading an inbox requires a random, high-entropy key that only your browser holds, in a cookie scripts cannot read. If you clear your cookies or switch browsers, you lose access to that inbox too.',
  },
  {
    q: 'Can I send email from Tempora?',
    a: 'No. Tempora only receives mail. It never sends, forwards or replies, which also means it cannot be used to send spam.',
  },
  {
    q: 'Why does some email not arrive?',
    a: 'Some services refuse to send to disposable addresses. Tempora also refuses messages over its size limit and mail for addresses that have expired; the sender then receives an error from their own mail provider.',
  },
  {
    q: 'Is Tempora anonymous?',
    a: 'It is private, not anonymous. We keep as little as possible and delete it quickly, but your network provider, the hosting provider and applicable law can still affect your privacy. Read the privacy policy for details.',
  },
  {
    q: 'What should I not use it for?',
    a: 'Anything important: bank accounts, password resets you will need later, or anything illegal. Once an address expires, it is gone for good, and anyone who learns an address can send mail to it, so treat addresses as short-lived.',
  },
]

export function Home({ selectedId }: { selectedId: string | null }) {
  return (
    <>
      <section className="relative">
        <div aria-hidden className="backdrop-glow pointer-events-none absolute inset-x-0 -top-16 h-[36rem]" />
        <div aria-hidden className="backdrop-grid pointer-events-none absolute inset-x-0 -top-16 h-[30rem]" />
        <div className="relative mx-auto max-w-6xl px-4 pt-10 sm:px-6 sm:pt-16">
          <div className="mx-auto max-w-3xl text-center">
            <p className="eyebrow">Disposable email, done properly</p>
            <h1 className="mt-4 text-[clamp(2.4rem,6vw,4.1rem)] leading-[1.05] font-semibold">
              An inbox for <span className="text-gradient">right now</span>.
            </h1>
            <p className="mx-auto mt-5 max-w-2xl text-lg leading-8 text-fg-muted">
              Get a private, temporary email address the moment you arrive. Receive real mail, read it here, and let it
              delete itself when you’re done.
            </p>
            <ul className="mt-6 flex flex-wrap items-center justify-center gap-x-6 gap-y-2 text-sm text-fg-muted">
              {[
                [ShieldCheck, 'No sign-up'],
                [EyeOff, 'No tracking'],
                [Clock3, 'Deletes itself'],
              ].map(([Icon, text]) => {
                const I = Icon as typeof ShieldCheck
                return (
                  <li key={text as string} className="flex items-center gap-1.5">
                    <I className="size-4 text-brand-500" aria-hidden /> {text as string}
                  </li>
                )
              })}
            </ul>
          </div>
          <div className="mx-auto mt-10 max-w-5xl sm:mt-12">
            <Workspace selectedId={selectedId} />
          </div>
        </div>
      </section>

      <section id="how-it-works" className="mx-auto mt-28 max-w-6xl px-4 sm:px-6">
        <div className="max-w-2xl">
          <p className="eyebrow">How it works</p>
          <h2 className="mt-3 text-3xl font-semibold sm:text-4xl">Three steps. No account.</h2>
        </div>
        <ol className="mt-10 grid gap-4 md:grid-cols-3">
          {STEPS.map(({ Icon, title, text }, i) => (
            <li key={title} className="card relative p-6">
              <span className="absolute top-5 right-6 font-mono text-sm text-fg-subtle">0{i + 1}</span>
              <span className="grid size-11 place-items-center rounded-xl bg-gradient-to-br from-brand-500 to-accent-500 text-white shadow-sm">
                <Icon className="size-5" aria-hidden />
              </span>
              <h3 className="mt-5 text-lg font-semibold">{title}</h3>
              <p className="mt-2 text-sm leading-6 text-fg-muted">{text}</p>
            </li>
          ))}
        </ol>
      </section>

      <section id="privacy" className="mx-auto mt-28 max-w-6xl px-4 sm:px-6">
        <div className="card overflow-hidden">
          <div className="grid gap-10 p-6 sm:p-10 lg:grid-cols-[0.9fr_1.1fr]">
            <div>
              <p className="eyebrow">Privacy first</p>
              <h2 className="mt-3 text-3xl font-semibold sm:text-4xl">Built to forget.</h2>
              <p className="mt-4 leading-7 text-fg-muted">
                Tempora keeps the minimum it needs to deliver your mail and deletes it on schedule. No analytics, no
                advertising, no third-party scripts.
              </p>
              <a href="/privacy" onClick={linkHandler('/privacy')} className="btn btn-secondary mt-6">
                Read the privacy policy
              </a>
            </div>
            <ul className="grid gap-6 sm:grid-cols-2">
              {PRIVACY.map(({ Icon, title, text }) => (
                <li key={title}>
                  <Icon className="size-5 text-brand-500" aria-hidden />
                  <h3 className="mt-3 font-semibold">{title}</h3>
                  <p className="mt-1.5 text-sm leading-6 text-fg-muted">{text}</p>
                </li>
              ))}
            </ul>
          </div>
        </div>
      </section>

      <section id="features" className="mx-auto mt-28 max-w-6xl px-4 sm:px-6">
        <div className="max-w-2xl">
          <p className="eyebrow">Features</p>
          <h2 className="mt-3 text-3xl font-semibold sm:text-4xl">Everything a throwaway inbox should be.</h2>
        </div>
        <ul className="mt-10 grid gap-x-8 gap-y-10 sm:grid-cols-2 lg:grid-cols-4">
          {FEATURES.map(({ Icon, title, text }) => (
            <li key={title}>
              <span className="grid size-10 place-items-center rounded-xl border border-line bg-surface text-brand-600 shadow-xs dark:text-brand-300">
                <Icon className="size-[1.1rem]" aria-hidden />
              </span>
              <h3 className="mt-4 font-semibold">{title}</h3>
              <p className="mt-1.5 text-sm leading-6 text-fg-muted">{text}</p>
            </li>
          ))}
        </ul>
      </section>

      <section id="faq" className="mx-auto mt-28 max-w-3xl px-4 sm:px-6">
        <p className="eyebrow text-center">FAQ</p>
        <h2 className="mt-3 text-center text-3xl font-semibold sm:text-4xl">Questions, answered.</h2>
        <div className="mt-10 divide-y divide-line rounded-[var(--radius-card)] border border-line bg-surface">
          {FAQ.map(({ q, a }) => (
            <details key={q} className="group px-5 sm:px-6">
              <summary className="flex cursor-pointer list-none items-center justify-between gap-4 py-5 font-medium [&::-webkit-details-marker]:hidden">
                {q}
                <span aria-hidden className="grid size-6 shrink-0 place-items-center rounded-full border border-line text-fg-subtle transition group-open:rotate-45">
                  +
                </span>
              </summary>
              <p className="-mt-1 pb-5 text-sm leading-7 text-fg-muted">{a}</p>
            </details>
          ))}
        </div>
      </section>
    </>
  )
}
