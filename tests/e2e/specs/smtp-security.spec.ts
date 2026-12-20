import { expect, test } from '@playwright/test'
import { inbox, openHome, unique } from '../lib/fixtures'
import { sendMail, sendRaw } from '../lib/smtp'

test('oversized messages are refused at SMTP', async ({ page }) => {
  const address = await openHome(page)
  // The test stack uses the default 10 MiB message size limit.
  const big = 'A'.repeat(76) + '\r\n'
  const body = big.repeat(Math.ceil((11 * 1024 * 1024) / big.length))
  await expect(sendMail({ to: address, subject: 'too big', text: body })).rejects.toThrow(/552|5\.3\.4/)
  await page.waitForTimeout(1500)
  await expect(page.getByText('Waiting for email')).toBeVisible()
})

test('malformed MIME is stored safely and displayed as text', async ({ page }) => {
  const address = await openHome(page)
  const subject = unique('Malformed')
  // Unterminated multipart, bogus charset and encoding, a header injection
  // attempt in the subject, an HTML part with an unclosed script, NUL and
  // control characters, and a filename with path traversal.
  const raw = [
    `From: "Bad <script>alert(1)</script>" <bad@example.org>`,
    `To: ${address}`,
    `Subject: ${subject}\r\n injected-header: yes`,
    'MIME-Version: 1.0',
    'Content-Type: multipart/mixed; boundary="never-closed"',
    '',
    '--never-closed',
    'Content-Type: text/plain; charset="x-unknown-charset"',
    'Content-Transfer-Encoding: x-bogus',
    '',
    'Readable text despite the bogus charset.\u0000\u0007',
    '--never-closed',
    'Content-Type: text/html',
    '',
    '<p>html part<script>document.title="pwned"',
    '--never-closed',
    'Content-Type: application/octet-stream',
    'Content-Disposition: attachment; filename="../../etc/passwd"',
    'Content-Transfer-Encoding: base64',
    '',
    'bm90IHJlYWxseQ==',
    '',
  ].join('\r\n')
  await sendRaw(address, raw)
  const row = inbox(page).getByText(subject)
  await expect(row).toBeVisible({ timeout: 30_000 })
  await row.click()
  const article = page.getByRole('article')
  await expect(article.getByText('Readable text despite the bogus charset.')).toBeVisible()
  // The sender's display name is text, never markup.
  await expect(article.getByText('<script>alert(1)</script>', { exact: false })).toBeVisible()
  await expect(page).not.toHaveTitle('pwned')
  // The traversal filename is reduced to a plain name.
  const files = article.getByRole('region', { name: 'Attachments' })
  await expect(files).toBeVisible()
  await expect(files.getByText('passwd')).toBeVisible()
  await expect(files.getByText('../')).toHaveCount(0)
})
