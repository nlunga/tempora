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
  await sendMail({ to: address, subject, text: 'Read on a phone.' })
  await inbox(page).getByText(subject).click({ timeout: 30_000 })
  await expect(page.getByRole('article').getByText('Read on a phone.')).toBeVisible()
  // On narrow screens the message replaces the list; "Inbox" goes back.
  await page.getByRole('button', { name: 'Inbox', exact: true }).click()
  await expect(inbox(page).getByText(subject)).toBeVisible()
})
