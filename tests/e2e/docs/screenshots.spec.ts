// Captures the screenshots used in docs/USER_MANUAL.md and
// docs/ADMIN_MANUAL.md from the running test stack. Not part of the test
// suite: run it with `sh tests/e2e/docs/capture.sh`.
import { devices, expect, test, type Locator, type Page } from '@playwright/test'
import { ADMIN_PASSWORD, ADMIN_USER, DOMAINS, stackCompose } from '../lib/env'
import { inbox, openHome } from '../lib/fixtures'
import { sendMail } from '../lib/smtp'

const OUT = '../../docs/screenshots'
const shot = (page: Page, name: string) => page.screenshot({ path: `${OUT}/${name}.png`, animations: 'disabled' })

const card = (page: Page) => page.getByRole('region', { name: 'Your temporary address' })

// Scrolls so the element starts just below the sticky header.
async function frame(locator: Locator) {
  await locator.evaluate((el) => window.scrollTo(0, el.getBoundingClientRect().top + window.scrollY - 88))
}

const welcomeHTML = `<div style="font-family:Arial,sans-serif;max-width:560px;margin:auto;color:#1f2937">
<h1 style="color:#4f46e5;font-size:22px">Confirm your email address</h1>
<p>Thanks for signing up for the Brightline Studio newsletter. Please confirm that this address is yours.</p>
<p style="margin:24px 0"><a href="https://example.org/confirm" style="background:#4f46e5;color:#fff;padding:10px 18px;border-radius:6px;text-decoration:none">Confirm address</a></p>
<p style="font-size:13px;color:#6b7280">If you did not sign up, you can ignore this message.</p>
<img src="https://example.org/pixel.gif" width="1" height="1" alt="">
</div>`

async function fillInbox(address: string) {
  await sendMail({ to: address, subject: 'Your verification code is 482913', from: 'Paperleaf Accounts <no-reply@example.net>',
    text: 'Use the code 482913 to finish creating your account. The code expires in 10 minutes.' })
  await sendMail({ to: address, subject: 'Invoice INV-2041 for December', from: 'Harbor Hosting <billing@example.com>',
    text: 'Hello,\n\nYour invoice for December is attached as a PDF, together with the usage report.\n\nHarbor Hosting',
    attachments: [
      { filename: 'INV-2041.pdf', contentType: 'application/pdf', content: '%PDF-1.4\n% sample document for the user manual\n' },
      { filename: 'usage-report.csv', contentType: 'text/csv', content: 'date,requests\n2026-12-01,1204\n2026-12-02,1311\n' },
    ] })
  await sendMail({ to: address, subject: 'Confirm your email address', from: 'Brightline Studio <hello@example.org>',
    text: 'Thanks for signing up. Confirm your address: https://example.org/confirm', html: welcomeHTML })
}

