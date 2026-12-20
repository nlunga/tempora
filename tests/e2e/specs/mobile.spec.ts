import { expect, test } from '@playwright/test'
import { inbox, openHome, unique } from '../lib/fixtures'
import { sendMail } from '../lib/smtp'

test('mobile layout: no horizontal scroll, menu, read and go back', async ({ page }) => {
  const address = await openHome(page)
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)
  expect(overflow).toBeLessThanOrEqual(0)

  await page.getByRole('button', { name: 'Open menu' }).click()
  await expect(page.locator('#mobile-nav')).toBeVisible()
  await page.getByRole('button', { name: 'Close menu' }).click()

  const subject = unique('Mobile')
  await sendMail({ to: address, subject, text: `Read on a phone. ${'A long first line that the list must truncate. '.repeat(4)}` })
  await expect(inbox(page).getByText(subject)).toBeVisible({ timeout: 30_000 })
  // A long snippet is truncated inside the card instead of widening the list
  // (the card hides overflow, so the page itself would not scroll).
  const card = await page.getByRole('region', { name: 'Inbox' }).boundingBox()
  const search = await page.getByLabel('Search messages').boundingBox()
  expect(search!.x + search!.width).toBeLessThanOrEqual(card!.x + card!.width)
  await inbox(page).getByText(subject).click()
  await expect(page.getByRole('article').getByText('Read on a phone.')).toBeVisible()
  // On narrow screens the message replaces the list; "Inbox" goes back.
  await page.getByRole('button', { name: 'Inbox', exact: true }).click()
  await expect(inbox(page).getByText(subject)).toBeVisible()
})

test('mobile documentation: document list and no horizontal scroll', async ({ page }) => {
  await page.goto('/docs/environment-variables')
  await expect(page.getByRole('heading', { level: 1, name: 'Environment variables' })).toBeVisible()
  expect(await page.evaluate(() => document.documentElement.scrollWidth - window.innerWidth)).toBeLessThanOrEqual(0)

  const list = page.locator('#docs-nav-list')
  await expect(list).toBeHidden()
  await page.getByRole('button', { name: 'All documents' }).click()
  await expect(list).toBeVisible()
  await list.getByRole('link', { name: 'Frequently asked questions' }).click()
  await expect(page.getByRole('heading', { level: 1, name: 'Frequently asked questions' })).toBeVisible()
  await expect(list).toBeHidden()
})
