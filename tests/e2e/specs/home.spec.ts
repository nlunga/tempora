import { expect, test } from '@playwright/test'
import { DOMAINS } from '../lib/env'
import { openHome } from '../lib/fixtures'

test('homepage loads with a generated address', async ({ page }) => {
  const address = await openHome(page)
  await expect(page).toHaveTitle(/Tempora/)
  expect(DOMAINS).toContain(address.split('@')[1])
  await expect(page.getByText('Waiting for email')).toBeVisible()
})

test('copy puts the address on the clipboard', async ({ page, context }) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write'])
  const address = await openHome(page)
  await page.getByRole('button', { name: 'Copy' }).click()
  await expect(page.getByRole('button', { name: 'Copied' })).toBeVisible()
  expect(await page.evaluate(() => navigator.clipboard.readText())).toBe(address)
})

test('new address with a chosen domain', async ({ page }) => {
  const first = await openHome(page)
  const target = first.endsWith('@beta.e2e.test') ? 'alpha.e2e.test' : 'beta.e2e.test'
  await page.getByLabel('Domain for the new address').selectOption(target)
  await page.getByRole('button', { name: 'New address' }).click()
  await expect(page.getByText('New address ready.')).toBeVisible()
  const card = page.getByRole('region', { name: 'Your temporary address' })
  await expect(card.locator('p.font-mono').first()).toHaveText(new RegExp(`@${target.replace(/\./g, '\\.')}$`))
  // Both addresses stay available as tabs; the old one is still selectable.
  const tabs = page.getByRole('tablist', { name: 'Your addresses' }).getByRole('tab')
  await expect(tabs).toHaveCount(2)
  await tabs.filter({ hasText: first.split('@')[0] }).click()
  await expect(card.locator('p.font-mono').first()).toHaveText(first)
})

test('addresses survive a reload (session cookie, nothing in localStorage)', async ({ page }) => {
  const address = await openHome(page)
  await page.reload()
  await expect(page.getByRole('region', { name: 'Your temporary address' }).locator('p.font-mono').first()).toHaveText(address)
  const stored = await page.evaluate(() => JSON.stringify({ ...localStorage }) + JSON.stringify({ ...sessionStorage }))
  expect(stored).not.toContain(address.split('@')[0])
  expect(stored).not.toMatch(/token/i)
})

test('dark mode switches and persists', async ({ page }) => {
  await openHome(page)
  await page.getByRole('radio', { name: 'Dark theme' }).click()
  await expect(page.locator('html')).toHaveClass(/\bdark\b/)
  await page.reload()
  await expect(page.locator('html')).toHaveClass(/\bdark\b/)
  await page.getByRole('radio', { name: 'Light theme' }).click()
  await expect(page.locator('html')).not.toHaveClass(/\bdark\b/)
})

test('error state when the API is unreachable, then recovery', async ({ page }) => {
  await page.route('**/api/v1/addresses', (route) => route.fulfill({ status: 503, contentType: 'application/json',
    body: JSON.stringify({ error: { code: 'unavailable', message: 'Service temporarily unavailable.' } }) }))
  await page.goto('/')
  await expect(page.getByText("We couldn't load your address.")).toBeVisible()
  await page.unroute('**/api/v1/addresses')
  await page.getByRole('button', { name: 'Try again' }).click()
  await expect(page.getByRole('region', { name: 'Your temporary address' }).locator('p.font-mono').first()).toHaveText(/@/)
})