test('capture documentation screenshots', async ({ page, browser }) => {
  test.setTimeout(15 * 60_000)

  // Started first: the stack's mailbox lifetime is 5 minutes, and the
  // expired state is captured once this mailbox runs out.
  const expiring = await browser.newPage()
  const expiringAddress = await openHome(expiring)
  const expiresAt = Date.now() + 5 * 60_000

  await test.step('homepage and generated address', async () => {
    const address = await openHome(page)
    await shot(page, '01-homepage')
    await card(page).screenshot({ path: `${OUT}/02-generated-address.png`, animations: 'disabled' })
    await page.getByRole('button', { name: 'Copy' }).click()
    await expect(page.getByRole('button', { name: 'Copied' })).toBeVisible()
    await card(page).screenshot({ path: `${OUT}/03-copy-address.png`, animations: 'disabled' })

    await fillInbox(address)
    await expect(inbox(page).getByRole('listitem')).toHaveCount(3, { timeout: 30_000 })
    await frame(card(page))
    await shot(page, '04-inbox')

    await inbox(page).getByText('Confirm your email address').click()
    await expect(page.getByRole('article').getByText('Shown as plain text.')).toBeVisible()
    await frame(page.getByRole('region', { name: 'Inbox' }))
    await shot(page, '05-message-viewer')
    await page.getByRole('radio', { name: 'HTML' }).click()
    await expect(page.frameLocator('iframe[title^="Email content"]').getByText('Thanks for signing up')).toBeVisible({ timeout: 15_000 })
    await shot(page, '05-message-viewer-html')

    await inbox(page).getByText('Invoice INV-2041').click()
    const attachments = page.getByRole('article').getByText('INV-2041.pdf')
    await expect(attachments).toBeVisible()
    await frame(page.getByRole('region', { name: 'Inbox' }))
    await shot(page, '06-attachments')
  })

  await test.step('new address on a chosen domain', async () => {
    const before = (await card(page).locator('p.font-mono').first().textContent())!.trim()
    const other = DOMAINS.find((d) => !before.endsWith(d))!
    await page.getByLabel('Domain for the new address').selectOption(other)
    await page.getByRole('button', { name: 'New address' }).click()
    await expect(card(page).locator('p.font-mono').first()).toHaveText(new RegExp(`@${other.replace(/\./g, '\\.')}$`))
    await expect(page.getByText('New address ready.')).toBeVisible()
    await frame(card(page))
    await shot(page, '07-new-address')
  })

  await test.step('dark mode', async () => {
    await page.getByRole('tablist', { name: 'Your addresses' }).getByRole('tab').first().click()
    await page.getByRole('radio', { name: 'Dark theme' }).click()
    await inbox(page).getByText('Confirm your email address').click()
    await expect(page.getByRole('article')).toBeVisible()
    await frame(card(page))
    await shot(page, '09-dark-mode')
    await page.getByRole('radio', { name: 'Light theme' }).click()
  })

  await test.step('mobile', async () => {
    const ctx = await browser.newContext({ ...devices['Pixel 7'] })
    const m = await ctx.newPage()
    const address = await openHome(m)
    await fillInbox(address)
    await expect(inbox(m).getByRole('listitem')).toHaveCount(3, { timeout: 30_000 })
    await shot(m, '08-mobile-home')
    await m.getByRole('region', { name: 'Inbox' }).scrollIntoViewIfNeeded()
    await shot(m, '08-mobile-inbox')
    await inbox(m).getByText('Your verification code').click()
    await expect(m.getByRole('article').getByText('482913').first()).toBeVisible()
    await frame(m.getByRole('article'))
    await shot(m, '08-mobile-message')
    await ctx.close()
  })

  await test.step('administration console', async () => {
    // The test stack runs with 5-minute mailboxes (global-setup). Show the
    // defaults operators see instead; mailboxes that already exist keep
    // their expiry, so the expired-mailbox step below is unaffected.
    stackCompose(['exec', '-T', 'api', 'tempora-api', 'mailboxes', 'settings', '--reset'])
    const ctx = await browser.newContext({ viewport: { width: 1440, height: 1000 } })
    const a = await ctx.newPage()
    await a.goto('/admin')
    await expect(a.getByLabel('Username')).toBeVisible()
    await shot(a, '12-admin-sign-in')
    await a.getByLabel('Username').fill(ADMIN_USER)
    await a.getByLabel('Password').fill(ADMIN_PASSWORD)
    await a.getByRole('button', { name: 'Sign in' }).click()
    const nav = a.getByRole('navigation', { name: 'Admin sections' })
    await expect(nav).toBeVisible()
    await expect(a.locator('dt:text-is("Stored messages")')).toBeVisible()
    // The mailer probes Postfix every 30 s; its first probe can run before
    // Postfix listens. Wait for the steady state rather than capture that.
    await expect(async () => {
      await a.getByRole('button', { name: 'Refresh' }).click()
      await expect(a.getByText('SMTP accepting connections')).toBeVisible({ timeout: 2_000 })
    }).toPass({ timeout: 60_000 })
    await a.screenshot({ path: `${OUT}/13-admin-overview.png`, animations: 'disabled', fullPage: true })
    for (const [label, name] of [['Domains', '14-admin-domains'], ['Settings', '15-admin-settings'], ['Activity', '16-admin-activity']]) {
      await nav.getByRole('link', { name: label }).click()
      await expect(a.getByRole('heading').first()).toBeVisible()
      await a.waitForTimeout(1500)
      await a.screenshot({ path: `${OUT}/${name}.png`, animations: 'disabled', fullPage: true })
    }
    await ctx.close()
  })

  await test.step('expired mailbox', async () => {
    await expect(expiring.getByText('Your address has expired')).toBeVisible({ timeout: expiresAt - Date.now() + 90_000 })
    await expect(expiring.getByText(expiringAddress)).toBeVisible()
    await frame(expiring.getByText('Your address has expired'))
    await shot(expiring, '11-expired-mailbox')
  })

  await test.step('error state (core API stopped)', async () => {
    const ctx = await browser.newContext()
    const e = await ctx.newPage()
    stackCompose(['stop', 'api'])
    try {
      await e.goto('/')
      await expect(e.getByText("We couldn't load your address.")).toBeVisible({ timeout: 30_000 })
      await shot(e, '10-error-state')
    } finally {
      stackCompose(['up', '-d', '--no-build', '--wait', 'api'])
    }
    await ctx.close()
  })
})
