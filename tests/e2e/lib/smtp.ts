// A minimal SMTP client: delivers real mail to the test stack's Postfix
// over a plain TCP connection, as an external sender would.
import { Socket } from 'node:net'
import { SMTP_PORT } from './env'

export type Attachment = { filename: string; contentType: string; content: string }
export type Mail = {
  to: string
  from?: string
  subject: string
  text?: string
  html?: string
  attachments?: Attachment[]
}

function b64(s: string): string {
  return Buffer.from(s, 'utf8').toString('base64').replace(/.{76}/g, '$&\r\n')
}

export function buildMessage(m: Mail): string {
  const from = m.from ?? 'E2E Sender <sender@example.org>'
  const head = [`From: ${from}`, `To: ${m.to}`, `Subject: ${m.subject}`, `Date: ${new Date().toUTCString()}`,
    `Message-ID: <${Date.now()}.${Math.random().toString(36).slice(2)}@example.org>`, 'MIME-Version: 1.0']
  const parts: string[] = []
  const alt: string[] = []
  if (m.text !== undefined) alt.push(`Content-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n${b64(m.text)}`)
  if (m.html !== undefined) alt.push(`Content-Type: text/html; charset=utf-8\r\nContent-Transfer-Encoding: base64\r\n\r\n${b64(m.html)}`)
  const altBody = `Content-Type: multipart/alternative; boundary="alt"\r\n\r\n${alt.map((p) => `--alt\r\n${p}\r\n`).join('')}--alt--`
  if (!m.attachments?.length) return `${head.join('\r\n')}\r\n${altBody}\r\n`
  parts.push(altBody)
  for (const a of m.attachments) {
    parts.push(`Content-Type: ${a.contentType}; name="${a.filename}"\r\nContent-Disposition: attachment; filename="${a.filename}"\r\n` +
      `Content-Transfer-Encoding: base64\r\n\r\n${b64(a.content)}`)
  }
  return `${head.join('\r\n')}\r\nContent-Type: multipart/mixed; boundary="mix"\r\n\r\n${parts.map((p) => `--mix\r\n${p}\r\n`).join('')}--mix--\r\n`
}

/** Runs an SMTP dialogue and returns each reply's status code. Throws if a
 *  reply does not have the expected code. */
async function dialogue(steps: { send?: string; expect: number }[]): Promise<void> {
  const sock = new Socket()
  sock.setTimeout(15_000)
  let buf = ''
  const waiters: ((line: string) => void)[] = []
  const replies: string[] = []
  sock.on('data', (d) => {
    buf += d.toString('utf8')
    let i
    while ((i = buf.indexOf('\r\n')) >= 0) {
      const line = buf.slice(0, i)
      buf = buf.slice(i + 2)
      if (/^\d{3} /.test(line)) {
        const w = waiters.shift()
        if (w) w(line)
        else replies.push(line)
      }
    }
  })
  const next = () => new Promise<string>((resolve, reject) => {
    const r = replies.shift()
    if (r) return resolve(r)
    waiters.push(resolve)
    sock.once('timeout', () => reject(new Error('SMTP timeout')))
    sock.once('error', reject)
  })
  await new Promise<void>((resolve, reject) => {
    sock.once('error', reject)
    sock.connect(SMTP_PORT, '127.0.0.1', resolve)
  })
  try {
    for (const s of steps) {
      if (s.send !== undefined) sock.write(s.send + '\r\n')
      const line = await next()
      if (Number(line.slice(0, 3)) !== s.expect) throw new Error(`SMTP: sent ${JSON.stringify(s.send?.slice(0, 60))}, got "${line}"`)
    }
  } finally {
    sock.destroy()
  }
}

export async function sendMail(m: Mail): Promise<void> {
  await sendRaw(m.to, buildMessage(m))
}

/** Delivers a raw RFC 5322 message exactly as given (dot-stuffed). */
export async function sendRaw(to: string, raw: string): Promise<void> {
  const data = raw.replace(/^\./gm, '..')
  await dialogue([
    { expect: 220 },
    { send: 'EHLO e2e.example.org', expect: 250 },
    { send: 'MAIL FROM:<sender@example.org>', expect: 250 },
    { send: `RCPT TO:<${to}>`, expect: 250 },
    { send: 'DATA', expect: 354 },
    { send: `${data}\r\n.`, expect: 250 },
    { send: 'QUIT', expect: 221 },
  ])
}
