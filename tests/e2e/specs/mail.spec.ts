import { expect, test } from '@playwright/test'
import { PREVIEW_ORIGIN } from '../lib/env'
import { inbox, openHome, unique } from '../lib/fixtures'
import { sendMail } from '../lib/smtp'

test('real email arrives live, opens safely, attachment downloads, delete works', async ({ page }) => {
  const address = await openHome(page)
  const subject = unique('E2E delivery')
  // Dangerous HTML: a script, an event handler, a remote tracking image and
  // a form. None of it may run or load.
  const html = `<html><body><h1>Hello from e2e</h1><p id="para">Visible paragraph</p>
    <script>parent.postMessage('script-ran','*'); document.title='pwned'</script>
    <img src="x" onerror="parent.postMessage('onerror-ran','*')">
    <img src="https://tracker.example.org/pixel.gif" alt="tracker">
    <form action="https://evil.example.org/steal"><input name="q"></form></body></html>`
  const fileText = 'attachment payload ' + subject
  await page.evaluate(() => {
    ;(window as unknown as { __msgs: unknown[] }).__msgs = []
    window.addEventListener('message', (e) => (window as unknown as { __msgs: unknown[] }).__msgs.push(e.data))
  })
  await sendMail({ to: address, subject, text: 'Plain body of the e2e message.', html,
    attachments: [{ filename: 'notes.txt', contentType: 'text/plain', content: fileText }] })

  // Live update: no refresh.
  const row = inbox(page).getByText(subject)
  await expect(row).toBeVisible({ timeout: 30_000 })
  await expect(inbox(page).getByLabel('Has attachments')).toBeVisible()
  await row.click()

  // Plain text is the default view.
  await expect(page.getByRole('heading', { name: subject })).toBeVisible()
  await expect(page.getByRole('article').getByText('Plain body of the e2e message.')).toBeVisible()

  // HTML view: sanitised document from the isolated preview origin.
  await page.getByRole('radio', { name: 'HTML' }).click()
  const iframe = page.locator('iframe[title^="Email content"]')
  await expect(iframe).toBeVisible()
  const src = await iframe.getAttribute('src')
  expect(new URL(src!).origin).toBe(PREVIEW_ORIGIN)
  expect(await iframe.getAttribute('sandbox')).not.toContain('allow-scripts')
  expect(await iframe.getAttribute('sandbox')).not.toContain('allow-same-origin')
  const frame = page.frameLocator('iframe[title^="Email content"]')
  await expect(frame.locator('#para, p').filter({ hasText: 'Visible paragraph' })).toBeVisible()
  expect(await frame.locator('script').count()).toBe(0)
  expect(await frame.locator('form').count()).toBe(0)
  expect(await frame.locator('[onerror]').count()).toBe(0)
  expect(await frame.locator('img[src^="https://tracker"]').count()).toBe(0)
  await page.waitForTimeout(500)
  expect(await page.evaluate(() => (window as unknown as { __msgs: unknown[] }).__msgs)).toEqual([])
  await expect(page).not.toHaveTitle('pwned')

  // The preview ticket is single use: opening the same URL again fails.
  const again = await page.request.get(src!)
  expect(again.status()).toBeGreaterThanOrEqual(400)

  // Attachment download returns the exact bytes.
  const [download] = await Promise.all([
    page.waitForEvent('download'),
    page.getByRole('region', { name: 'Attachments' }).getByText('notes.txt').click(),
  ])
  expect(download.suggestedFilename()).toBe('notes.txt')
  const body = await (await import('node:fs/promises')).readFile((await download.path())!, 'utf8')
  expect(body).toBe(fileText)

  // Delete.
  await page.getByRole('button', { name: 'Delete', exact: true }).click()
  await page.getByRole('dialog').getByRole('button', { name: 'Delete' }).click()
  await expect(page.getByText('Message deleted.')).toBeVisible()
  await expect(page.getByText('Waiting for email')).toBeVisible()
})

test('several messages, search and select-all delete', async ({ page }) => {
  const address = await openHome(page)
  const tag = unique('Batch')
  for (const n of [1, 2, 3]) await sendMail({ to: address, subject: `${tag} #${n}`, text: `body ${n}` })
  await expect(inbox(page).getByRole('listitem')).toHaveCount(3, { timeout: 30_000 })
  await page.getByPlaceholder('Search sender or subject').fill(`${tag} #2`)
  await expect(inbox(page).getByRole('listitem')).toHaveCount(1)
  await page.getByLabel('Clear search').click()
  await expect(inbox(page).getByRole('listitem')).toHaveCount(3)
  await page.getByLabel('Select all messages').check()
  await page.getByRole('button', { name: 'Delete', exact: true }).click()
  await expect(page.getByText('3 messages deleted.')).toBeVisible()
  await expect(page.getByText('Waiting for email')).toBeVisible()
})

test('mail is delivered on every configured domain, and only to the right inbox', async ({ page, browser }) => {
  const { DOMAINS } = await import('../lib/env')
  const pages = [page, await browser.newPage()]
  const addresses: string[] = []
  for (const [i, domain] of DOMAINS.entries()) {
    const p = pages[i]
    // The page starts with a generated address, possibly on this domain:
    // wait for the new one to replace it before reading it.
    const first = await openHome(p)
    await p.getByLabel('Domain for the new address').selectOption(domain)
    await p.getByRole('button', { name: 'New address' }).click()
    const shown = p.getByRole('region', { name: 'Your temporary address' }).locator('p.font-mono').first()
    await expect(shown).not.toHaveText(first)
    await expect(shown).toHaveText(new RegExp(`@${domain.replace(/\./g, '\\.')}$`))
    addresses.push((await shown.textContent())!.trim())
  }
  const subjects = addresses.map((a) => unique(`For ${a.split('@')[1]}`))
  await Promise.all(addresses.map((a, i) => sendMail({ to: a, subject: subjects[i], text: 'multi-domain' })))
  for (const [i, p] of pages.entries()) {
    await expect(inbox(p).getByText(subjects[i])).toBeVisible({ timeout: 30_000 })
    await expect(inbox(p).getByText(subjects[1 - i])).toHaveCount(0)
  }
  // The same local part on the other domain is a different (unknown) mailbox.
  const [local, domain] = addresses[0].split('@')
  const other = DOMAINS.find((d) => d !== domain)!
  await expect(sendMail({ to: `${local}@${other}`, subject: 'wrong domain', text: 'x' })).rejects.toThrow(/550/)
  await pages[1].close()
})
