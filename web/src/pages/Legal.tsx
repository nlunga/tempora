// Privacy policy, terms of service and abuse reporting. The texts describe
// what the software actually does; operators should review them and set
// their contact address (VITE_TEMPORA_ABUSE_EMAIL) before going live.

import type { ReactNode } from 'react'
import { linkHandler } from '../lib/router'

const CONTACT = (import.meta.env.VITE_TEMPORA_ABUSE_EMAIL as string | undefined)?.trim() || ''
const UPDATED = 'December 2026'

export function Page({ eyebrow, title, intro, children }: { eyebrow: string; title: string; intro: ReactNode; children: ReactNode }) {
  return (
    <div className="relative">
      <div aria-hidden className="backdrop-glow pointer-events-none absolute inset-x-0 -top-16 h-80" />
      <article className="relative mx-auto max-w-3xl px-4 pt-12 sm:px-6 sm:pt-16">
        <p className="eyebrow">{eyebrow}</p>
        <h1 className="mt-3 text-4xl font-semibold">{title}</h1>
        <div className="mt-4 text-lg leading-8 text-fg-muted">{intro}</div>
        <div className="prose-tm mt-10">{children}</div>
      </article>
    </div>
  )
}

function Contact({ subject }: { subject: string }) {
  if (!CONTACT) {
    return (
      <>
        the operator of this site. <strong>The operator has not published a contact address yet</strong>; if you run
        this site, set <code>TEMPORA_ABUSE_EMAIL</code> and rebuild.
      </>
    )
  }
  return <a href={`mailto:${CONTACT}?subject=${encodeURIComponent(subject)}`}>{CONTACT}</a>
}

export function Privacy() {
  return (
    <Page eyebrow="Legal" title="Privacy policy" intro={<>What Tempora stores, for how long, and what it never collects. Last updated {UPDATED}.</>}>
      <h2>The short version</h2>
      <ul>
        <li>No account, no name, no phone number, no real email address.</li>
        <li>No analytics, advertising or third-party scripts, fonts or images on this site.</li>
        <li>Messages and attachments are deleted when their address expires or when you delete them.</li>
        <li>Tempora is <strong>private, not anonymous</strong> (see “Limits of privacy” below).</li>
      </ul>

      <h2>What is stored</h2>
      <h3>Your temporary address</h3>
      <p>
        The address, its domain, when it was created and when it expires. Access is protected by a random key that is
        stored only in your browser. On the server we keep a keyed hash of that key, from which the key itself cannot be
        recovered.
      </p>
      <h3>Messages you receive</h3>
      <p>
        Sender, recipient, subject, dates, size, the plain-text and HTML content, and attachments, exactly as the sender
        sent them. Messages are only accepted for active addresses.
      </p>
      <h3>After an address ends</h3>
      <p>
        When an address expires or you delete it, its messages and attachment files are deleted. A minimal record of the
        address itself (the address and its dates, no content) is kept for 30 days by default so the same address is not
        handed to someone else, then deleted.
      </p>
      <h3>Mail in transit</h3>
      <p>
        Incoming mail is briefly held in a processing queue on the server until it is stored. Queue records are removed
        after 24 hours. If a message cannot be processed, its raw copy may be kept for up to 72 hours so an operator can
        recover it, then it is deleted.
      </p>

      <h2>Retention at a glance</h2>
      <table>
        <thead>
          <tr><th>Data</th><th>Kept for (defaults)</th></tr>
        </thead>
        <tbody>
          <tr><td>Address and inbox</td><td>2 hours, extendable to 24 hours at most</td></tr>
          <tr><td>Messages and attachments</td><td>Until the address ends, or until you delete them</td></tr>
          <tr><td>Record of an ended address (no content)</td><td>30 days</td></tr>
          <tr><td>Processing queue records</td><td>24 hours (failed messages: up to 72 hours)</td></tr>
          <tr><td>Operational logs</td><td>Rotated by size; a few days on a typical server</td></tr>
        </tbody>
      </table>
      <p>The operator can change these periods. The timer on your address always shows when it will be deleted.</p>

      <h2>Cookies and browser storage</h2>
      <ul>
        <li>
          <strong>One cookie per address</strong>, holding its access key. It is HttpOnly (scripts cannot read it), Secure,
          limited to this site, and expires with the address. It is strictly necessary for the service to work.
        </li>
        <li>Your theme choice (light or dark), in local storage, if you pick one.</li>
        <li>Which of your addresses is currently selected, in session storage, cleared when you close the tab.</li>
      </ul>
      <p>There are no tracking, analytics or advertising cookies.</p>

      <h2>Logs</h2>
      <p>
        The server writes operational logs to keep the service running and to investigate faults. Web request logs record
        the time, the path (which may contain an address or message identifier, never an access key), the result and the
        duration. They do not record your IP address, cookies or search terms. The mail server logs the sending server and
        the sender and recipient addresses of incoming mail, as mail servers normally do.
      </p>
      <p>
        To prevent abuse, request rates are limited per visitor. For this, your IP address is turned into a keyed hash that
        is held only in memory, changes whenever the server restarts, and is never written to disk.
      </p>

      <h2>Viewing HTML email</h2>
      <p>
        Messages open as plain text. If you switch to the HTML view, the message is cleaned of scripts and other active
        content and shown from a separate preview site that has no access to your cookies. Remote images stay blocked
        unless you choose to load them; if you do, the servers hosting those images (usually the sender’s) receive your
        IP address and the time you opened the message.
      </p>

      <h2>Limits of privacy</h2>
      <p>
        Tempora reduces what is stored and deletes it quickly, but it cannot make you anonymous. Your internet provider can
        see that you visit this site. The hosting provider operates the servers. Email itself is not end-to-end encrypted,
        so senders and the mail servers in between can see messages. Laws where the service is hosted may require the
        operator to disclose data that exists at the time of a lawful request. Anyone who learns one of your addresses can
        send mail to it.
      </p>

      <h2>Your choices</h2>
      <p>
        You can delete any message, empty an inbox, or delete an address at any time, and the deletion takes effect
        immediately. Clearing your browser’s cookies removes your access to your inboxes; they are then deleted when they
        expire.
      </p>

      <h2>Contact</h2>
      <p>
        Questions about privacy: <Contact subject="Privacy question" />
      </p>
    </Page>
  )
}

