// Tests that change shared state run last, one after another: they read
// global counters, disable a domain and exhaust the address-creation limit.
import { expect, test, type Page } from '@playwright/test'
import { ADMIN_PASSWORD, ADMIN_USER, stackCompose } from '../lib/env'
import { inbox, openHome, unique } from '../lib/fixtures'
import { sendMail } from '../lib/smtp'

test.describe.configure({ mode: 'serial' })

async function signIn(page: Page) {
  await page.goto('/admin')
  await page.getByLabel('Username').fill(ADMIN_USER)
  await page.getByLabel('Password').fill(ADMIN_PASSWORD)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByRole('navigation', { name: 'Admin sections' })).toBeVisible()
}

function stat(page: Page, label: string) {
  return page.locator(`dt:text-is("${label}")`).locator('xpath=following-sibling::dd[1]')
}

// The line under a statistic, e.g. "3 created in 1 h".
function hint(page: Page, label: string) {
  return page.locator(`dt:text-is("${label}")`).locator('xpath=following-sibling::dd[2]')
}

test('admin sign-in rejects a wrong password', async ({ page }) => {
  await page.goto('/admin')
  await page.getByLabel('Username').fill(ADMIN_USER)
  await page.getByLabel('Password').fill('not-the-password')
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page.getByText(/incorrect|invalid/i)).toBeVisible()
  expect((await page.request.get('/api/v1/admin/overview')).status()).toBe(401)
})

test('admin overview shows the real operational numbers', async ({ page, browser }) => {
  await signIn(page)
  const overview = async () => (await (await page.request.get('/api/v1/admin/overview')).json()).data.overview
  const before = await overview()
  // Mailboxes from earlier tests expire while this runs (5-minute
  // lifetime), so the totals can fall; the last-hour counters only grow.
  await expect(hint(page, 'Active mailboxes')).toHaveText(`${before.volume.mailboxes_created_last_hour} created in 1 h`)
  await expect(hint(page, 'Stored messages')).toHaveText(`${before.volume.messages_received_last_hour} received in 1 h`)

  // Cause activity as a visitor, then the counters move by exactly that.
  const visitor = await browser.newPage()
  const address = await openHome(visitor)
  const subject = unique('Counted')
  await sendMail({ to: address, subject, text: 'counted' })
  await expect(inbox(visitor).getByText(subject)).toBeVisible({ timeout: 30_000 })
  await visitor.close()

  await page.reload()
  await expect(hint(page, 'Active mailboxes')).toHaveText(`${before.volume.mailboxes_created_last_hour + 1} created in 1 h`)
  await expect(hint(page, 'Stored messages')).toHaveText(`${before.volume.messages_received_last_hour + 1} received in 1 h`)
  await expect(stat(page, 'Domains receiving')).toHaveText('2/2')
  // The totals shown are the server's figures (retried in case a mailbox
  // expires between the two reads).
  await expect(async () => {
    await page.reload()
    const now = await overview()
    await expect(stat(page, 'Stored messages')).toHaveText(String(now.volume.messages), { timeout: 2_000 })
    await expect(stat(page, 'Active mailboxes')).toHaveText(String(now.volume.active_mailboxes), { timeout: 2_000 })
  }).toPass({ timeout: 20_000 })
})

test('disabling a domain removes it from visitors; enabling restores it', async ({ page, browser }) => {
  await signIn(page)
  await page.getByRole('navigation', { name: 'Admin sections' }).getByRole('link', { name: 'Domains' }).click()
  const toggle = page.getByRole('switch', { name: 'beta.e2e.test active' })
  await expect(toggle).toHaveAttribute('aria-checked', 'true')
  await toggle.click()
  await page.getByRole('dialog').getByRole('button', { name: 'Disable' }).click()
  await expect(page.getByText('beta.e2e.test updated.')).toBeVisible()
  await expect(toggle).toHaveAttribute('aria-checked', 'false')

  const visitor = await browser.newPage()
  const domains = (await (await visitor.request.get('/api/v1/domains')).json()).data.domains
  expect(domains).toEqual(['alpha.e2e.test'])
  for (let i = 0; i < 3; i++) {
    const r = await visitor.request.post('/api/v1/addresses', { headers: { 'X-Tempora-Request': '1' }, data: {} })
    expect((await r.json()).data.address).toMatch(/@alpha\.e2e\.test$/)
  }
  const refused = await visitor.request.post('/api/v1/addresses', { headers: { 'X-Tempora-Request': '1' }, data: { domain: 'beta.e2e.test' } })
  expect(refused.status()).toBeGreaterThanOrEqual(400)
  await visitor.close()

  await toggle.click()
  await expect(page.getByText('beta.e2e.test updated.').last()).toBeVisible()
  await expect(toggle).toHaveAttribute('aria-checked', 'true')
  const restored = (await (await page.request.get('/api/v1/domains')).json()).data.domains
  expect(restored).toEqual(['alpha.e2e.test', 'beta.e2e.test'])
})

test('mail during a core API outage is deferred, not bounced, and arrives afterwards', async ({ page }) => {
  test.setTimeout(4 * 60_000)
  const address = await openHome(page)
  stackCompose(['stop', 'api'])
  try {
    // The recipient cannot be checked, so Postfix answers with a temporary
    // failure: a real sender keeps the message and retries.
    await expect(sendMail({ to: address, subject: 'during outage', text: 'x' })).rejects.toThrow(/\b4\d\d\b/)
  } finally {
    stackCompose(['up', '-d', '--no-build', '--wait', 'api'])
  }
  const subject = unique('After outage')
  await sendMail({ to: address, subject, text: 'retried by the sender' })
  await page.reload()
  await expect(inbox(page).getByText(subject)).toBeVisible({ timeout: 30_000 })
})

test('address creation is rate limited and the page says so', async ({ page, playwright, baseURL }) => {
  // Every request is a new browser (no cookies), so the per-browser address
  // cap does not apply; only the per-client rate limit can stop this.
  let limited: { status: number; retryAfter?: string; body: string } | undefined
  let created = 0
  for (let i = 0; i < 200 && !limited; i++) {
    const ctx = await playwright.request.newContext({ baseURL })
    const r = await ctx.post('/api/v1/addresses', { headers: { 'X-Tempora-Request': '1' }, data: {} })
    if (r.status() === 429) limited = { status: 429, retryAfter: r.headers()['retry-after'], body: await r.text() }
    else {
      expect(r.status()).toBe(201)
      created++
    }
    await ctx.dispose()
  }
  expect(limited, `still allowed after ${created} creations`).toBeTruthy()
  expect(Number(limited!.retryAfter)).toBeGreaterThan(0)
  expect(limited!.body).toContain('rate_limited')
  test.info().annotations.push({ type: 'rate-limit', description: `429 after ${created} creations in this run` })

  await page.goto('/')
  await expect(page.getByText('Too many requests. Please slow down.')).toBeVisible()
  await expect(page.getByRole('button', { name: 'Get a new address' })).toBeVisible()
})