export function Terms() {
  return (
    <Page eyebrow="Legal" title="Terms of service" intro={<>The rules for using Tempora. Last updated {UPDATED}.</>}>
      <h2>The service</h2>
      <p>
        Tempora provides temporary email addresses that can receive mail for a limited time. It cannot send email. It is
        provided free of charge, as is, without any guarantee of availability, delivery or retention.
      </p>
      <h2>Acceptable use</h2>
      <p>You agree not to use Tempora to:</p>
      <ul>
        <li>break the law, or help anyone else break it;</li>
        <li>commit fraud, evade bans, or abuse other services’ sign-up or trial systems in ways their terms prohibit;</li>
        <li>receive material that is illegal, such as child sexual abuse material;</li>
        <li>harass, threaten or impersonate others;</li>
        <li>overload, probe or attack the service, or get around its rate limits.</li>
      </ul>
      <h2>Not for important accounts</h2>
      <p>
        Addresses and their messages are deleted automatically and cannot be recovered. Do not use Tempora for accounts you
        need to keep, such as banking, government services or anything where you may need a password reset later.
      </p>
      <h2>Limits and changes</h2>
      <p>
        To keep the service available for everyone, we limit how many addresses you can create and hold, message and
        attachment sizes, and request rates. We may change these limits, suspend addresses involved in abuse, or change or
        stop the service.
      </p>
      <h2>Liability</h2>
      <p>
        To the extent the law allows, the operator is not liable for lost messages, missed deliveries, or any damage
        arising from use of the service.
      </p>
      <p>
        See also the <a href="/privacy" onClick={linkHandler('/privacy')}>privacy policy</a> and how to{' '}
        <a href="/abuse" onClick={linkHandler('/abuse')}>report abuse</a>.
      </p>
    </Page>
  )
}

export function Abuse() {
  return (
    <Page eyebrow="Trust & safety" title="Report abuse" intro="Tell us if a Tempora address is being used to harm you or others.">
      <h2>How to report</h2>
      <p>
        Email <Contact subject="Abuse report" /> with:
      </p>
      <ul>
        <li>the Tempora address involved (for example <code>abc123@example.com</code>);</li>
        <li>what happened and when, with the time zone;</li>
        <li>any evidence, such as message headers or screenshots.</li>
      </ul>
      <h2>What we can and cannot do</h2>
      <p>
        Tempora never sends email, so it cannot be the source of spam you received. Addresses can, however, be used to sign
        up for other services. We can disable an address and stop it receiving mail. Because messages are deleted quickly,
        there is often nothing left to inspect after an address has expired.
      </p>
      <p>
        If an account on your service was registered with a Tempora address, you can block the receiving domains used by
        this site.
      </p>
      <h2>Illegal content</h2>
      <p>
        If you believe illegal content is involved, also report it to the relevant authorities in your country. We cooperate
        with lawful requests concerning data that still exists at the time of the request.
      </p>
    </Page>
  )
}
